package catalog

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
	"sync"
	"time"

	"github.com/0honus0/nexus-terminal/internal/platform/web"
	"github.com/google/uuid"
)

const (
	// Go dev 使用独立目录；合入 main 时切回正式目录。
	officialURL = "https://raw.githubusercontent.com/0honus0/nexus-plugin/dev/catalog-dev.json"
	base        = "/api/plugins/%40nexus-terminal%2Fmarketplace"
	maxCatalog  = 8 << 20
)

type Service struct {
	DB       *sql.DB
	lifetime context.Context
	cancel   context.CancelFunc
	mu       sync.Mutex
	active   map[string]*refresh
}

type refresh struct {
	cancel context.CancelFunc
}

func (s *Service) Init(ctx context.Context) error {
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
	s.lifetime, s.cancel = context.WithCancel(context.Background())
	s.active = make(map[string]*refresh)
	return nil
}

func (s *Service) Close() {
	if s.cancel != nil {
		s.cancel()
	}
}

func (s *Service) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET "+base+"/repositories", s.list)
	mux.HandleFunc("POST "+base+"/repositories", s.add)
	mux.HandleFunc("PATCH "+base+"/repositories/{id}", s.update)
	mux.HandleFunc("DELETE "+base+"/repositories/{id}", s.remove)
	mux.HandleFunc("POST "+base+"/repositories/{id}/refresh", s.refresh)
	mux.HandleFunc("GET "+base+"/plugins", s.search)
}

func (s *Service) list(w http.ResponseWriter, r *http.Request) {
	rows, err := s.DB.QueryContext(r.Context(), "SELECT id,url,label FROM repositories ORDER BY id")
	if err != nil {
		web.Fail(w, 500, "HTTP_INTERNAL_ERROR")
		return
	}
	defer rows.Close()
	items := []Repository{}
	for rows.Next() {
		var repo Repository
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

func (s *Service) add(w http.ResponseWriter, r *http.Request) {
	var input struct {
		URL string `json:"url"`
	}
	if !web.Decode(w, r, &input) {
		return
	}
	u, ok := repositoryURL(input.URL)
	if !ok {
		web.Fail(w, 400, "HTTP_INVALID_REQUEST")
		return
	}
	repo := Repository{ID: uuid.NewString(), URL: u.String(), Label: u.Hostname(), Official: u.String() == officialURL}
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
	data, code := s.fetch(ctx, repo.URL)
	if code != "" {
		fetchFailure(w, code)
		return
	}
	s.mu.Lock()
	result, err := s.DB.ExecContext(ctx, "INSERT INTO repositories VALUES (?,?,?,?) ON CONFLICT(url) DO NOTHING",
		repo.ID, repo.URL, repo.Label, data)
	s.mu.Unlock()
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

func (s *Service) update(w http.ResponseWriter, r *http.Request) {
	var input struct {
		URL   string `json:"url"`
		Label string `json:"label"`
	}
	if !web.Decode(w, r, &input) {
		return
	}
	u, ok := repositoryURL(input.URL)
	id, label := r.PathValue("id"), strings.TrimSpace(input.Label)
	if !validID(id) || !ok || label == "" {
		web.Fail(w, 400, "HTTP_INVALID_REQUEST")
		return
	}
	s.mu.Lock()
	result, err := s.DB.ExecContext(r.Context(), `UPDATE OR IGNORE repositories SET
		catalog=CASE WHEN url=? THEN catalog ELSE '[]' END, url=?, label=? WHERE id=?`, u.String(), u.String(), label, id)
	var exists bool
	if err == nil {
		if n, _ := result.RowsAffected(); n == 0 {
			err = s.DB.QueryRowContext(r.Context(), "SELECT EXISTS (SELECT 1 FROM repositories WHERE id=?)", id).Scan(&exists)
			s.mu.Unlock()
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
		s.invalidate(id)
	}
	s.mu.Unlock()
	if err != nil {
		web.Fail(w, 500, "HTTP_INTERNAL_ERROR")
		return
	}
	web.JSON(w, Repository{ID: id, URL: u.String(), Label: label, Official: u.String() == officialURL})
}

func (s *Service) invalidate(id string) {
	if previous := s.active[id]; previous != nil {
		previous.cancel()
		delete(s.active, id)
	}
}

func (s *Service) remove(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validID(id) {
		web.Fail(w, 400, "HTTP_INVALID_REQUEST")
		return
	}
	s.mu.Lock()
	_, err := s.DB.ExecContext(r.Context(), "DELETE FROM repositories WHERE id=?", id)
	if err == nil {
		s.invalidate(id)
	}
	s.mu.Unlock()
	if err != nil {
		web.Fail(w, 500, "HTTP_INTERNAL_ERROR")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) refresh(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validID(id) {
		web.Fail(w, 400, "HTTP_INVALID_REQUEST")
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	current := &refresh{cancel}
	s.mu.Lock()
	s.invalidate(id)
	s.active[id] = current
	s.mu.Unlock()

	var address, data, code string
	err := s.DB.QueryRowContext(ctx, "SELECT url FROM repositories WHERE id=?", id).Scan(&address)
	if err == nil {
		data, code = s.fetch(ctx, address)
	}

	// 在不持锁的情况下下载；只有仍在负责当前地址的请求可以写缓存。
	s.mu.Lock()
	if s.active[id] != current {
		s.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
		return
	}
	delete(s.active, id)
	if err == nil && code == "" {
		_, err = s.DB.ExecContext(ctx, "UPDATE repositories SET catalog=? WHERE id=? AND url=?", data, id, address)
	}
	s.mu.Unlock()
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

func (s *Service) fetch(parent context.Context, address string) (string, string) {
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	stop := context.AfterFunc(s.lifetime, cancel)
	defer stop()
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
	var items []plugin
	if len(body) > maxCatalog || json.Unmarshal(body, &items) != nil || validate(items) != nil {
		return "", errInvalid.Error()
	}
	// 只保存本体使用的清单字段，来源始终由数据库记录决定。
	for i := range items {
		for j := range items[i].Versions {
			items[i].Versions[j].RepositoryID = ""
		}
	}
	raw, err := json.Marshal(items)
	if err != nil {
		return "", errInvalid.Error()
	}
	return string(raw), ""
}

type snapshot struct {
	sources map[string]Repository
	plugins map[string][]release
}

func (s *Service) snapshot(ctx context.Context) (snapshot, error) {
	out := snapshot{sources: map[string]Repository{}, plugins: map[string][]release{}}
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
		var repo Repository
		var data []byte
		if err := rows.Scan(&repo.ID, &repo.URL, &repo.Label, &data); err != nil {
			return out, err
		}
		repo.Official = repo.URL == officialURL
		out.sources[repo.ID] = repo
		catalogs = append(catalogs, cached{repo.ID, data})
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	for i, cache := range catalogs {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		var items []plugin
		if err := json.Unmarshal(cache.data, &items); err != nil {
			return out, err
		}
		catalogs[i].data = nil
		for _, p := range items {
			if err := ctx.Err(); err != nil {
				return out, err
			}
			for _, v := range p.Versions {
				// 缓存中的不兼容清单不能阻断其他版本或仓库的展示和解析。
				if v.Package.Validate() != nil {
					continue
				}
				v.RepositoryID = cache.id
				out.plugins[p.ID] = append(out.plugins[p.ID], v)
			}
		}
	}
	return out, nil
}

func (s *Service) search(w http.ResponseWriter, r *http.Request) {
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
	all, err := s.snapshot(r.Context())
	if err != nil {
		web.Fail(w, 500, "HTTP_INTERNAL_ERROR")
		return
	}
	keyword := strings.ToLower(strings.TrimSpace(q.Get("keyword")))
	items := []plugin{}
	for _, id := range slices.Sorted(maps.Keys(all.plugins)) {
		row := plugin{ID: id}
		var unavailable []release
		for _, v := range all.plugins[id] {
			m := v.Package
			core, _, _ := strings.Cut(m.Version, "+")
			pre := strings.Contains(core, "-")
			if (kind != "" && m.Nexus.Kind != kind) || (filter == "stable" && pre) || (filter == "prerelease" && !pre) || !m.matches(keyword) {
				continue
			}
			// 前端按版本稳定排序；同版优先展示当前宿主可选的来源，保留其他来源供手动查看。
			// 仅复用安装计划的单包判断，不在搜索过程中解析依赖或修改安装来源。
			if len(all.sources) > 1 && len(all.plugins[id]) > 1 {
				c := candidate{Step: Step{Package: m}}
				c.selectDistribution(v.Distributions)
				if c.blocker != nil {
					unavailable = append(unavailable, v)
					continue
				}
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

func (m Manifest) matches(keyword string) bool {
	if keyword == "" {
		return true
	}
	fields := []string{m.Name, m.DisplayName, m.Description}
	for _, t := range m.Nexus.I18n {
		fields = append(fields, t.DisplayName, t.Description)
	}
	return strings.Contains(strings.ToLower(strings.Join(fields, " ")), keyword)
}
