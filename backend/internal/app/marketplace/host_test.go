package marketplace

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/0honus0/nexus-terminal/backend/internal/hostapi"
	"github.com/0honus0/nexus-terminal/backend/internal/infra/httpserver"
	"github.com/0honus0/nexus-terminal/backend/internal/infra/sqlite"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/assets"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/catalog"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/entries"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/registry"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/registry/api"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/runtime"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/store"
	"github.com/0honus0/nexus-terminal/backend/internal/system/auth"
	"github.com/0honus0/nexus-terminal/backend/internal/system/auth/login"
	"github.com/0honus0/nexus-terminal/backend/internal/system/module"
)

const (
	repositoryBase = "/marketplace"
	base           = repositoryBase + "/manager"
)

type publishFunc func(string, string, any)

func (p publishFunc) Publish(topic string, value any) { p(PluginID, topic, value) }

func (a *testAuth) Authenticated(r *http.Request) bool        { return r.Header.Get("X-Session") == "yes" }
func (a *testAuth) SessionID(*http.Request) string            { return a.session }
func (a *testAuth) SessionDone(*http.Request) <-chan struct{} { return make(chan struct{}) }
func (a *testAuth) Username(context.Context) (string, error)  { a.reads++; return "owner", nil }
func (h *testHost) Revoke(string, string)                     {}

type testAuth struct {
	session string
	reads   int
	auth.Service
	logins func() []login.Method
	probe  func(context.Context, login.Provider) bool
}

func (a *testAuth) ProviderReady(ctx context.Context, p login.Provider) bool {
	return a.probe != nil && a.probe(ctx, p)
}

type idlePlugin struct{}

func (idlePlugin) Init(context.Context) error { return nil }
func (idlePlugin) Close()                     {}

type testHost struct {
	auth              testAuth
	plugins           *registry.Service
	path              string
	public            *http.ServeMux
	entries           map[string]string
	runtimes          []registryapi.RuntimeInfo
	builtins          []string
	inventoryRevision string
	db                *sql.DB
	assets            assets.Store
	backends          runtime.Service
	market            *Service
	mux               http.Handler
	events            chan []operation
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (a *testAuth) RegisterLogins(source func() []login.Method) (func(), error) {
	release, err := a.Service.RegisterLogins(source)
	if err != nil {
		return nil, err
	}
	a.logins = source
	return func() { a.logins = nil; release() }, nil
}

func (h *testHost) loginMethods() []login.Method {
	if h.auth.logins == nil {
		return nil
	}
	return h.auth.logins()
}

func (h *testHost) start(t *testing.T) {
	t.Helper()
	h.path = filepath.Join(t.TempDir(), "host.sqlite")
	h.assets.Directory = t.TempDir()
	check(t, h.assets.Init(t.Context()))
	t.Cleanup(h.assets.Close)
	h.restart(t)
}

func (h *testHost) restart(t *testing.T) {
	t.Helper()
	if h.plugins != nil {
		h.plugins.Close()
		h.backends.Close()
		check(t, h.db.Close())
	}
	db, err := sqlite.Open(t.Context(), h.path)
	check(t, err)
	h.db = db.SQL()
	t.Cleanup(func() { db.Close() })
	h.events = make(chan []operation, 128)
	h.entries = nil
	if h.builtins == nil {
		h.builtins = []string{PluginID}
	}
	h.public = http.NewServeMux()
	routes := new(httpserver.Router)
	storage := new(store.Service)
	check(t, storage.Register(&module.Context{DB: db.Scope("store")}))
	h.backends = runtime.Service{Storage: storage}
	check(t, h.backends.Register(&module.Context{HTTP: routes.Group("/api"), Directory: t.TempDir(), Auth: &h.auth, State: h}))
	h.plugins = &registry.Service{Storage: storage, Assets: &h.assets, Backends: &h.backends}
	h.market = new(Service)
	for _, id := range h.builtins {
		if id == PluginID {
			check(t, h.plugins.Link(id, h.market))
			continue
		}
		check(t, h.plugins.Link(id, idlePlugin{}))
	}
	check(t, h.plugins.Register(&module.Context{
		Auth: &h.auth, DB: db.Scope("registry"), State: h,
	}))
	check(t, (&entries.Routes{Entries: h.plugins, Files: &h.assets}).Register(&module.Context{Public: h.public, Auth: &h.auth}))
	routes.HandleFunc(assets.FrontendBase, h.public.ServeHTTP)
	check(t, h.market.Register(&hostapi.AppContext{
		ID: PluginID, HTTP: httpserver.Routes(routes.Group(repositoryBase)), Log: slog.Default(), State: publishFunc(h.Publish),
		Host: hostapi.Extensions{DB: db.Scope(PluginID), Client: http.DefaultClient, Plugins: h.plugins, Runtime: &h.backends},
	}))
	h.mux, err = routes.Build(func(next http.Handler) http.Handler { return next }, http.NotFoundHandler())
	check(t, err)
	check(t, db.Initialize(t.Context()))
	check(t, h.backends.Init(t.Context()))
	t.Cleanup(h.backends.Close)
	check(t, h.plugins.Init(t.Context()))
	t.Cleanup(h.plugins.Close)
}

// Observe the published entry URLs and public status API. The package key
// comes from persisted data for tests that deliberately damage files on disk.
type observedPlugin struct {
	registryapi.View
	entryURL, key, issue string
	pkg                  catalog.Manifest
	authReady            bool
}

type observed map[string]observedPlugin

func (h *testHost) snapshot() observed {
	result := observed{}
	for id, item := range h.plugins.Baseline() {
		view, _ := h.plugins.Lookup(id)
		p := observedPlugin{View: view, pkg: item.Package, entryURL: h.entries[id]}
		if view.Issue != nil {
			p.issue = issueCode(*view.Issue)
		}
		p.authReady = view.Runtime != nil && view.Runtime.Readiness.State == "ready"
		if err := h.db.QueryRow("SELECT asset_key FROM plugin_installations WHERE plugin_id=?", id).Scan(&p.key); err != nil {
			panic(err)
		}
		result[id] = p
	}
	return result
}

func (h *testHost) impact(id string) registryapi.Impact {
	impact, _ := h.plugins.Impact(id)
	return impact
}

const frontendBase = assets.FrontendBase

type preloginEntry struct {
	ID      string `json:"pluginId"`
	Backend *registryapi.RuntimeInfo
}

func (h *testHost) Publish(pluginID, name string, value any) {
	if pluginID == PluginID && name == "marketplace.inventory" {
		h.inventoryRevision = value.(string)
	}
	if name == "plugin.frontends" {
		raw, _ := json.Marshal(value)
		var entries []struct{ PluginID, EntryURL string }
		if err := json.Unmarshal(raw, &entries); err != nil {
			panic(err)
		}
		h.entries = map[string]string{}
		for _, e := range entries {
			h.entries[e.PluginID] = e.EntryURL
		}
	}
	if name == "plugin.runtime" {
		h.runtimes = value.([]registryapi.RuntimeInfo)
	}
	if pluginID == PluginID && name == "marketplace.operations" {
		h.events <- value.([]operation)
	}
}

func (h *testHost) request(t *testing.T, method, path string, body any, status int, dst any) {
	t.Helper()
	var data []byte
	if body != nil {
		var err error
		data, err = json.Marshal(body)
		check(t, err)
	}
	req := httptest.NewRequestWithContext(t.Context(), method, path, bytes.NewReader(data))
	if h.plugins != nil {
		req.Header.Set("X-Session", "yes")
	}
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.mux.ServeHTTP(w, req)
	if w.Code != status {
		t.Fatalf("%s %s: wanted %v, got %d: %s", method, path, status, w.Code, w.Body)
	}
	if dst != nil {
		check(t, json.Unmarshal(w.Body.Bytes(), dst))
	}
}

func (h *testHost) wait(t *testing.T, id, wantError string) operation {
	t.Helper()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		select {
		case ops := <-h.events:
			for _, op := range ops {
				if op.ID == id && op.FinishedAt != nil {
					if op.Error != wantError || op.Committed != (wantError == "") {
						t.Fatalf("unexpected terminal state %+v", op)
					}
					return op
				}
			}
		case <-deadline.C:
			t.Fatalf("operation %s did not finish", id)
		}
	}
}

func (h *testHost) command(t *testing.T, method, path string, body any, wantError string) operation {
	t.Helper()
	var op operation
	h.request(t, method, base+path, body, 202, &op)
	return h.wait(t, op.ID, wantError)
}

const appID = "@sample/app"
const themeID = "@sample/theme"
