package catalog

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func example(name, version string, deps map[string]string) Release {
	m := Manifest{Name: name, Version: version, Type: "module", PeerDependencies: map[string]string{"nexus-terminal": ">=0.0.1"},
		Nexus: Nexus{Kind: "extension", Entry: Entry{Frontend: "dist/index.js"}, DependsOn: deps,
			I18n: map[string]Translation{"zh-CN": {Description: "颜色示例"}}}}
	return Release{Package: m, Distributions: []Distribution{{Tarball: "https://example.test/plugin.tgz", Integrity: "sha512-" + base64.StdEncoding.EncodeToString(make([]byte, 64))}}}
}

func insertCatalog(t *testing.T, index *Index, items []Plugin) string {
	t.Helper()
	if err := Validate(items); err != nil {
		t.Fatal(err)
	}
	id := uuid.NewString()
	if index.Repositories == nil {
		index.Repositories = map[string]Repository{}
		index.Plugins = map[string][]Release{}
	}
	index.Repositories[id] = Repository{ID: id, URL: "https://example.test/" + id, Label: "Test"}
	for _, item := range items {
		for _, v := range item.Versions {
			v.RepositoryID = id
			index.Plugins[item.ID] = append(index.Plugins[item.ID], v)
		}
	}
	return id
}

func TestSharedRangeStillChecksCompanion(t *testing.T) {
	s := &Index{}
	app := example("app", "1.0.0", map[string]string{"addon": "*"})
	app.Package.Nexus.Kind = "application"
	companion := example("addon", "1.0.0", nil)
	companion.Package.Nexus.RequiredFor = []string{"app"}
	repo := insertCatalog(t, s, []Plugin{
		{"app", []Release{app}},
		{"addon", []Release{companion, example("addon", "2.0.0", nil)}},
	})
	plan, err := s.Plan(t.Context(), Source{"repository", repo, "app", "1.0.0"}, nil)
	if err != nil || len(plan.Steps) != 2 || plan.Steps[0].Package.Version != "1.0.0" {
		t.Fatal(plan, err)
	}
}

func TestPlanBlockers(t *testing.T) {
	s := &Index{}
	node := example("backend", "1.0.0", nil)
	node.Package.Nexus.Entry.Backend = "index.js"
	future := example("future", "1.0.0", nil)
	future.Package.PeerDependencies["nexus-terminal"] = ">=9.0.0"
	unsigned := example("unsigned", "1.0.0", nil)
	unsigned.Distributions[0].Integrity = ""
	items := []Plugin{
		{"backend", []Release{node}}, {"future", []Release{future}}, {"unsigned", []Release{unsigned}},
		{"a", []Release{example("a", "1.0.0", map[string]string{"b": "*"})}},
		{"b", []Release{example("b", "1.0.0", map[string]string{"a": "*"})}},
		{"ambiguous", []Release{example("ambiguous", "1.0.0", map[string]string{"lib": "*"})}},
		{"missing", []Release{example("missing", "1.0.0", map[string]string{"unknown": "*"})}},
	}
	id := insertCatalog(t, s, items)
	for range 2 {
		insertCatalog(t, s, []Plugin{{"lib", []Release{example("lib", "1.0.0", nil)}}})
	}
	for name, code := range map[string]string{
		"backend": "PLUGIN_ARTIFACT_UNAVAILABLE", "future": "PLUGIN_SDK_INCOMPATIBLE", "unsigned": "PLUGIN_ARTIFACT_UNAVAILABLE",
		"a": "PLUGIN_DEPENDENCY_CYCLE", "ambiguous": "PLUGIN_SOURCE_AMBIGUOUS", "missing": "PLUGIN_DEPENDENCY_MISSING", "unknown": SourceNotFound,
	} {
		plan, err := s.Plan(t.Context(), Source{"repository", id, name, "1.0.0"}, nil)
		if err != nil || len(plan.Steps) != 0 || len(plan.Blockers) != 1 || plan.Blockers[0].Code != code {
			t.Fatal(name, code, plan, err)
		}
	}
}

func TestReinstallPlanIncludesBlockedConsumers(t *testing.T) {
	s := &Index{}
	repo := insertCatalog(t, s, []Plugin{{"lib", []Release{example("lib", "1.0.0", nil)}}})
	installed := map[string]Installed{
		"editor":  {Package: example("editor", "1.0.0", map[string]string{"lib": "^1.0.0"}).Package, Previous: Previous{Enabled: true}},
		"toolbar": {Package: example("toolbar", "1.0.0", map[string]string{"editor": "*"}).Package, Previous: Previous{Enabled: true}},
	}
	plan, err := s.Plan(t.Context(), Source{"repository", repo, "lib", "1.0.0"}, installed)
	if err != nil || len(plan.Steps) != 1 || !slices.Equal(plan.Affected, []string{"editor", "toolbar"}) {
		t.Fatal(plan, err)
	}
}

func TestUpgradePlansWithInstalledConsumers(t *testing.T) {
	s := &Index{}
	lib := example("lib", "1.0.0", nil)
	app := example("editor", "1.0.0", map[string]string{"lib": "^1.0.0"})
	child := example("toolbar", "1.0.0", map[string]string{"editor": "*"})
	next := example("editor", "2.0.0", map[string]string{"lib": "^2.0.0"})
	repo := insertCatalog(t, s, []Plugin{
		{"lib", []Release{example("lib", "2.0.0", nil)}},
		{"editor", []Release{next}},
	})
	installed := map[string]Installed{}
	for _, r := range []Release{lib, app, child} {
		id := r.Package.Name
		installed[id] = Installed{Package: r.Package, Previous: Previous{
			Source: Source{"repository", repo, id, "1.0.0"}, Version: "1.0.0", Enabled: true, Revision: "old",
		}}
	}
	if got := Affected([]string{"lib"}, installed); !slices.Equal(got, []string{"editor", "toolbar"}) {
		t.Fatal(got)
	}
	target := Source{"repository", repo, "lib", "2.0.0"}
	plan, err := s.Plan(t.Context(), target, installed)
	if err != nil || len(plan.Steps) != 2 || plan.Steps[1].Action != "update" || plan.Steps[1].Package.Name != "editor" || !slices.Equal(plan.Affected, []string{"toolbar"}) {
		t.Fatal(plan, err)
	}
	// 不能为了满足依赖擅自切换已安装包的来源。
	other := installed["editor"]
	other.Source.RepositoryID = uuid.NewString()
	installed["editor"] = other
	plan, err = s.Plan(t.Context(), target, installed)
	if err != nil || len(plan.Steps) != 0 || len(plan.Blockers) != 1 || plan.Blockers[0].Code != "PLUGIN_DEPENDENCY_VERSION_MISMATCH" {
		t.Fatal(plan, err)
	}
}

func TestManifestContract(t *testing.T) {
	for _, bad := range []string{"fs", "node_modules", "@a/.x", "@a/A", "@x/", "../relative", "-flag"} {
		if ValidName(bad) {
			t.Errorf("accepted invalid name %q", bad)
		}
	}
	for _, bad := range []string{"ftp://example.org/plugins", "https://user@example.org/plugins", "https://example.org/plugins#hash"} {
		if _, ok := RepositoryURL(bad); ok {
			t.Errorf("accepted invalid repository %q", bad)
		}
	}
	for _, bad := range []string{"1", "1.0.0-", "1.0.0-00", "9007199254740992.0.0"} {
		if ValidVersion(bad) {
			t.Errorf("accepted invalid version %q", bad)
		}
	}
	app := example("app", "1.0.0", map[string]string{"app": "*"})
	if app.Package.Validate() == nil {
		t.Error("self dependency accepted")
	}
	if err := Validate([]Plugin{{"different", []Release{example("app", "1.0.0", nil)}}}); err == nil {
		t.Error("different package names accepted")
	}
}

func TestPlannedActivationFollowsOnlyRequiredDependencies(t *testing.T) {
	s := &Index{}
	app := example("app", "2.0.0", map[string]string{"reuse": "*", "upgrade": "^2", "unrelated": "*"})
	app.Package.Nexus.Kind = "application"
	addon := example("addon", "1.0.0", nil)
	addon.Package.Nexus.RequiredFor = []string{"app"}
	repo := insertCatalog(t, s, []Plugin{
		{"app", []Release{app}}, {"addon", []Release{addon}},
		{"upgrade", []Release{example("upgrade", "2.0.0", map[string]string{"child": "*"})}},
		{"child", []Release{example("child", "1.0.0", nil)}},
	})
	installed := map[string]Installed{}
	for _, name := range []string{"app", "reuse", "unrelated", "upgrade"} {
		pkg := example(name, "1.0.0", nil).Package
		installed[name] = Installed{Package: pkg, Previous: Previous{
			Source: Source{"repository", repo, name, pkg.Version}, Version: pkg.Version, Enabled: name == "unrelated",
		}}
	}
	target := Source{"repository", repo, "app", app.Package.Version}
	for _, enabled := range []bool{false, true} {
		if enabled {
			delete(installed, "app")
		}
		plan, err := s.Plan(t.Context(), target, installed)
		if err != nil || len(plan.Steps) != 6 {
			t.Fatal(plan, err)
		}
		for _, step := range plan.Steps {
			want := enabled || step.Package.Name == "unrelated"
			if step.Enabled != want {
				t.Errorf("target enabled=%t: %s %s enabled=%t", enabled, step.Action, step.Package.Name, step.Enabled)
			}
		}
	}
}

func TestEnabledConsumerRequiresTheSameDependenciesOnReuseAndUpdate(t *testing.T) {
	s := &Index{}
	provider := example("provider", "1.0.0", nil).Package
	middle := example("middle", "1.0.0", map[string]string{"provider": "*"}).Package
	repo := insertCatalog(t, s, []Plugin{
		{"root", []Release{
			example("root", "1.1.0", map[string]string{"middle": "^1"}),
			example("root", "2.0.0", map[string]string{"middle": "^2"}),
		}},
		{"middle", []Release{example("middle", "2.0.0", middle.Nexus.DependsOn)}},
	})
	installed := map[string]Installed{}
	for _, pkg := range []Manifest{example("root", "1.0.0", map[string]string{"middle": "^1"}).Package, middle, provider} {
		installed[pkg.Name] = Installed{Package: pkg, Previous: Previous{
			Source: Source{"repository", repo, pkg.Name, pkg.Version}, Version: pkg.Version, Enabled: pkg.Name == "middle",
		}}
	}
	for target, action := range map[string]string{"1.1.0": "reuse", "2.0.0": "update"} {
		plan, err := s.Plan(t.Context(), Source{"repository", repo, "root", target}, installed)
		if err != nil || len(plan.Steps) != 3 || plan.Steps[1].Action != action {
			t.Fatal(plan, err)
		}
		if !plan.Steps[0].Enabled || !plan.Steps[1].Enabled || plan.Steps[2].Enabled {
			t.Fatalf("wrong enabled state on %s: %+v", action, plan.Steps)
		}
	}
}

func TestLabelUTF16Limit(t *testing.T) {
	for _, label := range []string{strings.Repeat("a", 128), strings.Repeat("界", 128), strings.Repeat("📦", 64)} {
		if !validLabel(label) || validLabel(label+"a") {
			t.Errorf("expected a 128-unit limit for %q", label)
		}
	}
	if validLabel(" leading") || validLabel("trailing ") {
		t.Error("accepted a label requiring trimming")
	}
}

func TestManifestRangeLimits(t *testing.T) {
	for _, limit := range []struct{ valid, invalid string }{
		{strings.Repeat("1||", 31) + "1", strings.Repeat("1||", 32) + "1"},
		{"1" + strings.Repeat(" ", 510) + "2", "1" + strings.Repeat(" ", 511) + "2"},
	} {
		if !validRange(limit.valid) || validRange(limit.invalid) {
			t.Fatalf("unexpected range boundary at %d bytes", len(limit.valid))
		}
	}
}

func TestManifestRanges(t *testing.T) {
	raw, err := os.ReadFile("../../../../tests/fixtures/manifest-ranges.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases map[string][]string
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for group, constraints := range cases {
		for _, constraint := range constraints {
			peer := example("consumer", "1.0.0", nil).Package
			peer.PeerDependencies["nexus-terminal"] = constraint
			plugin := example("consumer", "1.0.0", map[string]string{"provider": constraint}).Package
			for _, m := range []Manifest{peer, plugin} {
				if (m.Validate() == nil) != (group == "accepted") {
					t.Errorf("expected %q to be %s", constraint, group)
				}
			}
		}
	}
}

func TestPlanRejectsInconsistentIndexAndCancellation(t *testing.T) {
	index := Index{}
	id := insertCatalog(t, &index, []Plugin{{"app", []Release{example("app", "1.0.0", nil)}}})
	target := Source{"repository", id, "app", "1.0.0"}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if plan, err := index.Plan(ctx, target, nil); err != context.Canceled || len(plan.Steps) != 0 {
		t.Fatal(plan, err)
	}
	index.Plugins["app"][0].Package.Name = "other"
	if plan, err := index.Plan(t.Context(), target, nil); err != errInvalid || len(plan.Steps) != 0 {
		t.Fatal(plan, err)
	}
	index.Plugins["app"][0].Package.Name = "app"
	delete(index.Repositories, id)
	if plan, err := index.Plan(t.Context(), target, nil); err != errInvalid || len(plan.Steps) != 0 {
		t.Fatal(plan, err)
	}
}

func TestOptionalBrowserServices(t *testing.T) {
	consumer := example("viewer", "1.0.0", nil)
	consumer.Package.Nexus.OptionalServices = map[string]string{"extra": "~1.0.0"}
	for _, available := range []string{"", "1.0.1", "2.0.0"} {
		items := []Plugin{{"viewer", []Release{consumer}}}
		if available != "" {
			items = append(items, Plugin{"extra", []Release{example("extra", available, nil)}})
		}
		index := &Index{}
		repo := insertCatalog(t, index, items)
		plan, err := index.Plan(t.Context(), Source{"repository", repo, "viewer", "1.0.0"}, nil)
		if err != nil || len(plan.Steps) != 1 || plan.Steps[0].Package.Name != "viewer" || len(plan.Blockers) != 0 {
			t.Fatalf("optional service %q changed installation: %+v, %v", available, plan, err)
		}
	}
	for name, mutate := range map[string]func(*Nexus){
		"required twice": func(n *Nexus) { n.DependsOn = map[string]string{"extra": "*"} },
		"self":           func(n *Nexus) { n.OptionalServices = map[string]string{"viewer": "*"} },
		"invalid name":   func(n *Nexus) { n.OptionalServices = map[string]string{"invalid name": "*"} },
		"invalid range":  func(n *Nexus) { n.OptionalServices = map[string]string{"extra": "invalid"} },
		"backend only":   func(n *Nexus) { n.Entry = Entry{Backend: "native/backend.so"} },
	} {
		pkg := consumer.Package
		mutate(&pkg.Nexus)
		if pkg.Validate() == nil {
			t.Errorf("accepted %s", name)
		}
	}
}
