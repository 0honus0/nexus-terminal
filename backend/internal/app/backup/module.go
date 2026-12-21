package backup

import (
	"context"
	"errors"
	"sync"

	"github.com/0honus0/nexus-terminal/backend/internal/hostapi"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/builtin"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/store/api"
)

const PluginID = "@nexus-terminal/backup"

func init() {
	builtin.Register(PluginID, func() builtin.Plugin { return new(Service) })
}

type Service struct {
	app     *hostapi.AppContext
	sources []storeapi.Source
	mu      sync.Mutex
	closed  bool
	active  chan struct{}
	current jobStatus

	// Only the operation holding the active slot accesses previews.
	previews []preview
}

func (s *Service) Register(app *hostapi.AppContext) error {
	if s.app != nil {
		return errors.New("backup: already registered")
	}
	if app == nil || app.Host.DB == nil || app.HTTP == nil || app.State == nil || app.Host.Plugins == nil || app.Host.Snapshot == nil || app.Host.Documents == nil || app.Log == nil {
		return errors.New("backup: missing capabilities")
	}
	s.app = app
	s.registerHTTP(app.HTTP)
	return nil
}

func (s *Service) Init(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.sources = s.app.Host.Documents.Sources()
	s.publishStatus()
	return nil
}

func (s *Service) BeginShutdown() {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
}

// A restore may already have returned 202 but still be waiting for the registry.
func (s *Service) Drain() {
	s.mu.Lock()
	done := s.active
	s.mu.Unlock()
	if done != nil {
		<-done
	}
}

func (s *Service) Close() {
	s.BeginShutdown()
	s.Drain()
}
