package registry

import (
	"context"
	"database/sql"
	"errors"

	"github.com/0honus0/nexus-terminal/backend/internal/plugin/catalog"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/registry/api"
)

func (s *Service) load(ctx context.Context) (registry, error) {
	if s.installations == nil {
		return nil, errors.New("registry: missing installation provider")
	}
	entries, err := s.installations.Load(ctx)
	if err != nil {
		return nil, err
	}
	items := make(registry, len(entries))
	for _, entry := range entries {
		id := entry.Package.Name
		if _, exists := items[id]; exists || s.Reserved(id) {
			return nil, errors.New("PLUGIN_PACKAGE_INVALID")
		}
		items[id] = plugin{pkg: cloneManifest(entry.Package), source: entry.Source, key: entry.AssetKey, enabled: entry.Enabled}
	}
	return items, nil
}

func (s *Service) commitInstall(ctx context.Context, plan catalog.Plan, next registry, record func(*sql.Tx) error) error {
	tx, err := s.app.DB.SQL().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, step := range plan.Steps {
		id := step.Package.Name
		p := next[id]
		if err := s.Storage.CheckDependencies(ctx, tx, id, p.pkg.Nexus.DependsOn); err != nil {
			return err
		}
		entry := registryapi.Installation{Package: cloneManifest(p.pkg), Source: p.source, AssetKey: p.key, Enabled: p.enabled}
		if err := s.installations.Save(ctx, tx, entry); err != nil {
			return err
		}
	}
	if err := record(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Service) uninstall(ctx context.Context, p plugin, keep bool) error {
	tx, err := s.app.DB.SQL().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := s.installations.Remove(ctx, tx, p.pkg.Name, p.pkg.Version, keep); err != nil {
		return err
	}
	if !keep {
		if err := s.Storage.Remove(ctx, tx, p.pkg.Name); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Service) clearData(ctx context.Context, id string) error {
	tx, err := s.app.DB.SQL().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	removed, err := s.installations.Forget(ctx, tx, id)
	if err != nil || !removed {
		return err
	}
	if err := s.Storage.Remove(ctx, tx, id); err != nil {
		return err
	}
	return tx.Commit()
}
