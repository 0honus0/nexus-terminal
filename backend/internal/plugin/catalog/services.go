package catalog

import (
	"context"
	"maps"
	"slices"
)

// serviceOptions belong to the preview. Only the explicit selection and its
// resolved installation steps are bound to the revision submitted for commit.
type serviceOptions struct {
	Recommend bool
	Items     []ServiceOption
}

type ServiceOption struct {
	PluginID string `json:"pluginId"`
	Issue    *Issue `json:"issue,omitempty"`
}

func (all Index) Preview(ctx context.Context, target Source, installed map[string]Installed, selected []string, recommend bool) (Plan, []ServiceOption, error) {
	preview := serviceOptions{Recommend: recommend}
	plan, err := all.resolve(ctx, target, installed, selected, &preview)
	return plan, preview.Items, err
}

func (p *resolver) selectServices(out *Plan, selected []string, preview *serviceOptions) error {
	root := p.target.PluginID
	providers := p.chosen[root].Package.Nexus.OptionalServices
	chosen := slices.Clone(selected)
	slices.Sort(chosen)
	for i, id := range chosen {
		_, installed := p.installed[id]
		if _, declared := providers[id]; !declared || installed || i > 0 && chosen[i-1] == id {
			out.Blockers = append(out.Blockers, Issue{Code: "PLUGIN_DEPENDENCY_MISSING", PluginID: id})
			return nil
		}
	}
	p.selected = chosen
	steps, issue := p.solve()
	if err := p.ctx.Err(); err != nil {
		return err
	}
	if issue != nil {
		out.Blockers = append(out.Blockers, *issue)
		return nil
	}
	out.Steps = steps
	out.OptionalServices = chosen
	if preview == nil || len(providers) == 0 {
		return nil
	}
	_, updating := p.installed[root]
	// Try one addition at a time against the same index and already accepted
	// choices. An unavailable suggestion cannot invalidate a working plan.
	for _, id := range slices.Sorted(maps.Keys(providers)) {
		if _, installed := p.installed[id]; installed {
			continue
		}
		option := ServiceOption{PluginID: id}
		if !slices.Contains(out.OptionalServices, id) {
			p.selected = append(slices.Clone(out.OptionalServices), id)
			slices.Sort(p.selected)
			candidate, problem := p.solve()
			if err := p.ctx.Err(); err != nil {
				return err
			}
			option.Issue = problem
			if problem == nil && preview.Recommend && !updating {
				out.OptionalServices = p.selected
				out.Steps = candidate
			}
		}
		preview.Items = append(preview.Items, option)
	}
	return nil
}
