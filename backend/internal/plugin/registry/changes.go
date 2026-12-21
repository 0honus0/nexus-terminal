package registry

import (
	"context"
	"errors"
	"maps"

	"github.com/0honus0/nexus-terminal/backend/internal/plugin/store/api"
)

const (
	failed     = "PLUGIN_OPERATION_FAILED"
	changed    = "PLUGIN_INSTALL_PLAN_CHANGED"
	referenced = "PLUGIN_DATA_REFERENCED"
)

// Every mutation takes the same slot as backup. Cancellation after admission
// cannot leave a paused instance or interrupt publication after a commit.
func (s *Service) acquire(ctx context.Context) error {
	if s.lifetime == nil {
		return errors.New("registry: not started")
	}
	select {
	case s.changes <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	case <-s.lifetime.Done():
		return context.Canceled
	}
	if err := s.lifetime.Err(); err != nil {
		s.release()
		return err
	}
	if err := ctx.Err(); err != nil {
		s.release()
		return err
	}
	return nil
}

func (s *Service) release() { <-s.changes }

func (s *Service) ClearData(ctx context.Context, id string) string {
	if s.acquire(ctx) != nil {
		return failed
	}
	defer s.release()
	if _, exists := s.snapshot()[id]; exists {
		return "PLUGIN_RUNTIME_CONFLICT"
	}
	if err := s.clearData(ctx, id); err != nil {
		if errors.Is(err, storeapi.ErrStorageReferenced) {
			return referenced
		}
		return "PLUGIN_DATA_CLEAR_FAILED"
	}
	return ""
}

func (s *Service) SetEnabled(ctx context.Context, id string, enabled bool, impact string) string {
	if s.acquire(ctx) != nil {
		return failed
	}
	defer s.release()
	current := s.snapshot()
	p, ok := current[id]
	if !ok || !enabled && current.impact(id).Revision != impact {
		return changed
	}
	if p.enabled == enabled && p.issue == "" {
		return ""
	}
	next := maps.Clone(current)
	p.enabled = enabled
	next[id] = p
	return s.transition(ctx, id, current, next, func() error { return s.installations.SetEnabled(ctx, id, enabled) })
}

func (s *Service) Uninstall(ctx context.Context, id, revision string, keep bool) string {
	if s.acquire(ctx) != nil {
		return failed
	}
	defer s.release()
	current := s.snapshot()
	p, ok := current[id]
	if !ok || current.impact(id).Revision != revision {
		return changed
	}
	if p.pkg.Nexus.Mandatory {
		return "PLUGIN_REQUIRED"
	}
	next := maps.Clone(current)
	delete(next, id)
	issue := s.transition(ctx, id, current, next, func() error { return s.uninstall(ctx, p, keep) })
	if issue == "" {
		s.removeAsset(p.key)
	}
	return issue
}

func (s *Service) transition(ctx context.Context, id string, current, next registry, commit func() error) string {
	var batch activations
	defer batch.discard()
	if issue := s.prepare(ctx, current, next, []string{id}, &batch); issue != "" {
		return issue
	}
	s.pause(current, &batch)
	if err := commit(); err != nil {
		if errors.Is(err, storeapi.ErrStorageReferenced) {
			return referenced
		}
		return failed
	}
	s.activate(s.lifetime, next, &batch)
	return ""
}
