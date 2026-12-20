// Package marketplace owns repositories and the lifecycle of installed plugins.
// Preview and commit use catalog's planner and assets verifies downloaded packages.
package marketplace

import (
	"context"
	"database/sql"
	"log/slog"
	"maps"
	"slices"
	"sync"

	"github.com/0honus0/nexus-terminal/backend/internal/platform/auth"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/assets"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/runtime"
)

const PluginID = "@nexus-terminal/marketplace"

type Service struct {
	DB        *sql.DB
	Builtins  []string // Services initialized by the host and reserved from installation.
	Assets    *assets.Store
	Backends  *runtime.Service
	Publish   func(pluginID, name string, value any)
	AuthReady func(context.Context, auth.LoginProvider) bool

	repositoryMu sync.Mutex
	refreshes    map[string]*refresh

	mu sync.Mutex
	// Published maps and operation values are immutable. Readers never wait for a download.
	installed    registry
	logins       []auth.Login
	public       map[string]string
	authRevision uint64
	operations   []operation
	queue        chan operation
	changes      chan struct{}
	lifetime     context.Context
	cancel       context.CancelFunc
	worker       sync.WaitGroup
}

func (s *Service) Init(ctx context.Context) error {
	if err := s.initRepositories(ctx); err != nil {
		return err
	}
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
		return ctx.Err()
	}
	s.changes = make(chan struct{}, 1)
	s.activate(ctx, installed, &batch)
	if err := ctx.Err(); err != nil {
		s.shutdown()
		return err
	}
	s.operations = []operation{}
	s.Publish(PluginID, "marketplace.operations", s.operations)
	s.lifetime, s.cancel = context.WithCancel(context.Background())
	s.queue = make(chan operation, 32)
	s.worker.Go(s.run)
	return nil
}

func (s *Service) Close() {
	s.mu.Lock()
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
		close(s.queue)
	}
	s.mu.Unlock()
	s.worker.Wait()
}

// 关闭时仍由工作协程持有变更权，确保已受理的恢复先提交或回滚。
func (s *Service) shutdown() {
	s.changes <- struct{}{}
	defer func() { <-s.changes }()
	s.mu.Lock()
	current := s.installed
	s.installed = nil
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
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.installed
}

func (s *Service) removeAsset(key string) {
	if err := s.Assets.Remove(key); err != nil {
		slog.Warn("MARKETPLACE_PACKAGE_CLEANUP_FAILED")
	}
}
