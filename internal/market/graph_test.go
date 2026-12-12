//go:build linux && cgo && !android

package market

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/0honus0/nexus-terminal/internal/catalog"
)

const loginID = "@nexus-terminal/passkey"

func (h *testHost) graphRepository(t *testing.T, dependencies map[string]map[string]string) string {
	t.Helper()
	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	var plugins []any
	for id, deps := range dependencies {
		pkg := catalog.Manifest{Name: id, Type: "module", Version: "1.0.0", PeerDependencies: map[string]string{"nexus-terminal": ">=0.0.1"},
			Nexus: catalog.Nexus{Kind: "application", Entry: catalog.Entry{Frontend: "web/index.js", Backend: "native/backend.so"}, DependsOn: deps, AuthMethods: id == loginID}}
		if !pkg.Supported() {
			t.Skip("native plugins require glibc")
		}
		data := bundle(t, pkg, nativeLibrary(t, id, pkg.Version))
		path := "/" + id + ".tgz"
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) { w.Write(data) })
		sum := sha256.Sum256(data)
		d := catalog.Distribution{Tarball: server.URL + path, Integrity: "sha256-" + base64.StdEncoding.EncodeToString(sum[:]), Platform: &catalog.Platform{OS: "linux", Arch: runtime.GOARCH, Libc: "glibc", ABI: "1"}}
		plugins = append(plugins, map[string]any{"id": id, "versions": []any{map[string]any{"package": pkg, "distributions": []catalog.Distribution{d}}}})
	}
	mux.HandleFunc("/catalog", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(plugins)
	})
	var repo catalog.Repository
	h.request(t, "POST", strings.TrimSuffix(base, "/manager")+"/repositories", map[string]string{"url": server.URL + "/catalog"}, 201, &repo)
	return repo.ID
}

func (h *testHost) installGraph(t *testing.T, repo, id string) {
	t.Helper()
	var plan catalog.Plan
	h.request(t, "POST", base+"/install-plan", catalog.Source{Kind: "repository", PluginID: id, Version: "1.0.0", RepositoryID: repo}, 200, &plan)
	if len(plan.Blockers) != 0 {
		t.Fatal(plan)
	}
	h.command(t, "POST", "/install", map[string]any{"plan": plan}, "")
}

func TestNativeDependencyLifecycle(t *testing.T) {
	var h testHost
	h.start(t)
	const provider = "@sample/z"
	const middle = "@sample/middle"
	repo := h.graphRepository(t, map[string]map[string]string{provider: nil, middle: {provider: "^1.0.0"}, appID: {middle: "^1.0.0"}})
	h.installGraph(t, repo, appID)
	before := h.market.snapshot()
	checkGraph := func(status int) {
		t.Helper()
		for _, id := range []string{provider, middle, appID} {
			h.request(t, "GET", "/api/plugins/"+url.QueryEscape(id)+"/test", nil, status, nil)
		}
	}
	checkGraph(200)
	h.command(t, "POST", "/reload", map[string]any{"pluginId": provider, "impactRevision": before.impact(provider).Revision}, "")
	after := h.market.snapshot()
	checkGraph(200)
	for id, p := range before {
		if after[id].entryURL == p.entryURL {
			t.Fatalf("did not reload %s", id)
		}
		h.request(t, "GET", p.entryURL, nil, 404, nil)
	}
	h.command(t, "POST", "/reload", map[string]any{"pluginId": appID, "impactRevision": after.impact(appID).Revision}, "")
	if h.market.snapshot()[provider].entryURL != after[provider].entryURL {
		t.Fatal("consumer reload changed provider")
	}
	path := "/plugins/" + url.QueryEscape(provider)
	h.command(t, "PATCH", path, map[string]any{"enabled": false, "impactRevision": after.impact(provider).Revision}, "")
	checkGraph(404)
	h.restart(t)
	checkGraph(404)
	if p := h.market.snapshot()[appID]; !p.enabled || p.runtime().Issues[0].PluginID != middle {
		t.Fatal("blocked intent lost")
	}
	h.command(t, "PATCH", path, map[string]any{"enabled": true}, "")
	checkGraph(200)
	h.command(t, "POST", "/uninstall", map[string]any{"pluginId": provider, "revision": h.market.snapshot().impact(provider).Revision, "data": "keep"}, "")
	checkGraph(404)
	h.installGraph(t, repo, provider)
	checkGraph(200)
}

func TestPreloginAccessTracksActiveConfiguration(t *testing.T) {
	var h testHost
	h.start(t)
	repo := h.graphRepository(t, map[string]map[string]string{loginID: nil, appID: nil})
	h.installGraph(t, repo, loginID)
	h.installGraph(t, repo, appID)
	login := h.market.snapshot()[loginID]
	other := h.market.snapshot()[appID]
	if login.runtime().Readiness.State != "pending" || !slices.Equal(h.market.AuthPlugins(), []string{loginID}) || h.market.AuthActive(appID) {
		t.Fatal("incorrect login provider registration")
	}
	public := testHost{mux: http.NewServeMux()}
	h.market.RegisterPublic(public.mux, func(r *http.Request) bool { return false })
	var list struct {
		Items []preloginEntry `json:"items"`
	}
	const path = "/api/marketplace/frontends/prelogin"
	public.request(t, "GET", path, nil, 200, &list)
	if len(list.Items) != 0 {
		t.Fatal("unconfigured plugin exposed")
	}
	public.request(t, "GET", login.entryURL, nil, 401, nil)
	h.market.AuthReady = h.backends.AuthReady
	h.market.RefreshAuth(t.Context())
	public.request(t, "GET", path, nil, 200, &list)
	if len(list.Items) != 1 || list.Items[0].ID != loginID || list.Items[0].Backend.Readiness.State != "ready" {
		t.Fatal(list)
	}
	public.request(t, "GET", login.entryURL, nil, 200, nil)
	public.request(t, "GET", other.entryURL, nil, 401, nil)
	h.command(t, "PATCH", "/plugins/"+url.QueryEscape(loginID), map[string]any{"enabled": false, "impactRevision": h.market.snapshot().impact(loginID).Revision}, "")
	public.request(t, "GET", login.entryURL, nil, 401, nil)
	if h.market.AuthActive(loginID) {
		t.Fatal("disabled provider still active")
	}
}

func TestRestoreRollbackResumesDependencyGraph(t *testing.T) {
	var h testHost
	h.start(t)
	const provider = "@sample/data"
	repo := h.graphRepository(t, map[string]map[string]string{provider: nil, appID: {provider: "^1.0.0"}})
	stale := h.market.Inventory().Revision
	h.installGraph(t, repo, appID)
	roots := []string{provider}
	if err := h.market.WithPluginData(t.Context(), stale, roots, func() error { t.Fatal("stale plan committed"); return nil }); err != ErrInventoryChanged {
		t.Fatal(err)
	}
	original := h.market.snapshot()
	revision := h.market.Inventory().Revision
	if err := h.market.WithPluginData(t.Context(), revision, roots, func() error { return context.Canceled }); err != context.Canceled {
		t.Fatal(err)
	}
	for id, p := range original {
		if h.market.snapshot()[id].entryURL != p.entryURL {
			t.Fatal("entry changed after rollback")
		}
		h.request(t, "GET", "/api/plugins/"+url.QueryEscape(id)+"/test", nil, 200, nil)
	}
	check(t, h.market.WithPluginData(t.Context(), revision, roots, func() error { return nil }))
	for id, p := range original {
		if h.market.snapshot()[id].entryURL == p.entryURL {
			t.Fatal("entry not refreshed after commit")
		}
		h.request(t, "GET", "/api/plugins/"+url.QueryEscape(id)+"/test", nil, 200, nil)
	}
}
