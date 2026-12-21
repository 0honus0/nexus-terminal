package registry

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"sync"

	"github.com/0honus0/nexus-terminal/backend/internal/plugin/assets"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/registry/api"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/runtime"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/runtime/api"
	"github.com/0honus0/nexus-terminal/backend/internal/system/auth/login"
	"github.com/0honus0/nexus-terminal/backend/internal/system/module"
)

type Storage interface {
	CheckDependencies(context.Context, *sql.Tx, string, map[string]string) error
	Remove(context.Context, *sql.Tx, string) error
}

type Service struct {
	Storage  Storage
	Assets   *assets.Store
	Backends *runtime.Service

	installations     registryapi.Installations
	app               *module.Context
	detach            func()
	mu                sync.Mutex
	linked            []linkedPlugin
	active            module.Lifecycle
	installed         registry
	inventoryRevision string
	logins            []login.Method
	public            map[string]string
	authRevision      uint64
	changes           chan struct{}
	installing        sync.WaitGroup
	lifetime          context.Context
	cancel            context.CancelFunc
}

func (*Service) ID() string { return "plugin/registry" }

func (s *Service) Register(app *module.Context) error {
	if s.app != nil {
		return errors.New("registry: already registered")
	}
	if app == nil || app.DB == nil || app.Auth == nil || app.State == nil || s.Storage == nil || s.Assets == nil || s.Backends == nil {
		return errors.New("registry: missing capabilities")
	}
	s.app = app
	return nil
}

func (s *Service) RegisterInstallations(provider registryapi.Installations) error {
	if provider == nil || s.installations != nil {
		return errors.New("registry: invalid or duplicate installation provider")
	}
	s.installations = provider
	return nil
}

func (s *Service) Init(ctx context.Context) error {
	installed, err := s.load(ctx)
	if err != nil {
		return err
	}
	keys := make([]string, 0, len(installed))
	for _, p := range installed {
		keys = append(keys, p.key)
	}
	if err := s.Assets.Collect(ctx, keys); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	var batch activations
	defer batch.discard()
	if issue := s.prepare(ctx, nil, installed, slices.Sorted(maps.Keys(installed)), &batch); issue != "" {
		if err := ctx.Err(); err != nil {
			return err
		}
		return errors.New(issue)
	}
	// Start linked entries only after every package has passed preparation.
	// No source publishes a running snapshot until both sources can activate.
	for _, entry := range s.linked {
		s.active.OnStart(entry.id, entry.plugin.Init, entry.plugin.Close)
	}
	if err := s.active.Start(ctx); err != nil {
		s.active.Close()
		return err
	}
	if err := s.subscribe(); err != nil {
		s.active.Close()
		return err
	}
	s.changes = make(chan struct{}, 1)
	s.lifetime, s.cancel = context.WithCancel(context.Background())
	s.activate(ctx, installed, &batch)
	if err := ctx.Err(); err != nil {
		s.Close()
		return err
	}
	return nil
}

// The owner of the installed snapshot binds live login methods and consumes
// runtime events for the same lifetime. A failed activation releases both.
func (s *Service) subscribe() error {
	remove, err := s.app.Auth.RegisterLogins(s.loginMethods)
	if err != nil {
		return err
	}
	unsubscribe := s.Backends.Subscribe(runtimeapi.Observer{ReadinessChanged: s.ReadinessChanged})
	s.detach = sync.OnceFunc(func() {
		remove()
		unsubscribe()
	})

	return nil
}

func (s *Service) Close() {
	if s.cancel == nil {
		return
	}
	// Signal every producer first so a cancellable task cannot block a
	// different plugin's accepted work while it waits for the mutation slot.
	for _, entry := range slices.Backward(s.linked) {
		if worker, ok := entry.plugin.(interface{ BeginShutdown() }); ok {
			worker.BeginShutdown()
		}
	}
	for _, entry := range slices.Backward(s.linked) {
		if worker, ok := entry.plugin.(interface{ Drain() }); ok {
			worker.Drain()
		}
	}
	s.mu.Lock()
	s.cancel()
	s.cancel = nil
	s.mu.Unlock()
	s.installing.Wait()
	s.detach()
	s.shutdown()
	s.active.Close()
}

// Wait for any accepted restore or installation to commit or roll back.
func (s *Service) shutdown() {
	s.changes <- struct{}{}
	defer func() { <-s.changes }()
	s.mu.Lock()
	current := s.installed
	s.installed = nil
	s.inventoryRevision = ""
	s.logins = nil
	s.public = nil
	s.authRevision++
	s.mu.Unlock()
	order, _ := current.order()
	for _, id := range slices.Backward(order) {
		s.Assets.Activate(id, nil)
		if current[id].pkg.Native() {
			s.Backends.Activate(id, nil)
		}
	}
}

func (s *Service) snapshot() registry {
	current, _ := s.inventorySnapshot()
	return current
}

// A revision identifies the immutable installation facts in this snapshot.
// Runtime readiness is published separately and does not invalidate it.
func (s *Service) inventorySnapshot() (registry, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.installed, s.inventoryRevision
}

func (s *Service) removeAsset(key string) {
	if err := s.Assets.Remove(key); err != nil {
		slog.Warn("PLUGIN_PACKAGE_CLEANUP_FAILED")
	}
}
