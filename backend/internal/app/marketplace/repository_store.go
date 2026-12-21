package marketplace

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/0honus0/nexus-terminal/backend/internal/plugin/catalog"
	"github.com/google/uuid"
	"github.com/uptrace/bun"
)

func initRepositories(ctx context.Context, tx bun.Tx) error {
	// 首次建表时才登记官方源，允许管理员删除后保持空列表。
	var exists bool
	if err := tx.Tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM sqlite_schema WHERE type='table' AND name='repositories')").Scan(&exists); err != nil {
		return err
	}
	if !exists {
		if _, err := tx.Tx.ExecContext(ctx, `CREATE TABLE repositories (
			id TEXT PRIMARY KEY, url TEXT NOT NULL UNIQUE, label TEXT NOT NULL, catalog TEXT NOT NULL
		)`); err != nil {
			return err
		}
		if _, err := tx.Tx.ExecContext(ctx, `INSERT INTO repositories VALUES (?, ?, 'Nexus Terminal', '[]')`, uuid.NewString(), officialURL); err != nil {
			return err
		}
	}

	return nil
}

func (s *Service) repositories(ctx context.Context) ([]catalog.Repository, error) {
	items := []catalog.Repository{}
	err := s.app.Host.DB.ORM().NewSelect().Table("repositories").Column("id", "url", "label").Order("id").Scan(ctx, &items)
	for i := range items {
		items[i].Official = items[i].URL == officialURL
	}
	return items, err
}

func (s *Service) insertRepository(ctx context.Context, repo catalog.Repository, data string) error {
	s.repositoryMu.Lock()
	defer s.repositoryMu.Unlock()
	result, err := s.app.Host.DB.SQL().ExecContext(ctx, "INSERT INTO repositories VALUES (?,?,?,?) ON CONFLICT(url) DO NOTHING",
		repo.ID, repo.URL, repo.Label, data)

	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return errDuplicate
	}
	return err
}

func (s *Service) writeRepository(ctx context.Context, id, address, label string) error {
	s.repositoryMu.Lock()
	defer s.repositoryMu.Unlock()
	result, err := s.app.Host.DB.SQL().ExecContext(ctx, `UPDATE OR IGNORE repositories SET
		catalog=CASE WHEN url=? THEN catalog ELSE '[]' END, url=?, label=? WHERE id=?`, address, address, label, id)

	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		exists, err := s.app.Host.DB.ORM().NewSelect().Table("repositories").Where("id = ?", id).Exists(ctx)
		if err != nil {
			return err
		}
		if exists {
			return errDuplicate
		}
		return sql.ErrNoRows
	}
	s.invalidateRefresh(id)
	return nil
}

func (s *Service) deleteRepository(ctx context.Context, id string) error {
	s.repositoryMu.Lock()
	defer s.repositoryMu.Unlock()
	_, err := s.app.Host.DB.ORM().NewDelete().Table("repositories").Where("id = ?", id).Exec(ctx)
	if err == nil {
		s.invalidateRefresh(id)
	}
	return err
}

func (s *Service) repositoryAddress(ctx context.Context, id string) (string, error) {
	var address string
	err := s.app.Host.DB.ORM().NewSelect().Table("repositories").Column("url").Where("id = ?", id).Scan(ctx, &address)
	return address, err
}

func (s *Service) saveCatalog(ctx context.Context, id, address, data string) error {
	_, err := s.app.Host.DB.SQL().ExecContext(ctx, "UPDATE repositories SET catalog=? WHERE id=? AND url=?", data, id, address)
	return err
}

func (s *Service) catalogIndex(ctx context.Context) (catalog.Index, error) {
	out := catalog.Index{Repositories: map[string]catalog.Repository{}, Plugins: map[string][]catalog.Release{}}
	rows, err := s.app.Host.DB.SQL().QueryContext(ctx, "SELECT id,url,label,catalog FROM repositories ORDER BY id")
	if err != nil {
		return out, err
	}
	defer rows.Close()
	// Release the shared database connection before parsing and validating manifests.
	type cached struct {
		id   string
		data []byte
	}
	var catalogs []cached
	for rows.Next() {
		var repo catalog.Repository
		var data []byte
		if err := rows.Scan(&repo.ID, &repo.URL, &repo.Label, &data); err != nil {
			return out, err
		}
		repo.Official = repo.URL == officialURL
		out.Repositories[repo.ID] = repo
		catalogs = append(catalogs, cached{repo.ID, data})
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	for i, cache := range catalogs {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		var items []catalog.Plugin
		if err := json.Unmarshal(cache.data, &items); err != nil {
			return out, err
		}
		catalogs[i].data = nil
		for _, p := range items {
			if s.app.Host.Plugins.Reserved(p.ID) {
				continue
			}
			for _, v := range p.Versions {
				if err := ctx.Err(); err != nil {
					return out, err
				}
				// 缓存中的不兼容清单不能阻断其他版本或仓库的展示和解析。
				if !v.ValidFor(p.ID) {
					continue
				}
				v.RepositoryID = cache.id
				out.Plugins[p.ID] = append(out.Plugins[p.ID], v)
			}
		}
	}
	return out, nil
}

func (s *Service) hasRepository(ctx context.Context, address string) (bool, error) {
	return s.app.Host.DB.ORM().NewSelect().Table("repositories").Where("url = ?", address).Exists(ctx)
}
