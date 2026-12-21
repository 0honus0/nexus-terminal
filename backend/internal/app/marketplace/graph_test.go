//go:build linux && cgo && !android

package marketplace

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/0honus0/nexus-terminal/backend/internal/plugin/catalog"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/registry/api"
	"github.com/0honus0/nexus-terminal/backend/internal/system/auth/login"
)

func probeLogin(ctx context.Context, provider login.Provider) bool {
	return provider.ReadyAt(ctx, "")
}

const loginID = "@example/authenticator"

func (h *testHost) graphRepository(t *testing.T, dependencies map[string]map[string]string, upgradable ...string) string {
	t.Helper()
	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	var plugins []any
	for id, deps := range dependencies {
		versions := []string{"1.0.0"}
		if slices.Contains(upgradable, id) {
			versions = append(versions, "1.1.0")
		}
		var releases []any
		for _, version := range versions {
			pkg := catalog.Manifest{Name: id, Type: "module", Version: version, PeerDependencies: map[string]string{"nexus-terminal": ">=0.0.1"},
				Nexus: catalog.Nexus{Kind: "application", Entry: catalog.Entry{Frontend: "web/index.js", Backend: "native/backend.so"}, DependsOn: deps}}
			if id == loginID {
				pkg.Nexus.Login = &login.Spec{ID: "demo", Start: "begin", Finish: "complete"}
			}
			if id == "@sample/public" {
				pkg.Nexus.Prelogin = true
			}
			if !pkg.Supported() {
				t.Skip("native plugins require glibc")
			}
			data := bundle(t, pkg, nativeLibrary(t, id, pkg.Version))
			path := "/" + id + "-" + version + ".tgz"
			mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) { w.Write(data) })
			sum := sha256.Sum256(data)
			d := catalog.Distribution{Tarball: server.URL + path, Integrity: "sha256-" + base64.StdEncoding.EncodeToString(sum[:]), Platform: &catalog.Platform{OS: "linux", Arch: runtime.GOARCH, Libc: "glibc", ABI: "1"}}
			releases = append(releases, map[string]any{"package": pkg, "distributions": []catalog.Distribution{d}})
		}
		plugins = append(plugins, map[string]any{"id": id, "versions": releases})
	}
	mux.HandleFunc("/catalog", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(plugins)
	})
	var repo catalog.Repository
	h.request(t, "POST", repositoryBase+"/repositories", map[string]string{"url": server.URL + "/catalog"}, 201, &repo)
	return repo.ID
}

func (h *testHost) installGraph(t *testing.T, repo, id, version string) {
	t.Helper()
	var plan installPreview
	h.request(t, "POST", base+"/install-plan", catalog.Source{Kind: "repository", PluginID: id, Version: version, RepositoryID: repo}, 200, &plan)
	if len(plan.Blockers) != 0 {
		t.Fatal(plan)
	}
	h.command(t, "POST", "/install", plan.confirmation(), "")
}

func TestNativeDependencyLifecycle(t *testing.T) {
	var h testHost
	h.start(t)
	const provider = "@sample/z"
	const middle = "@sample/middle"
	repo := h.graphRepository(t, map[string]map[string]string{provider: nil, middle: {provider: "^1.0.0"}, appID: {middle: "^1.0.0"}}, provider, appID)
	h.installGraph(t, repo, provider, "1.0.0")
	h.installGraph(t, repo, appID, "1.0.0")
	before := h.snapshot()
	checkGraph := func(status int) {
		t.Helper()
		for _, id := range []string{provider, middle, appID} {
			h.request(t, "GET", "/api/plugins/"+url.QueryEscape(id)+"/test", nil, status, nil)
		}
	}
	checkGraph(200)
	h.checkBackendVersion(t, provider, "1.0.0")
	h.installGraph(t, repo, provider, "1.1.0")
	after := h.snapshot()
	h.checkBackendVersion(t, provider, "1.1.0")
	for id, p := range before {
		if after[id].entryURL == p.entryURL {
			t.Fatalf("provider upgrade did not refresh %s", id)
		}
		h.request(t, "GET", p.entryURL, nil, 404, nil)
		h.request(t, "GET", after[id].entryURL, nil, 200, nil)
		if id != provider {
			h.checkBackendVersion(t, id, "1.0.0")
		}
	}
	h.installGraph(t, repo, appID, "1.1.0")
	updated := h.snapshot()
	h.checkBackendVersion(t, appID, "1.1.0")
	h.request(t, "GET", after[appID].entryURL, nil, 404, nil)
	h.request(t, "GET", updated[appID].entryURL, nil, 200, nil)
	for _, id := range []string{provider, middle} {
		if updated[id].entryURL != after[id].entryURL {
			t.Fatalf("consumer upgrade changed %s", id)
		}
	}
	path := "/plugins/" + url.QueryEscape(provider)
	h.command(t, "PATCH", path, map[string]any{"enabled": false, "impactRevision": h.impact(provider).Revision}, "")
	checkGraph(404)
	h.restart(t)
	checkGraph(404)
	if p := h.snapshot()[appID]; !p.Enabled || p.Runtime.Issues[0].PluginID != middle {
		t.Fatal("blocked intent lost")
	}
	h.command(t, "PATCH", path, map[string]any{"enabled": true}, "")
	checkGraph(200)
	h.command(t, "POST", "/uninstall", map[string]any{"pluginId": provider, "revision": h.impact(provider).Revision, "data": "keep"}, "")
	checkGraph(404)
	h.installGraph(t, repo, provider, "1.1.0")
	checkGraph(200)
}

func TestPreloginAccessTracksActiveConfiguration(t *testing.T) {
	var h testHost
	h.start(t)
	repo := h.graphRepository(t, map[string]map[string]string{loginID: nil, appID: nil})
	h.installGraph(t, repo, loginID, "1.0.0")
	h.installGraph(t, repo, appID, "1.0.0")
	login := h.snapshot()[loginID]
	other := h.snapshot()[appID]
	if login.Runtime.Readiness.State != "pending" || len(h.loginMethods()) != 1 || h.loginMethods()[0].PluginID != loginID {
		t.Fatal("incorrect login provider registration")
	}
	public := testHost{mux: h.public}
	var list struct {
		Items []preloginEntry `json:"items"`
	}
	const path = "/api/registry/frontends/prelogin"
	public.request(t, "GET", path, nil, 200, &list)
	if len(list.Items) != 0 {
		t.Fatal("unconfigured plugin exposed")
	}
	public.request(t, "GET", login.entryURL, nil, 401, nil)
	h.auth.probe = probeLogin
	h.auth.session = "owner-session"
	h.request(t, "POST", "/api/plugins/"+url.QueryEscape(loginID)+"/configure", map[string]bool{"enabled": true}, 200, nil)
	if h.auth.reads != 1 {
		t.Fatalf("only the authenticated handler may read the account, got %d reads including probes", h.auth.reads)
	}
	public.request(t, "GET", path, nil, 200, &list)
	if len(list.Items) != 1 || list.Items[0].ID != loginID || list.Items[0].Backend.Readiness.State != "ready" {
		t.Fatal(list)
	}
	public.request(t, "GET", login.entryURL, nil, 200, nil)
	public.request(t, "GET", frontendBase+url.QueryEscape(loginID)+"/different/entry.js", nil, 401, nil)
	public.request(t, "GET", other.entryURL, nil, 401, nil)
	h.command(t, "PATCH", "/plugins/"+url.QueryEscape(loginID), map[string]any{"enabled": false, "impactRevision": h.impact(loginID).Revision}, "")
	public.request(t, "GET", login.entryURL, nil, 401, nil)
	if len(h.loginMethods()) != 0 {
		t.Fatal("disabled provider still active")
	}
}

func TestRestoreCommitOutlivesRequest(t *testing.T) {
	var h testHost
	h.start(t)
	repo := h.graphRepository(t, map[string]map[string]string{loginID: nil, appID: nil})
	h.auth.probe = probeLogin
	h.installGraph(t, repo, loginID, "1.0.0")
	h.installGraph(t, repo, appID, "1.0.0")
	before := h.snapshot()
	if !before[loginID].authReady {
		t.Fatal("login provider did not start")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	check(t, h.plugins.WithPluginData(ctx, h.plugins.Inventory().Revision, []string{appID}, func() error {
		cancel()
		return nil
	}))
	after := h.snapshot()
	if after[appID].entryURL == before[appID].entryURL || !after[loginID].authReady {
		t.Fatal("committed restore lost the new entry or unrelated login readiness")
	}
}

func TestRestoreRollbackResumesDependencyGraph(t *testing.T) {
	var h testHost
	h.start(t)
	const provider = "@sample/data"
	repo := h.graphRepository(t, map[string]map[string]string{provider: nil, appID: {provider: "^1.0.0"}})
	stale := h.plugins.Inventory().Revision
	h.installGraph(t, repo, appID, "1.0.0")
	roots := []string{provider}
	if err := h.plugins.WithPluginData(t.Context(), stale, roots, func() error { t.Fatal("stale plan committed"); return nil }); err != registryapi.ErrInventoryChanged {
		t.Fatal(err)
	}
	original := h.snapshot()
	revision := h.plugins.Inventory().Revision
	if err := h.plugins.WithPluginData(t.Context(), revision, roots, func() error { return context.Canceled }); err != context.Canceled {
		t.Fatal(err)
	}
	for id, p := range original {
		if h.snapshot()[id].entryURL != p.entryURL {
			t.Fatal("entry changed after rollback")
		}
		h.request(t, "GET", "/api/plugins/"+url.QueryEscape(id)+"/test", nil, 200, nil)
	}
	check(t, h.plugins.WithPluginData(t.Context(), revision, roots, func() error { return nil }))
	for id, p := range original {
		if h.snapshot()[id].entryURL == p.entryURL {
			t.Fatal("entry not refreshed after commit")
		}
		h.request(t, "GET", "/api/plugins/"+url.QueryEscape(id)+"/test", nil, 200, nil)
	}
}

func TestInstallPreviewIncludesRecoveredConsumers(t *testing.T) {
	var h testHost
	h.start(t)
	const provider = "@sample/shared"
	const other = "@sample/other"
	repo := h.graphRepository(t, map[string]map[string]string{provider: nil, appID: {provider: "*"}, other: {provider: "*"}})
	h.installGraph(t, repo, appID, "1.0.0")
	target := catalog.Source{Kind: "repository", PluginID: other, Version: "1.0.0", RepositoryID: repo}
	var healthy installPreview
	h.request(t, "POST", base+"/install-plan", target, 200, &healthy)
	if len(healthy.Steps) != 2 || len(healthy.Affected) != 0 {
		t.Fatal(healthy)
	}
	pkg := filepath.Join(h.assets.Directory, h.snapshot()[provider].key)
	// A provider unavailable on startup can be retried via a reuse step.
	h.plugins.Close()
	check(t, os.Rename(pkg, pkg+".offline"))
	h.restart(t)
	check(t, os.Rename(pkg+".offline", pkg))
	if h.snapshot()[appID].entryURL != "" {
		t.Fatal("expected blocked consumer")
	}
	// Identical packages now require restarting the other consumer as well.
	h.command(t, "POST", "/install", healthy.confirmation(), changed)
	if h.snapshot()[appID].entryURL != "" {
		t.Fatal("stale preview restarted a consumer")
	}
	var plan installPreview
	h.request(t, "POST", base+"/install-plan", target, 200, &plan)
	if len(plan.Steps) != 2 || plan.Steps[0].Action != "reuse" || !slices.Equal(plan.Affected, []string{appID}) {
		t.Fatalf("affected consumers %v, steps %v", plan.Affected, plan.Steps)
	}
	h.command(t, "POST", "/install", plan.confirmation(), "")
	if h.snapshot()[appID].entryURL == "" {
		t.Fatal("original consumer did not recover")
	}
}

func TestLateAuthReadinessCannotPublishDisabledPlugin(t *testing.T) {
	var h testHost
	h.start(t)
	repo := h.graphRepository(t, map[string]map[string]string{loginID: nil})
	h.installGraph(t, repo, loginID, "1.0.0")
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	h.auth.probe = func(context.Context, login.Provider) bool {
		close(entered)
		<-release
		return true
	}
	go func() { defer close(done); h.plugins.ReadinessChanged(t.Context()) }()
	<-entered
	h.command(t, "PATCH", "/plugins/"+url.QueryEscape(loginID), map[string]any{"enabled": false, "impactRevision": h.impact(loginID).Revision}, "")
	close(release)
	<-done
	if p := h.snapshot()[loginID]; p.Enabled || p.authReady || len(h.loginMethods()) != 0 {
		t.Fatal("earlier status revived a disabled provider")
	}
}

func TestCancelDuringStartupReadinessWithdrawsStagedEntries(t *testing.T) {
	var h testHost
	h.start(t)
	repo := h.graphRepository(t, map[string]map[string]string{loginID: nil})
	h.installGraph(t, repo, loginID, "1.0.0")
	h.plugins.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var entry string
	h.auth.probe = func(context.Context, login.Provider) bool {
		entry = h.loginMethods()[0].Revision
		cancel()
		return true
	}
	if err := h.plugins.Init(ctx); err != context.Canceled || entry == "" || len(h.loginMethods()) != 0 {
		t.Fatal("canceled activation left a registered login provider", err)
	}
	remove, err := h.auth.RegisterLogins(func() []login.Method { return nil })
	check(t, err)
	remove()
	h.request(t, "GET", frontendBase+url.QueryEscape(loginID)+"/"+entry+"/index.js", nil, 404, nil)
	h.request(t, "GET", "/api/plugins/"+url.QueryEscape(loginID)+"/test", nil, 404, nil)
}

func TestPublicLoginDependenciesFollowRegistration(t *testing.T) {
	for _, dep := range []string{"@sample/public", "@sample/private"} {
		t.Run(dep, func(t *testing.T) {
			var h testHost
			h.start(t)
			h.auth.probe = probeLogin
			repo := h.graphRepository(t, map[string]map[string]string{loginID: {dep: "*"}, dep: nil})
			h.installGraph(t, repo, loginID, "1.0.0")
			current := h.snapshot()
			public := testHost{mux: h.public}
			var list struct{ Items []preloginEntry }
			public.request(t, "GET", frontendBase+"prelogin", nil, 200, &list)
			if dep == "@sample/private" {
				if len(list.Items) != 0 || len(h.loginMethods()) != 0 || current[loginID].authReady {
					t.Fatal("private dependency exposed")
				}
				public.request(t, "GET", current[dep].entryURL, nil, 401, nil)
				return
			}
			if len(list.Items) != 2 || len(h.loginMethods()) != 1 {
				t.Fatal(list)
			}
			public.request(t, "GET", current[dep].entryURL, nil, 200, nil)
			h.command(t, "PATCH", "/plugins/"+url.QueryEscape(loginID), map[string]any{"enabled": false, "impactRevision": h.impact(loginID).Revision}, "")
			public.request(t, "GET", current[dep].entryURL, nil, 401, nil)
			if len(h.loginMethods()) != 0 {
				t.Fatal("stale login registration")
			}
		})
	}
}
