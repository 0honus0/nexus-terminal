package marketplace

import (
	"context"

	"github.com/0honus0/nexus-terminal/backend/internal/plugin/catalog"
)

// Resolve from a fresh snapshot for both preview and commit.
func (s *Service) resolve(ctx context.Context, target catalog.Source, installed map[string]catalog.Installed, selected ...string) (catalog.Plan, error) {
	index, err := s.catalogIndex(ctx)
	if err != nil {
		return catalog.Plan{}, err
	}
	plan, err := index.Plan(ctx, target, installed, selected...)
	translateIssues(&plan)
	return plan, err
}

func translateIssues(plan *catalog.Plan) {
	for i := range plan.Blockers {
		translateIssue(&plan.Blockers[i])
	}
}

func translateIssue(issue *catalog.Issue) {
	switch issue.Code {
	case catalog.SourceNotFound:
		issue.Code = "MARKETPLACE_PLUGIN_SOURCE_NOT_FOUND"
	case catalog.InstalledUnavailable:
		issue.Code = "MARKETPLACE_INSTALLED_PACKAGE_UNAVAILABLE"
	}
}

// confirmPlan binds the final plan to the repository snapshot during commit.
// The callback must only validate the plan and commit local data.
func (s *Service) confirmPlan(ctx context.Context, target catalog.Source, installed map[string]catalog.Installed, apply func(catalog.Plan) error, selected ...string) error {
	s.repositoryMu.Lock()
	defer s.repositoryMu.Unlock()
	plan, err := s.resolve(ctx, target, installed, selected...)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return apply(plan)
}
