package catalog

import (
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/0honus0/nexus-terminal/backend/internal/platform/version"
	"github.com/Masterminds/semver/v3"
)

// Affected returns the transitive consumers of changed packages, excluding the packages themselves.
func Affected(owners []string, installed map[string]Installed) []string {
	dependents := make(map[string][]string)
	for id, p := range installed {
		for dependency := range p.Package.Nexus.DependsOn {
			dependents[dependency] = append(dependents[dependency], id)
		}
	}
	seen := make(map[string]bool)
	for _, id := range owners {
		seen[id] = true
	}
	queue := slices.Clone(owners)
	for i := 0; i < len(queue); i++ {
		for _, id := range dependents[queue[i]] {
			if !seen[id] {
				seen[id] = true
				queue = append(queue, id)
			}
		}
	}
	result := append([]string{}, queue[len(owners):]...)
	slices.Sort(result)
	return result
}

type candidate struct {
	Step
	version *semver.Version
	blocker *Issue
}

type resolver struct {
	ctx         context.Context
	selected    []string
	target      Source
	installed   map[string]Installed
	available   map[string][]candidate
	companions  map[string]map[string]bool
	chosen      map[string]candidate
	constraints map[string]*semver.Constraints
	attempts    int
}

// Index is a snapshot of validated releases and their authoritative sources.
type Index struct {
	Repositories map[string]Repository
	Plugins      map[string][]Release
}

const (
	SourceNotFound       = "PLUGIN_SOURCE_NOT_FOUND"
	InstalledUnavailable = "PLUGIN_INSTALLED_PACKAGE_UNAVAILABLE"
)

// Selectable uses the same host constraints as install planning, without resolving dependencies.
func (r Release) Selectable() bool {
	c := candidate{Step: Step{Package: r.Package}}
	c.selectDistribution(r.Distributions)
	return c.blocker == nil
}

func (all Index) Plan(ctx context.Context, target Source, installed map[string]Installed, selected ...string) (Plan, error) {
	return all.resolve(ctx, target, installed, selected, nil)
}

func (all Index) resolve(ctx context.Context, target Source, installed map[string]Installed, selected []string, preview *serviceOptions) (Plan, error) {
	out := Plan{Target: target, Steps: []Step{}, Blockers: []Issue{}}
	if err := ctx.Err(); err != nil {
		return out, err
	}
	p := resolver{ctx: ctx, target: target, installed: installed, available: map[string][]candidate{},
		companions: map[string]map[string]bool{}, chosen: map[string]candidate{}, constraints: map[string]*semver.Constraints{}}
	for _, item := range installed {
		p.indexCompanions(item.Package)
	}
	for id, versions := range all.Plugins {
		for _, v := range versions {
			if err := ctx.Err(); err != nil {
				return out, err
			}
			repo, ok := all.Repositories[v.RepositoryID]
			if !ok || repo.ID != v.RepositoryID || id != v.Package.Name {
				return out, errInvalid
			}
			p.indexCompanions(v.Package)
			source := Source{Kind: "repository", PluginID: id, RepositoryID: repo.ID, Version: v.Package.Version}
			step := Step{Package: v.Package, Source: source, Repository: &repo, Action: "install"}
			if prev, ok := installed[id]; ok {
				step.Action = "update"
				step.Previous = &prev.Previous
			}
			ver, err := semver.StrictNewVersion(v.Package.Version)
			if err != nil {
				return out, errInvalid
			}
			c := candidate{Step: step, version: ver}
			c.selectDistribution(v.Distributions)
			p.available[id] = append(p.available[id], c)
		}
		slices.SortStableFunc(p.available[id], func(a, b candidate) int { return b.version.Compare(a.version) })
	}
	id := target.PluginID
	prev := installed[id]
	for _, root := range p.available[id] {
		if root.Source != target || prev.Source.Kind == "repository" && prev.Source.RepositoryID != target.RepositoryID {
			continue
		}
		if root.blocker != nil {
			out.Blockers = append(out.Blockers, *root.blocker)
			return out, nil
		}
		p.chosen[id] = root
		if err := p.selectServices(&out, selected, preview); err != nil || len(out.Blockers) > 0 {
			return out, err
		}
		planEnabled(out.Steps, id, out.OptionalServices...)
		if affected := Affected(out.RuntimeChanges(installed), installed); len(affected) > 0 {
			out.Affected = affected
		}
		return out, nil
	}
	out.Blockers = append(out.Blockers, Issue{Code: SourceNotFound, PluginID: id})
	return out, nil
}

// RuntimeChanges identifies the roots to stage for both preview and commit.
// Reusing an enabled provider that failed to start also retries its consumers.
func (p Plan) RuntimeChanges(installed map[string]Installed) []string {
	var roots []string
	for _, step := range p.Steps {
		id := step.Package.Name
		current, ok := installed[id]
		if step.Action != "reuse" || !ok || step.Enabled != current.Enabled || step.Enabled && current.StartFailed {
			roots = append(roots, id)
		}
	}
	return roots
}

// 新装目标默认启用，替换目标保留原意图。计划内已启用的消费者均递归
// 启用各自的必需项，是否需要下载新版本不影响该判断。
func planEnabled(steps []Step, target string, selected ...string) {
	byID := make(map[string]*Step, len(steps))
	companions := map[string][]string{}
	for i := range steps {
		step := &steps[i]
		step.Enabled = step.Previous != nil && step.Previous.Enabled
		byID[step.Package.Name] = step
		for _, app := range step.Package.Nexus.RequiredFor {
			companions[app] = append(companions[app], step.Package.Name)
		}
	}
	visited := map[string]bool{}
	var enable func(string)
	enable = func(id string) {
		step := byID[id]
		if visited[id] || step == nil || id == target && step.Previous != nil && !step.Previous.Enabled {
			return
		}
		visited[id] = true
		step.Enabled = true
		for dep := range step.Package.Nexus.DependsOn {
			enable(dep)
		}
		if step.Package.Nexus.Kind == "application" {
			for _, addon := range companions[id] {
				enable(addon)
			}
		}
	}
	enable(target)
	for _, id := range selected {
		enable(id)
	}
	for _, step := range steps {
		if step.Enabled {
			enable(step.Package.Name)
		}
	}
}

func (p *resolver) indexCompanions(m Manifest) {
	for _, app := range m.Nexus.RequiredFor {
		if app == m.Name {
			continue
		}
		if p.companions[app] == nil {
			p.companions[app] = map[string]bool{}
		}
		p.companions[app][m.Name] = true
	}
}

// CompatibleSDK applies the same SDK requirement at selection and activation.
func (m Manifest) CompatibleSDK() bool {
	required := m.PeerDependencies["nexus-terminal"]
	// SDK 声明的是宿主最低版本，单版本及 ^/~ 同样按最低版本判定。
	host, err := semver.StrictNewVersion(version.Host)
	if err != nil {
		return false
	}
	for part := range strings.SplitSeq(required, "||") {
		minimum := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(part), "^~="))
		if v, err := semver.NewVersion(minimum); err == nil && !host.LessThan(v) {
			return true
		}
	}
	c, err := semver.NewConstraint(required)
	return err == nil && c.Check(host)
}

func (c *candidate) selectDistribution(distributions []Distribution) {
	m := c.Package
	if !m.CompatibleSDK() {
		c.blocker = &Issue{Code: "PLUGIN_SDK_INCOMPATIBLE", PluginID: m.Name, Required: m.PeerDependencies["nexus-terminal"]}
		return
	}
	for _, dist := range distributions {
		if !m.Matches(dist) {
			continue
		}
		if _, _, ok := dist.IntegrityDigest(); !ok {
			continue
		}
		if c.Distribution != nil {
			c.blocker = &Issue{Code: "PLUGIN_ARTIFACT_AMBIGUOUS", PluginID: m.Name}
			return
		}
		c.Distribution = &dist
	}
	if c.Distribution == nil {
		c.blocker = &Issue{Code: "PLUGIN_ARTIFACT_UNAVAILABLE", PluginID: m.Name}
	}
}

type requirement struct {
	consumer  string
	required  string
	companion bool
	browser   bool
}

// Multiple candidates and backtracking branches can share one parsed range.
func (p *resolver) accepts(r requirement, c candidate) bool {
	constraint := p.constraints[r.required]
	if constraint == nil {
		var err error
		constraint, err = semver.NewConstraint(r.required)
		if err != nil {
			return false
		}
		p.constraints[r.required] = constraint
	}
	return constraint.Check(c.version) && (!r.browser || c.Package.Nexus.Entry.Frontend != "") && (!r.companion || slices.Contains(c.Package.Nexus.RequiredFor, r.consumer))
}

func (r requirement) mismatch(c candidate) *Issue {
	return &Issue{Code: "PLUGIN_DEPENDENCY_VERSION_MISMATCH", PluginID: c.Package.Name, Required: r.required,
		Actual: c.Package.Version, Path: []string{r.consumer, c.Package.Name}}
}

func (p *resolver) solve() ([]Step, *Issue) {
	// 限制不可信仓库中版本组合的搜索开销，并在请求取消时结束回溯。
	p.attempts++
	if p.exhausted() {
		return nil, &Issue{Code: "PLUGIN_DEPENDENCY_MISSING", PluginID: p.target.PluginID}
	}
	needs := map[string][]requirement{}
	// Only the requested root can opt into extra packages. Optional service
	// registrations never become permanent edges in the dependency graph.
	root := p.target.PluginID
	for _, dep := range p.selected {
		needs[dep] = []requirement{{consumer: root, required: p.chosen[root].Package.Nexus.OptionalServices[dep], browser: true}}
	}
	for _, id := range slices.Sorted(maps.Keys(p.chosen)) {
		n := p.chosen[id].Package.Nexus
		for dep, required := range n.DependsOn {
			needs[dep] = append(needs[dep], requirement{consumer: id, required: required})
		}
		if n.Kind == "application" {
			for dep := range p.companions[id] {
				needs[dep] = append(needs[dep], requirement{consumer: id, required: "*", companion: true})
			}
		}
	}

	for _, id := range slices.Sorted(maps.Keys(needs)) {
		if chosen, ok := p.chosen[id]; ok {
			for _, req := range needs[id] {
				if !p.accepts(req, chosen) {
					return nil, req.mismatch(chosen)
				}
			}
			continue
		}
		candidates, problem := p.options(id, needs[id])
		return p.try(id, candidates, problem)
	}

	// 若升级会破坏已安装应用，尝试在该应用的原仓库中同步升级。
	for _, id := range slices.Sorted(maps.Keys(p.installed)) {
		if _, ok := p.chosen[id]; ok {
			continue
		}
		deps := p.installed[id].Package.Nexus.DependsOn
		for _, dep := range slices.Sorted(maps.Keys(deps)) {
			chosen, ok := p.chosen[dep]
			if !ok || chosen.Action == "reuse" || chosen.Package.Version == p.installed[dep].Version {
				continue
			}
			req := requirement{consumer: id, required: deps[dep]}
			if !p.accepts(req, chosen) {
				candidates, _ := p.options(id, nil)
				return p.try(id, candidates, req.mismatch(chosen))
			}
		}
	}
	return p.ordered()
}

func (p *resolver) exhausted() bool {
	return p.attempts > 4096 || len(p.chosen) > 256 || p.ctx.Err() != nil
}

func (p *resolver) try(id string, options []candidate, failure *Issue) ([]Step, *Issue) {
	for _, option := range options {
		p.chosen[id] = option
		steps, issue := p.solve()
		delete(p.chosen, id)
		if issue == nil {
			return steps, nil
		}
		failure = issue
		if p.exhausted() {
			break
		}
	}
	return nil, failure
}

func (p *resolver) options(id string, reqs []requirement) ([]candidate, *Issue) {
	mismatch := func(c candidate) *requirement {
		for i, r := range reqs {
			if !p.accepts(r, c) {
				return &reqs[i]
			}
		}
		return nil
	}
	var options []candidate
	var failure *Issue
	existing, installed := p.installed[id]
	var current *semver.Version
	if installed {
		var err error
		current, err = semver.StrictNewVersion(existing.Package.Version)
		if err != nil || existing.Package.Name != id {
			return nil, &Issue{Code: InstalledUnavailable, PluginID: id}
		}
		if len(reqs) > 0 {
			local := candidate{Step: Step{Package: existing.Package, Source: Source{Kind: "local"}, Previous: &existing.Previous, Action: "reuse"}, version: current}
			if !existing.Package.Supported() {
				failure = &Issue{Code: "PLUGIN_ARTIFACT_UNAVAILABLE", PluginID: id}
			} else if !existing.Package.CompatibleSDK() {
				failure = &Issue{Code: "PLUGIN_SDK_INCOMPATIBLE", PluginID: id, Required: existing.Package.PeerDependencies["nexus-terminal"]}
			} else if r := mismatch(local); r != nil {
				failure = r.mismatch(local)
			} else {
				options = append(options, local)
			}
		}
	}
	var pool []candidate
	best := 0
	for _, c := range p.available[id] {
		if installed && (c.Source.RepositoryID != existing.Source.RepositoryID || !c.version.GreaterThan(current)) {
			continue
		}
		if mismatch(c) != nil {
			continue
		}
		priority := 0
		if c.Source.RepositoryID == p.target.RepositoryID {
			priority = 2
		} else if c.Repository.Official {
			priority = 1
		}
		if priority > best {
			best = priority
			pool = nil
		}
		if priority == best {
			pool = append(pool, c)
		}
	}
	sources := map[string]bool{}
	for _, c := range pool {
		sources[c.Source.RepositoryID] = true
		if c.blocker == nil {
			options = append(options, c)
		} else if failure == nil {
			failure = c.blocker
		}
	}
	if len(sources) > 1 {
		return nil, &Issue{Code: "PLUGIN_SOURCE_AMBIGUOUS", PluginID: id, RepositoryIDs: slices.Sorted(maps.Keys(sources))}
	}
	if len(options) == 0 && failure == nil {
		var ranges []string
		for _, r := range reqs {
			ranges = append(ranges, r.required)
		}
		failure = &Issue{Code: "PLUGIN_DEPENDENCY_MISSING", PluginID: id, Required: strings.Join(ranges, " & ")}
	}
	return options, failure
}

func (p *resolver) ordered() ([]Step, *Issue) {
	var steps []Step
	done := map[string]bool{}
	var visit func(string, []string) *Issue
	visit = func(id string, path []string) *Issue {
		if done[id] {
			return nil
		}
		if i := slices.Index(path, id); i >= 0 {
			return &Issue{Code: "PLUGIN_DEPENDENCY_CYCLE", PluginID: p.target.PluginID, Path: slices.Clone(path[i:])}
		}
		c := p.chosen[id]
		for _, dep := range slices.Sorted(maps.Keys(c.Package.Nexus.DependsOn)) {
			if issue := visit(dep, append(path, id)); issue != nil {
				return issue
			}
		}
		steps = append(steps, c.Step)
		done[id] = true
		return nil
	}
	for _, id := range slices.Sorted(maps.Keys(p.chosen)) {
		if issue := visit(id, nil); issue != nil {
			return nil, issue
		}
	}
	return steps, nil
}
