package registry

import (
	"context"
	"errors"
	"maps"

	"github.com/0honus0/nexus-terminal/backend/internal/plugin/catalog"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/registry/api"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/store/api"
)

func (s *Service) Install(ctx context.Context, plan catalog.Plan, expected string, hooks registryapi.InstallHooks) string {
	if hooks.Confirm == nil || hooks.Record == nil || len(plan.Steps) == 0 || len(plan.Blockers) > 0 {
		return failed
	}
	// Register before downloading. Shutdown seals admission under the same
	// lock and waits for rollback cleanup before closing the asset store.
	s.mu.Lock()
	if s.lifetime == nil || s.lifetime.Err() != nil {
		s.mu.Unlock()
		return failed
	}
	s.installing.Add(1)
	current, revision := s.installed, s.inventoryRevision
	s.mu.Unlock()
	defer s.installing.Done()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(s.lifetime, cancel)()
	if revision != expected {
		return changed
	}

	prepared := make(map[string]string, len(plan.Steps))
	defer func() {
		for _, key := range prepared {
			if key != "" {
				s.removeAsset(key)
			}
		}
	}()
	if issue := s.downloadInstall(ctx, current, plan, hooks.Downloading, prepared); issue != "" {
		return issue
	}
	return s.activateInstall(ctx, plan, expected, hooks, prepared)
}

func (s *Service) downloadInstall(ctx context.Context, current registry, plan catalog.Plan, downloading func(string), prepared map[string]string) string {
	for _, st := range plan.Steps {
		id := st.Package.Name
		old, exists := current[id]
		if _, duplicate := prepared[id]; duplicate || s.Reserved(id) || !st.Package.Supported() {
			return "PLUGIN_PACKAGE_INVALID"
		}
		prepared[id] = ""
		if st.Action == "reuse" {
			if !exists {
				return changed
			}
			continue
		}
		if st.Distribution == nil || !catalog.ValidSource(st.Source) || (exists && old.source.RepositoryID != st.Source.RepositoryID) {
			return changed
		}
	}
	for _, st := range plan.Steps {
		if st.Action == "reuse" {
			continue
		}
		id := st.Package.Name
		if downloading != nil {
			downloading(id)
		}
		key, err := s.Assets.Prepare(ctx, st.Package, *st.Distribution)
		if err != nil {
			return assetIssue(err, "PLUGIN_FETCH_FAILED")
		}
		prepared[id] = key
	}

	return ""
}

func (s *Service) activateInstall(ctx context.Context, plan catalog.Plan, expected string, hooks registryapi.InstallHooks, prepared map[string]string) string {
	// A restore or disable/enable can replace live instances even when the
	// content revision is unchanged. Always rebuild from the admitted snapshot.
	if s.acquire(ctx) != nil {
		return failed
	}
	defer s.release()
	current, revision := s.inventorySnapshot()
	if revision != expected {
		return changed
	}
	next := maps.Clone(current)
	for _, st := range plan.Steps {
		id := st.Package.Name
		p := current[id]
		if st.Action != "reuse" {
			p = plugin{pkg: cloneManifest(st.Package), source: st.Source, key: prepared[id]}
		}
		p.enabled = st.Enabled
		next[id] = p
	}
	var batch activations
	defer batch.discard()
	roots := plan.RuntimeChanges(current.baseline())
	if issue := s.prepare(ctx, current, next, roots, &batch); issue != "" {
		return issue
	}

	s.pause(current, &batch)

	committed := false
	err := hooks.Confirm(func() error {
		if committed {
			return registryapi.ErrInventoryChanged
		}
		if err := s.commitInstall(ctx, plan, next, hooks.Record); err != nil {
			return err
		}
		committed = true
		return nil
	})
	// After a real commit these files belong to the registry even if the
	// caller's confirmation step subsequently reports a cancellation.
	if !committed {
		if errors.Is(err, storeapi.ErrStorageReferenced) {
			return referenced
		}
		if errors.Is(err, registryapi.ErrInventoryChanged) {
			return changed
		}
		return failed
	}
	clear(prepared)
	if hooks.Committed != nil {
		hooks.Committed()
	}
	s.activate(s.lifetime, next, &batch)
	for _, st := range plan.Steps {
		id := st.Package.Name
		if old, exists := current[id]; exists && old.key != next[id].key {
			s.removeAsset(old.key)
		}
	}
	return ""
}
