package module

import (
	"context"
	"errors"
	"fmt"

	"github.com/0honus0/nexus-terminal/backend/internal/infra/sqlite"
)

// Registrar is short-lived. Each service gets its own database registration
// scope and shares only the system capabilities in Context.
type Registrar struct {
	Context
	Database *sqlite.Database
	Life     *Lifecycle
	seen     map[string]bool
}

func (r *Registrar) Register(ctx context.Context, services ...Service) error {
	if r.seen == nil {
		r.seen = make(map[string]bool)
	}
	for _, s := range services {
		if s == nil || s.ID() == "" || r.seen[s.ID()] {
			return errors.New("missing or duplicate system module")
		}
		r.seen[s.ID()] = true
	}
	for _, s := range services {
		if err := ctx.Err(); err != nil {
			return err
		}
		scope := r.Context
		scope.DB = r.Database.Scope(s.ID())
		if err := s.Register(&scope); err != nil {
			return fmt.Errorf("register %s: %w", s.ID(), err)
		}
		r.Life.Add(s)
	}
	return nil
}
