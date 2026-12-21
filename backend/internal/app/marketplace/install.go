package marketplace

import (
	"context"
	"database/sql"

	"github.com/0honus0/nexus-terminal/backend/internal/plugin/catalog"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/registry/api"
)

func (s *Service) install(ctx context.Context, op *operation) string {
	if ctx.Err() != nil {
		return failed
	}
	target := *op.Change.Target
	s.progress(op, "validate", target.PluginID)
	baseline := s.app.Host.Plugins.Baseline()
	plan, err := s.resolve(ctx, target, baseline, op.Change.OptionalServices...)
	if err != nil {
		return failed
	}
	if len(plan.Blockers) != 0 || len(plan.Steps) == 0 || catalog.Revision(plan) != op.Change.Revision {
		return changed
	}
	if s.beginAttempt(ctx, target) != nil {
		return failed
	}
	issue := s.app.Host.Plugins.Install(ctx, plan, catalog.Revision(baseline), registryapi.InstallHooks{
		Downloading: func(id string) { s.progress(op, "download", id) },
		Confirm: func(commit func() error) error {
			s.progress(op, "register", target.PluginID)
			return s.confirmPlan(ctx, target, baseline, func(latest catalog.Plan) error {
				if catalog.Revision(latest) != op.Change.Revision {
					return registryapi.ErrInventoryChanged
				}
				return commit()
			}, op.Change.OptionalServices...)
		},
		Record: func(tx *sql.Tx) error { return finishAttempts(ctx, tx, plan) },
		Committed: func() {
			op.Committed = true
			for _, st := range plan.Steps {
				op.Completed = append(op.Completed, st.Package.Name)
			}
			s.progress(op, "activate", target.PluginID)
		},
	})
	if !op.Committed && s.failAttempt(ctx, target.PluginID) != nil {
		s.app.Log.Warn(failed, "pluginId", target.PluginID)
	}
	return issueCode(issue)
}
