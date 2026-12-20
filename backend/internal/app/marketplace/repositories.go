package marketplace

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/0honus0/nexus-terminal/backend/internal/platform/web"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/catalog"
	"github.com/google/uuid"
)

const (
	invalidCatalog = "MARKETPLACE_REPOSITORY_CATALOG_INVALID"
	repositoryBase = "/api/plugins/%40nexus-terminal%2Fmarketplace"
	maxCatalog     = 8 << 20
)

type refresh struct {
	cancel context.CancelFunc
}

func (s *Service) initRepositories(ctx context.Context) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// 首次建表时才登记官方源，允许管理员删除后保持空列表。
	var exists bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM sqlite_schema WHERE type='table' AND name='repositories')").Scan(&exists); err != nil {
		return err
	}
	if !exists {
		if _, err := tx.ExecContext(ctx, `CREATE TABLE repositories (
			id TEXT PRIMARY KEY, url TEXT NOT NULL UNIQUE, label TEXT NOT NULL, catalog TEXT NOT NULL
		)`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO repositories VALUES (?, ?, 'Nexus Terminal', '[]')`, uuid.NewString(), officialURL); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}

	s.refreshes = make(map[string]*refresh)
	return nil
}

func (s *Service) registerRepositories(mux *http.ServeMux) {
	mux.HandleFunc("GET "+repositoryBase+"/repositories", s.listRepositories)
	mux.HandleFunc("POST "+repositoryBase+"/repositories", s.addRepository)
	mux.HandleFunc("PATCH "+repositoryBase+"/repositories/{id}", s.updateRepository)
	mux.HandleFunc("DELETE "+repositoryBase+"/repositories/{id}", s.removeRepository)
	mux.HandleFunc("POST "+repositoryBase+"/repositories/{id}/refresh", s.refreshRepository)
	mux.HandleFunc("GET "+repositoryBase+"/plugins", s.searchCatalog)
}

func (s *Service) listRepositories(w http.ResponseWriter, r *http.Request) {
	rows, err := s.DB.QueryContext(r.Context(), "SELECT id,url,label FROM repositories ORDER BY id")
	if err != nil {
		web.Fail(w, 500, "HTTP_INTERNAL_ERROR")
		return
	}
	defer rows.Close()
	items := []catalog.Repository{}
	for rows.Next() {
		var repo catalog.Repository
		if rows.Scan(&repo.ID, &repo.URL, &repo.Label) != nil {
			web.Fail(w, 500, "HTTP_INTERNAL_ERROR")
			return
		}
		repo.Official = repo.URL == officialURL
		items = append(items, repo)
	}
	if rows.Err() != nil {
		web.Fail(w, 500, "HTTP_INTERNAL_ERROR")
		return
	}
	web.JSON(w, map[string]any{"items": items})
}

func (s *Service) addRepository(w http.ResponseWriter, r *http.Request) {
	var input struct {
		URL string `json:"url"`
	}
	if !web.Decode(w, r, &input) {
		return
	}
	u, ok := catalog.RepositoryURL(input.URL)
	if !ok {
		web.Fail(w, 400, "HTTP_INVALID_REQUEST")
		return
	}
	repo := catalog.Repository{ID: uuid.NewString(), URL: u.String(), Label: u.Hostname(), Official: u.String() == officialURL}
	ctx := r.Context()
	var exists bool
	if s.DB.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM repositories WHERE url=?)", repo.URL).Scan(&exists) != nil {
		web.Fail(w, 500, "HTTP_INTERNAL_ERROR")
		return
	}
	if exists {
		web.Fail(w, 409, "MARKETPLACE_REPOSITORY_ALREADY_EXISTS")
		return
	}
	data, code := s.fetchCatalog(ctx, repo.URL)
	if code != "" {
		fetchFailure(w, code)
		return
	}
	s.repositoryMu.Lock()
	result, err := s.DB.ExecContext(ctx, "INSERT INTO repositories VALUES (?,?,?,?) ON CONFLICT(url) DO NOTHING",
		repo.ID, repo.URL, repo.Label, data)
	s.repositoryMu.Unlock()
	if err != nil {
		web.Fail(w, 500, "HTTP_INTERNAL_ERROR")
		return
	}
	if n, _ := result.RowsAffected(); n == 0 {
		web.Fail(w, 409, "MARKETPLACE_REPOSITORY_ALREADY_EXISTS")
		return
	}
	web.JSONStatus(w, 201, repo)
}

func (s *Service) updateRepository(w http.ResponseWriter, r *http.Request) {
	var input struct {
		URL   string `json:"url"`
		Label string `json:"label"`
	}
	if !web.Decode(w, r, &input) {
		return
	}
	u, ok := catalog.RepositoryURL(input.URL)
	id, label := r.PathValue("id"), strings.TrimSpace(input.Label)
	if !catalog.ValidRepositoryID(id) || !ok || label == "" {
		web.Fail(w, 400, "HTTP_INVALID_REQUEST")
		return
	}
	s.repositoryMu.Lock()
	result, err := s.DB.ExecContext(r.Context(), `UPDATE OR IGNORE repositories SET
		catalog=CASE WHEN url=? THEN catalog ELSE '[]' END, url=?, label=? WHERE id=?`, u.String(), u.String(), label, id)
	var exists bool
	if err == nil {
		if n, _ := result.RowsAffected(); n == 0 {
			err = s.DB.QueryRowContext(r.Context(), "SELECT EXISTS (SELECT 1 FROM repositories WHERE id=?)", id).Scan(&exists)
			s.repositoryMu.Unlock()
			switch {
			case err != nil:
				web.Fail(w, 500, "HTTP_INTERNAL_ERROR")
			case exists:
				web.Fail(w, 409, "MARKETPLACE_REPOSITORY_ALREADY_EXISTS")
			default:
				web.Fail(w, 404, "MARKETPLACE_REPOSITORY_NOT_FOUND")
			}
			return
		}
		s.invalidateRefresh(id)
	}
	s.repositoryMu.Unlock()
	if err != nil {
		web.Fail(w, 500, "HTTP_INTERNAL_ERROR")
		return
	}
	web.JSON(w, catalog.Repository{ID: id, URL: u.String(), Label: label, Official: u.String() == officialURL})
}

func (s *Service) invalidateRefresh(id string) {
	if previous := s.refreshes[id]; previous != nil {
		previous.cancel()
		delete(s.refreshes, id)
	}
}

func (s *Service) removeRepository(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !catalog.ValidRepositoryID(id) {
		web.Fail(w, 400, "HTTP_INVALID_REQUEST")
		return
	}
	s.repositoryMu.Lock()
	_, err := s.DB.ExecContext(r.Context(), "DELETE FROM repositories WHERE id=?", id)
	if err == nil {
		s.invalidateRefresh(id)
	}
	s.repositoryMu.Unlock()
	if err != nil {
		web.Fail(w, 500, "HTTP_INTERNAL_ERROR")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) refreshRepository(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !catalog.ValidRepositoryID(id) {
		web.Fail(w, 400, "HTTP_INVALID_REQUEST")
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	current := &refresh{cancel}
	s.repositoryMu.Lock()
	s.invalidateRefresh(id)
	s.refreshes[id] = current
	s.repositoryMu.Unlock()

	var address, data, code string
	err := s.DB.QueryRowContext(ctx, "SELECT url FROM repositories WHERE id=?", id).Scan(&address)
	if err == nil {
		data, code = s.fetchCatalog(ctx, address)
	}

	// 在不持锁的情况下下载；只有仍在负责当前地址的请求可以写缓存。
	s.repositoryMu.Lock()
	if s.refreshes[id] != current {
		s.repositoryMu.Unlock()
		w.WriteHeader(http.StatusNoContent)
		return
	}
	delete(s.refreshes, id)
	if err == nil && code == "" {
		_, err = s.DB.ExecContext(ctx, "UPDATE repositories SET catalog=? WHERE id=? AND url=?", data, id, address)
	}
	s.repositoryMu.Unlock()
	switch {
	case errors.Is(err, sql.ErrNoRows):
		web.Fail(w, 404, "MARKETPLACE_REPOSITORY_NOT_FOUND")
	case err != nil:
		web.Fail(w, 500, "HTTP_INTERNAL_ERROR")
	case code != "":
		fetchFailure(w, code)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func fetchFailure(w http.ResponseWriter, code string) {
	status := 502
	if code == "MARKETPLACE_REPOSITORY_FETCH_TIMEOUT" {
		status = 504
	}
	web.Fail(w, status, code)
}

func (s *Service) fetchCatalog(parent context.Context, address string) (string, string) {
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	stop := context.AfterFunc(s.lifetime, cancel)
	defer stop()
	if s.lifetime.Err() != nil {
		return "", "MARKETPLACE_REPOSITORY_FETCH_FAILED"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return "", "MARKETPLACE_REPOSITORY_FETCH_FAILED"
	}
	res, err := http.DefaultClient.Do(req)
	var body []byte
	if err == nil {
		defer res.Body.Close()
		switch res.StatusCode {
		case 401, 403:
			return "", "MARKETPLACE_REPOSITORY_ACCESS_DENIED"
		case 404, 410:
			return "", "MARKETPLACE_REPOSITORY_CATALOG_NOT_FOUND"
		case 429:
			return "", "MARKETPLACE_REPOSITORY_RATE_LIMITED"
		}
		if res.StatusCode >= 500 {
			return "", "MARKETPLACE_REPOSITORY_SERVICE_UNAVAILABLE"
		}
		if res.StatusCode < 200 || res.StatusCode >= 300 {
			return "", "MARKETPLACE_REPOSITORY_HTTP_FAILED"
		}
		body, err = io.ReadAll(io.LimitReader(res.Body, maxCatalog+1))
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "", "MARKETPLACE_REPOSITORY_FETCH_TIMEOUT"
	}
	if err != nil || ctx.Err() != nil {
		return "", "MARKETPLACE_REPOSITORY_FETCH_FAILED"
	}
	var items []catalog.Plugin
	if len(body) > maxCatalog || json.Unmarshal(body, &items) != nil || catalog.Validate(items) != nil {
		return "", invalidCatalog
	}
	// 只保存本体使用的清单字段，来源始终由数据库记录决定。
	for i := range items {
		for j := range items[i].Versions {
			items[i].Versions[j].RepositoryID = ""
		}
	}
	raw, err := json.Marshal(items)
	if err != nil {
		return "", invalidCatalog
	}
	if ctx.Err() != nil || s.lifetime.Err() != nil {
		return "", "MARKETPLACE_REPOSITORY_FETCH_FAILED"
	}
	return string(raw), ""
}

func (s *Service) catalogIndex(ctx context.Context) (catalog.Index, error) {
	out := catalog.Index{Repositories: map[string]catalog.Repository{}, Plugins: map[string][]catalog.Release{}}
	rows, err := s.DB.QueryContext(ctx, "SELECT id,url,label,catalog FROM repositories ORDER BY id")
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
			if slices.Contains(s.Builtins, p.ID) {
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

func (s *Service) searchCatalog(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	for key, values := range q {
		if len(values) != 1 || (key != "keyword" && key != "kind" && key != "release") {
			web.Fail(w, 400, "HTTP_INVALID_REQUEST")
			return
		}
	}
	kind, filter := q.Get("kind"), q.Get("release")
	if q.Has("kind") && kind != "application" && kind != "extension" || q.Has("release") && filter != "all" && filter != "stable" && filter != "prerelease" {
		web.Fail(w, 400, "HTTP_INVALID_REQUEST")
		return
	}
	all, err := s.catalogIndex(r.Context())
	if err != nil {
		web.Fail(w, 500, "HTTP_INTERNAL_ERROR")
		return
	}
	keyword := strings.ToLower(strings.TrimSpace(q.Get("keyword")))
	items := []catalog.Plugin{}
	for _, id := range slices.Sorted(maps.Keys(all.Plugins)) {
		row := catalog.Plugin{ID: id}
		var unavailable []catalog.Release
		for _, v := range all.Plugins[id] {
			if r.Context().Err() != nil {
				return
			}
			m := v.Package
			core, _, _ := strings.Cut(m.Version, "+")
			pre := strings.Contains(core, "-")
			if (kind != "" && m.Nexus.Kind != kind) || (filter == "stable" && pre) || (filter == "prerelease" && !pre) || !matches(m, keyword) {
				continue
			}
			// 前端按版本稳定排序；同版优先展示当前宿主可选的来源，保留其他来源供手动查看。
			// 仅复用安装计划的单包判断，不在搜索过程中解析依赖或修改安装来源。
			if len(all.Repositories) > 1 && len(all.Plugins[id]) > 1 && !v.Selectable() {
				unavailable = append(unavailable, v)
				continue
			}
			row.Versions = append(row.Versions, v)
		}
		row.Versions = append(row.Versions, unavailable...)
		if len(row.Versions) > 0 {
			items = append(items, row)
		}
	}
	web.JSON(w, map[string]any{"items": items})
}

func matches(m catalog.Manifest, keyword string) bool {
	if keyword == "" {
		return true
	}
	fields := []string{m.Name, m.DisplayName, m.Description}
	for _, t := range m.Nexus.I18n {
		fields = append(fields, t.DisplayName, t.Description)
	}
	return strings.Contains(strings.ToLower(strings.Join(fields, " ")), keyword)
}

// Resolve from a fresh snapshot for both preview and commit.
func (s *Service) resolve(ctx context.Context, target catalog.Source, installed map[string]catalog.Installed, selected ...string) (catalog.Plan, error) {
	index, err := s.catalogIndex(ctx)
	if err != nil {
		return catalog.Plan{}, err
	}
	plan, err := index.Plan(ctx, target, installed, selected...)
	translateIssues(&plan)
	return plan, err
}

func translateIssues(plan *catalog.Plan) {
	for i := range plan.Blockers {
		translateIssue(&plan.Blockers[i])
	}
}

func translateIssue(issue *catalog.Issue) {
	switch issue.Code {
	case catalog.SourceNotFound:
		issue.Code = "MARKETPLACE_PLUGIN_SOURCE_NOT_FOUND"
	case catalog.InstalledUnavailable:
		issue.Code = "MARKETPLACE_INSTALLED_PACKAGE_UNAVAILABLE"
	}
}

// confirmPlan binds the final plan to the repository snapshot during commit.
// The callback must only validate the plan and commit local data.
func (s *Service) confirmPlan(ctx context.Context, target catalog.Source, installed map[string]catalog.Installed, apply func(catalog.Plan) error, selected ...string) error {
	s.repositoryMu.Lock()
	defer s.repositoryMu.Unlock()
	plan, err := s.resolve(ctx, target, installed, selected...)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return apply(plan)
}
