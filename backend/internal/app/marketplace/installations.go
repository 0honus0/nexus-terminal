package marketplace

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/0honus0/nexus-terminal/backend/internal/hostapi"
	"github.com/0honus0/nexus-terminal/backend/internal/infra/sqlite/api"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/catalog"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/registry/api"
	"github.com/uptrace/bun"
)

const installationsSchema = `
CREATE TABLE IF NOT EXISTS plugin_installations (
    plugin_id TEXT PRIMARY KEY,
    manifest TEXT NOT NULL,
    repository_id TEXT NOT NULL,
    asset_key TEXT UNIQUE NOT NULL,
    enabled INTEGER NOT NULL CHECK(enabled in (0,1))
);
CREATE TABLE IF NOT EXISTS plugin_retained (
    plugin_id TEXT PRIMARY KEY,
    version TEXT NOT NULL
);
`

func initInstallations(ctx context.Context, tx bun.Tx) error {
	_, err := tx.ExecContext(ctx, installationsSchema)
	return err
}

type installations struct {
	db    sqliteapi.Database
	state hostapi.State
}

func (s installations) PublishRevision(revision string) {
	s.state.Publish("marketplace.inventory", revision)
}

func (s installations) Load(ctx context.Context) ([]registryapi.Installation, error) {
	rows, err := s.db.SQL().QueryContext(ctx, `SELECT plugin_id, manifest, repository_id, asset_key, enabled FROM plugin_installations`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []registryapi.Installation
	for rows.Next() {
		var p registryapi.Installation
		var id string
		var raw []byte
		if err := rows.Scan(&id, &raw, &p.Source.RepositoryID, &p.AssetKey, &p.Enabled); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &p.Package); err != nil {
			return nil, err
		}
		p.Source.Kind, p.Source.PluginID, p.Source.Version = "repository", id, p.Package.Version
		if p.Package.Name != id || !catalog.ValidSource(p.Source) || !p.Package.ValidInstalledEntry() || p.Package.Validate() != nil {
			return nil, errors.New("PLUGIN_PACKAGE_INVALID")
		}
		items = append(items, p)
	}
	return items, rows.Err()
}

func (s installations) Save(ctx context.Context, tx *sql.Tx, p registryapi.Installation) error {
	id := p.Package.Name
	raw, err := json.Marshal(p.Package)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO plugin_installations(plugin_id,manifest,repository_id,asset_key,enabled)
            VALUES(?,?,?,?,?) ON CONFLICT(plugin_id) DO UPDATE SET
            manifest=excluded.manifest, repository_id=excluded.repository_id, asset_key=excluded.asset_key, enabled=excluded.enabled`,
		id, string(raw), p.Source.RepositoryID, p.AssetKey, p.Enabled); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM plugin_retained WHERE plugin_id=?", id); err != nil {
		return err
	}
	return nil
}

func (s installations) Remove(ctx context.Context, tx *sql.Tx, id, version string, keep bool) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM plugin_installations WHERE plugin_id=?", id); err != nil {
		return err
	}
	if keep {
		_, err := tx.ExecContext(ctx, "INSERT INTO plugin_retained(plugin_id,version) VALUES(?,?)", id, version)
		return err
	}
	return nil
}

func (s installations) Forget(ctx context.Context, tx *sql.Tx, id string) (bool, error) {
	result, err := tx.ExecContext(ctx, "DELETE FROM plugin_retained WHERE plugin_id=?", id)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count != 0, err
}

type retained struct {
	ID      string `json:"pluginId"`
	Version string `json:"version"`
}

func (s *Service) retained(ctx context.Context) ([]retained, error) {
	rows, err := s.app.Host.DB.SQL().QueryContext(ctx, "SELECT plugin_id,version FROM plugin_retained ORDER BY plugin_id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	records := []retained{}
	for rows.Next() {
		var item retained
		if err := rows.Scan(&item.ID, &item.Version); err != nil {
			return nil, err
		}
		records = append(records, item)
	}
	return records, rows.Err()
}

func (s installations) SetEnabled(ctx context.Context, id string, enabled bool) error {
	_, err := s.db.ORM().NewUpdate().Table("plugin_installations").Set("enabled = ?", enabled).Where("plugin_id = ?", id).Exec(ctx)
	return err
}
