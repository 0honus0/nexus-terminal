package registry

import (
	"context"
	"fmt"

	"github.com/0honus0/nexus-terminal/backend/internal/plugin/catalog"
)

// Linked describes the lifecycle of a compiled entry. A producer may also
// implement BeginShutdown to stop accepting work and signal cancellation
// without waiting for consumers or releasing resources. After all producers
// have been signaled, optional Drain hooks can wait for accepted work while
// registry operations are still available. Close releases resources last.
type Linked interface {
	Init(context.Context) error
	Close()
}

type linkedPlugin struct {
	id     string
	plugin Linked
}

// Link reserves a compiled entry before any routes or tables are registered.
// Only the registry controls activation, readiness publication and shutdown.
func (s *Service) Link(id string, plugin Linked) error {
	if s.app != nil || !catalog.ValidName(id) || s.Reserved(id) || plugin == nil {
		return fmt.Errorf("invalid or duplicate linked plugin %q", id)
	}
	s.linked = append(s.linked, linkedPlugin{id, plugin})
	return nil
}

func (s *Service) Reserved(id string) bool {
	for _, entry := range s.linked {
		if entry.id == id {
			return true
		}
	}
	return false
}
