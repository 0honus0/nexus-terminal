package market

import (
	"context"
	"errors"
	"maps"

	"github.com/0honus0/nexus-terminal/internal/catalog"
)

// Inventory is immutable. Its revision binds a preview to the exact packages,
// dependency graph and enabled state present on the receiving host.
type Inventory struct {
	Installed map[string]catalog.Installed
	Revision  string
}

func (s *Service) Inventory() Inventory {
	installed := s.snapshot().baseline()
	return Inventory{Installed: installed, Revision: revision(installed)}
}

var ErrInventoryChanged = errors.New("BACKUP_RESTORE_PLAN_CHANGED")

// WithPluginData serializes the database snapshot/commit with marketplace
// operations. On restore, prepare replacements before pausing the old consumers.
// A failed transaction resumes them. A successful one invalidates cached state.
func (s *Service) WithPluginData(ctx context.Context, expected string, restore []string, action func() error) error {
	select {
	case s.changes <- struct{}{}:
		defer func() { <-s.changes }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if expected != s.Inventory().Revision {
		return ErrInventoryChanged
	}
	if len(restore) == 0 {
		return action()
	}
	current := s.snapshot()
	for _, id := range restore {
		if _, ok := current[id]; !ok {
			return ErrInventoryChanged
		}
	}
	next := maps.Clone(current)
	var batch activations
	defer batch.discard()
	if issue := s.prepare(ctx, current, next, restore, &batch); issue != "" {
		return errors.New(issue)
	}
	s.pause(current, &batch)
	if err := action(); err != nil {
		return err
	}
	s.activate(ctx, next, &batch)
	return nil
}
