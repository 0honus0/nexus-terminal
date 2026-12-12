// Package market manages installed plugins. The catalog supplies the plan,
// assets verifies the downloaded packages, and only the host worker commits changes.
package market

import (
	"context"
	"database/sql"
	"log/slog"
	"maps"
	"slices"
	"sync"

	"github.com/0honus0/nexus-terminal/internal/assets"
	"github.com/0honus0/nexus-terminal/internal/backend"
	"github.com/0honus0/nexus-terminal/internal/catalog"
)

const PluginID = "@nexus-terminal/marketplace"

type Service struct {
	DB        *sql.DB
	Catalog   *catalog.Service
	Assets    *assets.Store
	Backends  *backend.Service
	Publish   func(pluginID, name string, value any)
	AuthReady func(context.Context, string) bool

	mu sync.Mutex
	// Published maps and operation values are immutable. Readers never wait for a download.
	installed    registry
	authRevision uint64
	operations   []operation
	queue        chan operation
	changes      chan struct{}
	cancel       context.CancelFunc
	worker       sync.WaitGroup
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
		return ctx.Err()
	}
	s.activate(ctx, installed, &batch)
	s.operations = []operation{}
	s.Publish(PluginID, "marketplace.operations", s.operations)
	lifecycle, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.queue = make(chan operation, 32)
	s.changes = make(chan struct{}, 1)
	s.worker.Add(1)
	go s.run(lifecycle)
	return nil
}

func (s *Service) Close() {
	s.mu.Lock()
	if s.cancel == nil {
		s.mu.Unlock()
		s.worker.Wait()
		return
	}
	s.cancel()
	s.cancel = nil
	close(s.queue)
	s.mu.Unlock()
	s.worker.Wait()
	s.mu.Lock()
	current := s.installed
	s.installed = nil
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

func assetIssue(err error, fallback string) string {
	switch err.Error() {
	case "MARKETPLACE_BACKEND_INVALID", "MARKETPLACE_PACKAGE_MISSING", "MARKETPLACE_PACKAGE_IDENTITY_MISMATCH", "MARKETPLACE_PACKAGE_INVALID", "MARKETPLACE_FRONTEND_INVALID", "MARKETPLACE_PLUGIN_FETCH_FAILED":
		return err.Error()
	}
	return fallback
}
