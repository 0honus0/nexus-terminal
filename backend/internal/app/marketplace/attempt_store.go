package marketplace

import (
	"context"
	"database/sql"
	"errors"

	"github.com/0honus0/nexus-terminal/backend/internal/plugin/catalog"
	"github.com/Masterminds/semver/v3"
)

const attemptsSchema = `CREATE TABLE IF NOT EXISTS market_attempts (
    plugin_id TEXT PRIMARY KEY,
    version TEXT NOT NULL,
    repository_id TEXT NOT NULL,
    state TEXT NOT NULL CHECK(state in ('installing','interrupted','failed'))
);
UPDATE market_attempts SET state='interrupted' WHERE state='installing';
`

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

func (s *Service) retryable(ctx context.Context, target catalog.Source, current map[string]catalog.Installed) (bool, error) {
	if installed, ok := current[target.PluginID]; ok && superseded(installed.Package.Version, target.Version) {
		return false, nil
	}
	var exists bool
	err := s.app.Host.DB.SQL().QueryRowContext(ctx, `SELECT EXISTS (
        SELECT 1 FROM market_attempts
        WHERE plugin_id=? AND version=? AND repository_id=? AND state IN ('failed','interrupted')
    )`, target.PluginID, target.Version, target.RepositoryID).Scan(&exists)
	return exists, err
}

func finishAttempts(ctx context.Context, tx *sql.Tx, plan catalog.Plan) error {
	for _, step := range plan.Steps {
		id := step.Package.Name
		// Installed identity is the plugin ID, even if a different repository
		// supplied the dependency. Preserve attempts for newer versions only.
		if id != plan.Target.PluginID {
			var attempted string
			err := tx.QueryRowContext(ctx, "SELECT version FROM market_attempts WHERE plugin_id=?", id).Scan(&attempted)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			if !superseded(step.Package.Version, attempted) {
				continue
			}
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM market_attempts WHERE plugin_id=?", id); err != nil {
			return err
		}
	}

	return nil
}

type attempt struct {
	Target catalog.Source `json:"target"`
	State  string         `json:"state"`
}

func (s *Service) attempts(ctx context.Context) ([]attempt, error) {
	rows, err := s.app.Host.DB.SQL().QueryContext(ctx, "SELECT plugin_id,version,repository_id,state FROM market_attempts ORDER BY plugin_id")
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

func (s *Service) beginAttempt(ctx context.Context, target catalog.Source) error {
	_, err := s.app.Host.DB.SQL().ExecContext(ctx, "INSERT OR REPLACE INTO market_attempts(plugin_id,version,repository_id,state) VALUES(?,?,?,'installing')", target.PluginID, target.Version, target.RepositoryID)
	return err
}

func (s *Service) failAttempt(ctx context.Context, id string) error {
	state := "failed"
	if ctx.Err() != nil {
		state = "interrupted"
	}
	_, err := s.app.Host.DB.ORM().NewUpdate().Table("market_attempts").Set("state = ?", state).Where("plugin_id = ? AND state = 'installing'", id).Exec(context.WithoutCancel(ctx))
	return err
}

func (s *Service) dismissAttempt(ctx context.Context, id string) error {
	_, err := s.app.Host.DB.ORM().NewDelete().Table("market_attempts").Where("plugin_id = ? AND state != ?", id, "installing").Exec(ctx)
	return err
}
