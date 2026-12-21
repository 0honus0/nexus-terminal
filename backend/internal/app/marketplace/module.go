package marketplace

import (
	"context"
	"errors"
	"sync"

	"github.com/0honus0/nexus-terminal/backend/internal/hostapi"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/builtin"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/runtime/api"
)

const PluginID = "@nexus-terminal/marketplace"

func init() {
	builtin.Register(PluginID, func() builtin.Plugin { return new(Service) })
}

type Service struct {
	app          *hostapi.AppContext
	detach       func()
	repositoryMu sync.Mutex
	refreshes    map[string]*refresh
	mu           sync.Mutex
	operations   []operation
	queue        chan operation
	downloads    context.Context
	cancel       context.CancelFunc
	worker       sync.WaitGroup
}

func (s *Service) Register(app *hostapi.AppContext) error {
	if s.app != nil {
		return errors.New("marketplace: already registered")
	}
	if app == nil || app.HTTP == nil || app.Host.DB == nil || app.State == nil || app.Host.Plugins == nil || app.Host.Runtime == nil || app.Host.Client == nil || app.Log == nil {
		return errors.New("marketplace: missing capabilities")
	}
	if err := app.Host.DB.Register(initSchema); err != nil {
		return err
	}
	if err := app.Host.Plugins.RegisterInstallations(installations{db: app.Host.DB, state: app.State}); err != nil {
		return err
	}
	s.app = app
	s.registerHTTP(app.HTTP)
	return nil
}

func (s *Service) Init(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.refreshes = make(map[string]*refresh)
	s.detach = s.app.Host.Runtime.Subscribe(runtimeapi.Observer{CleanupChanged: s.publishCleanup})
	s.publishCleanup()
	s.operations = []operation{}
	s.app.State.Publish("marketplace.operations", s.operations)
	s.downloads, s.cancel = context.WithCancel(context.Background())
	s.queue = make(chan operation, 32)
	s.worker.Go(s.run)
	return nil
}

func (s *Service) BeginShutdown() {
	s.mu.Lock()
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
		close(s.queue)
	}
	s.mu.Unlock()
}

// Drain runs before the registry closes its mutation slot.
func (s *Service) Drain() { s.worker.Wait() }

func (s *Service) Close() {
	s.BeginShutdown()
	s.Drain()
	if s.detach != nil {
		s.detach()
		s.detach = nil
	}
}
