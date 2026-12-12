package market

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/0honus0/nexus-terminal/internal/catalog"
	"github.com/Masterminds/semver/v3"
)

const schema = `
CREATE TABLE IF NOT EXISTS market_installed (
    plugin_id TEXT PRIMARY KEY,
    manifest TEXT NOT NULL,
    repository_id TEXT NOT NULL,
    asset_key TEXT UNIQUE NOT NULL,
    enabled INTEGER NOT NULL CHECK(enabled in (0,1))
);
CREATE TABLE IF NOT EXISTS market_retained (
    plugin_id TEXT PRIMARY KEY,
    version TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS market_attempts (
    plugin_id TEXT PRIMARY KEY,
    version TEXT NOT NULL,
    repository_id TEXT NOT NULL,
    state TEXT NOT NULL CHECK(state in ('installing','interrupted','failed'))
);
UPDATE market_attempts SET state='interrupted' WHERE state='installing';
`

func (s *Service) load(ctx context.Context) (registry, error) {
	if _, err := s.DB.ExecContext(ctx, schema); err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT plugin_id, manifest, repository_id, asset_key, enabled FROM market_installed`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := registry{}
	for rows.Next() {
		var p plugin
		var id string
		var raw []byte
		if err := rows.Scan(&id, &raw, &p.source.RepositoryID, &p.key, &p.enabled); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &p.pkg); err != nil {
			return nil, err
		}
		p.source.Kind, p.source.PluginID, p.source.Version = "repository", id, p.pkg.Version
		if p.pkg.Name != id || !catalog.ValidSource(p.source) || (!p.pkg.BrowserOnly() && !p.pkg.Native()) || p.pkg.Validate() != nil {
			return nil, errors.New("MARKETPLACE_PACKAGE_INVALID")
		}
		items[id] = p
	}
	return items, rows.Err()
}

// A retry may only advance the installed version. Choosing a version
// explicitly remains a separate operation, including an intentional downgrade.
func superseded(installed, attempted string) bool {
	current, err := semver.StrictNewVersion(installed)
	if err != nil {
		return false
	}
	target, err := semver.StrictNewVersion(attempted)
	return err == nil && !current.LessThan(target)
}

func (s *Service) retryable(ctx context.Context, target catalog.Source, current registry) (bool, error) {
	if installed, ok := current[target.PluginID]; ok && superseded(installed.pkg.Version, target.Version) {
		return false, nil
	}
	var exists bool
	err := s.DB.QueryRowContext(ctx, `SELECT EXISTS (
        SELECT 1 FROM market_attempts
        WHERE plugin_id=? AND version=? AND repository_id=? AND state IN ('failed','interrupted')
    )`, target.PluginID, target.Version, target.RepositoryID).Scan(&exists)
	return exists, err
}

// Save the complete install set and remove its attempt marker in the same transaction.
// A crash leaves either the old records plus an interrupted attempt, or the new set.
func (s *Service) commitInstall(ctx context.Context, plan catalog.Plan, next registry) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, step := range plan.Steps {
		id := step.Package.Name
		p := next[id]
		raw, err := json.Marshal(p.pkg)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO market_installed(plugin_id,manifest,repository_id,asset_key,enabled)
            VALUES(?,?,?,?,?) ON CONFLICT(plugin_id) DO UPDATE SET
            manifest=excluded.manifest, repository_id=excluded.repository_id, asset_key=excluded.asset_key, enabled=excluded.enabled`,
			id, string(raw), p.source.RepositoryID, p.key, p.enabled); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM market_retained WHERE plugin_id=?", id); err != nil {
			return err
		}
		// Installed identity is the plugin ID, even if a different repository
		// supplied the dependency. Preserve attempts for newer versions only.
		if id != plan.Target.PluginID {
			var attempted string
			err = tx.QueryRowContext(ctx, "SELECT version FROM market_attempts WHERE plugin_id=?", id).Scan(&attempted)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			if !superseded(p.pkg.Version, attempted) {
				continue
			}
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM market_attempts WHERE plugin_id=?", id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Service) uninstall(ctx context.Context, p plugin, keep bool) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "DELETE FROM market_installed WHERE plugin_id=?", p.pkg.Name); err != nil {
		return err
	}
	if keep {
		_, err = tx.ExecContext(ctx, "INSERT INTO market_retained(plugin_id,version) VALUES(?,?)", p.pkg.Name, p.pkg.Version)
	} else {
		err = clearStorage(ctx, tx, p.pkg.Name)
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Service) clearData(ctx context.Context, id string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, "DELETE FROM market_retained WHERE plugin_id=?", id)
	if err != nil {
		return err
	}
	if count, err := result.RowsAffected(); err != nil || count == 0 {
		return err
	}
	if err := clearStorage(ctx, tx, id); err != nil {
		return err
	}
	return tx.Commit()
}

var errReferenced = errors.New("MARKETPLACE_PLUGIN_DATA_REFERENCED")

// 删除提供方前先核对保留数据产生的引用。消费方注销数据时，在同一事务撤销其引用。
// 停用、升级和保留数据卸载均不移除引用。
func clearStorage(ctx context.Context, tx *sql.Tx, id string) error {
	var referenced bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM backend_references WHERE provider_id=?)", id).Scan(&referenced); err != nil {
		return err
	}
	if referenced {
		return errReferenced
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM backend_references WHERE consumer_id=?", id); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "DELETE FROM backend_storage WHERE plugin_id=?", id)
	return err
}

type retained struct {
	ID      string `json:"pluginId"`
	Version string `json:"version"`
}

func (s *Service) retained(ctx context.Context) ([]retained, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT plugin_id,version FROM market_retained ORDER BY plugin_id")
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

type attempt struct {
	Target catalog.Source `json:"target"`
	State  string         `json:"state"`
}

func (s *Service) attempts(ctx context.Context) ([]attempt, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT plugin_id,version,repository_id,state FROM market_attempts ORDER BY plugin_id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	records := []attempt{}
	for rows.Next() {
		var item attempt
		item.Target.Kind = "repository"
		if err := rows.Scan(&item.Target.PluginID, &item.Target.Version, &item.Target.RepositoryID, &item.State); err != nil {
			return nil, err
		}
		records = append(records, item)
	}
	return records, rows.Err()
}
