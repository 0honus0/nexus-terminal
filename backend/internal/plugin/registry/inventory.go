package registry

import (
	"context"
	"errors"
	"maps"

	"github.com/0honus0/nexus-terminal/backend/internal/plugin/registry/api"
)

// Only the local registry identifies a dynamic caller. An archive cannot
// grant an installed consumer access outside its recorded dependency graph.
func (s *Service) ValidReference(consumer, provider string, dependencies map[string]string) bool {
	return consumer != provider && (dependencies[provider] != "" || (s.Reserved(consumer) && !s.Reserved(provider)))
}

func (s *Service) Inventory() registryapi.Inventory {
	current, revision := s.inventorySnapshot()
	owners := make(map[string]registryapi.DataOwner, len(current)+len(s.linked))
	for id, p := range current {
		owners[id] = registryapi.DataOwner{
			Version: p.pkg.Version, DependsOn: maps.Clone(p.pkg.Nexus.DependsOn),
			HasStorage: p.pkg.Native(),
		}
	}
	// Linked owners have the same private storage as native packages, including
	// empty namespaces. They never appear in the installed-package HTTP response.
	for _, entry := range s.linked {
		owners[entry.id] = registryapi.DataOwner{Version: registryapi.LinkedStorageVersion, HasStorage: true}
	}
	return registryapi.Inventory{Owners: owners, Revision: revision}
}

// WithPluginData serializes the database snapshot/commit with registry
// operations. On restore, prepare replacements before pausing the old consumers.
// A failed transaction resumes them. A successful one invalidates cached state.
func (s *Service) WithPluginData(ctx context.Context, expected string, restore []string, action func() error) error {
	if err := s.acquire(ctx); err != nil {
		return err
	}
	defer s.release()
	current, revision := s.inventorySnapshot()
	if expected != revision {
		return registryapi.ErrInventoryChanged
	}
	// Only dynamically loaded owners can be paused and replaced.
	var roots []string
	for _, id := range restore {
		if _, ok := current[id]; ok {
			roots = append(roots, id)
		} else if !s.Reserved(id) {
			return registryapi.ErrInventoryChanged
		}
	}
	if len(roots) == 0 {
		return action()
	}
	next := maps.Clone(current)
	var batch activations
	defer batch.discard()
	if issue := s.prepare(ctx, current, next, roots, &batch); issue != "" {
		return errors.New(issue)
	}
	s.pause(current, &batch)
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := action(); err != nil {
		return err
	}
	// 提交后由登记模块负责重新发布，恢复超时不能使其他登录插件丢失就绪状态。
	s.activate(s.lifetime, next, &batch)
	return nil
}
