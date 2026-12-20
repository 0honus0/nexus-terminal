package marketplace

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/0honus0/nexus-terminal/backend/internal/platform/auth"
	"github.com/0honus0/nexus-terminal/backend/internal/platform/storage"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/assets"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/catalog"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/runtime"
	"github.com/google/uuid"
	_ "modernc.org/sqlite"
)

type testHost struct {
	db       *sql.DB
	assets   assets.Store
	backends runtime.Service
	market   *Service
	mux      *http.ServeMux
	events   chan []operation
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (h *testHost) start(t *testing.T) {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	check(t, err)
	db.SetMaxOpenConns(1)
	h.db = db
	t.Cleanup(func() { db.Close() })
	h.assets.Directory = t.TempDir()
	check(t, h.assets.Init(t.Context()))
	t.Cleanup(h.assets.Close)
	h.backends.Storage = &storage.Service{DB: db}
	h.backends.Directory = t.TempDir()
	h.backends.Publish = h.publish
	check(t, h.backends.Init(t.Context()))
	t.Cleanup(h.backends.Close)
	h.restart(t)
}

func (h *testHost) restart(t *testing.T) {
	t.Helper()
	if h.market != nil {
		h.market.Close()
	}
	h.events = make(chan []operation, 128)
	h.market = &Service{DB: h.db, Builtins: []string{PluginID}, Assets: &h.assets, Backends: &h.backends, Publish: h.publish}
	check(t, h.market.Init(t.Context()))
	t.Cleanup(h.market.Close)
	h.mux = http.NewServeMux()
	h.market.Register(h.mux)
	h.market.RegisterPublic(h.mux, func(*http.Request) bool { return true })
	h.backends.Register(h.mux)
}

func (h *testHost) publish(pluginID, name string, value any) {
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

func bundle(t *testing.T, pkg catalog.Manifest, library []byte) []byte {
	t.Helper()
	manifest, err := json.Marshal(pkg)
	check(t, err)
	var b bytes.Buffer
	compressed := gzip.NewWriter(&b)
	tw := tar.NewWriter(compressed)
	files := map[string][]byte{"package.json": manifest}
	if pkg.Nexus.Entry.Frontend != "" {
		files[pkg.Nexus.Entry.Frontend] = []byte("export default {}")
	}
	if pkg.Nexus.Entry.Backend != "" {
		files[pkg.Nexus.Entry.Backend] = library
	}
	for path, raw := range files {
		check(t, tw.WriteHeader(&tar.Header{Name: "package/" + path, Mode: 0600, Size: int64(len(raw))}))
		_, err = tw.Write(raw)
		check(t, err)
	}
	check(t, tw.Close())
	check(t, compressed.Close())
	return b.Bytes()
}

func (p installPreview) confirmation() map[string]any {
	return map[string]any{"target": p.Target, "revision": p.Revision}
}

func (h *testHost) preview(t *testing.T, intercept func(http.ResponseWriter, *http.Request) bool) installPreview {
	t.Helper()
	return h.previewWithDescription(t, intercept, "")
}

func (h *testHost) previewWithDescription(t *testing.T, intercept func(http.ResponseWriter, *http.Request) bool, description string) installPreview {
	t.Helper()
	router := http.NewServeMux()
	server := httptest.NewServer(router)
	t.Cleanup(server.Close)
	var plugins []any
	for _, id := range []string{themeID, appID} {
		pkg := catalog.Manifest{Name: id, Description: description, Version: "1.0.0", Type: "module", PeerDependencies: map[string]string{"nexus-terminal": ">=0.0.1"},
			Nexus: catalog.Nexus{Kind: "extension", Entry: catalog.Entry{Frontend: "web/index.js"}}}
		if id == appID {
			pkg.Nexus.DependsOn = map[string]string{themeID: "^1.0.0"}
		}
		data := bundle(t, pkg, nil)
		path := "/" + id + ".tgz"
		router.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			if id == appID && intercept != nil && intercept(w, r) {
				return
			}
			w.Write(data)
		})
		hash := sha256.Sum256(data)
		dist := catalog.Distribution{Tarball: server.URL + path, Integrity: "sha256-" + base64.StdEncoding.EncodeToString(hash[:])}
		plugins = append(plugins, map[string]any{"id": id, "versions": []any{map[string]any{"package": pkg, "distributions": []catalog.Distribution{dist}}}})
	}
	router.HandleFunc("/catalog.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(plugins)
	})
	var repo catalog.Repository
	h.request(t, "POST", repositoryBase+"/repositories", map[string]string{"url": server.URL + "/catalog.json"}, 201, &repo)
	var plan installPreview
	h.request(t, "POST", base+"/install-plan", catalog.Source{Kind: "repository", PluginID: appID, RepositoryID: repo.ID, Version: "1.0.0"}, 200, &plan)
	if len(plan.Blockers) != 0 || len(plan.Steps) != 2 || plan.Steps[0].Package.Name != themeID {
		t.Fatalf("unexpected plan %+v", plan)
	}
	return plan
}

func TestMissingLoginPackageDoesNotBlockStartup(t *testing.T) {
	var h testHost
	h.start(t)
	plan := h.preview(t, nil)
	h.command(t, "POST", "/install", plan.confirmation(), "")
	h.market.Close()
	for id, enabled := range map[string]bool{"previous-login": true, "disabled-login": false} {
		pkg := plan.Steps[0].Package
		pkg.Name = id
		pkg.Nexus.Entry.Backend = "native/backend.so"
		pkg.Nexus.Login = &auth.LoginSpec{ID: "temp", Start: "begin", Finish: "complete"}
		raw, err := json.Marshal(pkg)
		check(t, err)
		_, err = h.db.Exec("INSERT INTO market_installed VALUES (?,?,?,?,?)", id, string(raw), plan.Target.RepositoryID, uuid.NewString(), enabled)
		check(t, err)
	}
	h.restart(t)
	current := h.market.snapshot()
	if !current[appID].running() || current["previous-login"].issue == "" {
		t.Fatal("startup did not isolate the unavailable login provider")
	}
	for _, id := range []string{"previous-login", "disabled-login"} {
		p, ok := current[id]
		if !ok || p.running() || p.entryURL != "" || len(h.market.LoginMethods()) != 0 {
			t.Fatal("missing provider lost or active", id)
		}
		h.command(t, "PATCH", "/plugins/"+id, map[string]any{"enabled": true}, current["previous-login"].issue)
		h.command(t, "POST", "/uninstall", map[string]any{"pluginId": id, "revision": current.impact(id).Revision, "data": "keep"}, "")
	}
}

func TestCloseDrainsPluginData(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var h testHost
		h.start(t)
		closed := make(chan struct{})
		check(t, h.market.WithPluginData(t.Context(), h.market.Inventory().Revision, nil, func() error {
			go func() {
				h.market.Close()
				close(closed)
			}()
			synctest.Wait()
			select {
			case <-closed:
				t.Error("closed market during a plugin data operation")
			default:
			}
			return nil
		}))
		<-closed
		err := h.market.WithPluginData(t.Context(), h.market.Inventory().Revision, nil, func() error {
			t.Error("admitted plugin data operation after shutdown")
			return nil
		})
		if err != context.Canceled {
			t.Fatalf("unexpected shutdown error %v", err)
		}
	})
}

func TestBrowserPluginLifecycle(t *testing.T) {
	var h testHost
	h.start(t)
	began := make(chan struct{})
	release := make(chan struct{})
	plan := h.preview(t, func(w http.ResponseWriter, r *http.Request) bool {
		close(began)
		select {
		case <-release:
			return false
		case <-r.Context().Done():
			return true
		}
	})
	t.Cleanup(h.market.Close)
	observation := uuid.NewString()
	body := plan.confirmation()
	body["observationId"] = observation
	var first, duplicate, other operation
	h.request(t, "POST", base+"/install", body, 202, &first)
	select {
	case <-began:
	case <-time.After(5 * time.Second):
		t.Fatal("download was not started")
	}
	h.request(t, "POST", base+"/install", body, 202, &duplicate)
	if duplicate.ID != first.ID || duplicate.State != "running" {
		t.Fatalf("not deduplicated %+v", duplicate)
	}
	h.request(t, "POST", base+"/clear-data", map[string]any{"observationId": observation, "pluginId": appID}, 409, nil)
	h.request(t, "POST", base+"/install", plan.confirmation(), 202, &other)
	if len(h.market.snapshot()) != 0 {
		t.Fatal("published partial installation")
	}
	close(release)
	installed := h.wait(t, first.ID, "")
	if !slices.Equal(installed.Completed, []string{themeID, appID}) {
		t.Fatalf("unexpected packages %q", installed.Completed)
	}
	h.wait(t, other.ID, changed)
	old := h.market.snapshot()[appID].entryURL
	h.request(t, "GET", old, nil, 200, nil)
	path := "/plugins/" + url.QueryEscape(appID)
	var view pluginView
	h.request(t, "GET", base+path, nil, 200, &view)
	if !view.Enabled || view.HasBackend || view.ID != appID || view.Issue != nil {
		t.Fatalf("unexpected plugin %+v", view)
	}
	var deps, app impact
	h.request(t, "GET", base+"/plugins/"+url.QueryEscape(themeID)+"/uninstall-plan", nil, 200, &deps)
	if !slices.Equal(deps.Dependents, []string{appID}) || deps.Required == nil {
		t.Fatalf("missing impact %+v", deps)
	}
	h.request(t, "GET", base+path+"/runtime-impact", nil, 200, &app)
	if app.Required != nil || app.Dependents == nil {
		t.Fatal("invalid runtime impact")
	}
	h.command(t, "PATCH", path, map[string]any{"enabled": true}, "")
	h.request(t, "GET", old, nil, 200, nil)
	h.command(t, "PATCH", path, map[string]any{"enabled": false, "impactRevision": app.Revision}, "")
	h.request(t, "GET", old, nil, 404, nil)
	h.restart(t)
	if h.market.snapshot()[appID].enabled || h.market.snapshot()[themeID].entryURL == "" {
		t.Fatal("activation intent was not persisted")
	}
	h.command(t, "POST", "/uninstall", map[string]any{"pluginId": appID, "revision": app.Revision, "data": "clear"}, changed)
	h.command(t, "PATCH", path, map[string]any{"enabled": true}, "")
	h.request(t, "GET", base+path+"/uninstall-plan", nil, 200, &app)
	h.command(t, "POST", "/uninstall", map[string]any{"pluginId": appID, "revision": app.Revision, "data": "keep"}, "")
	h.request(t, "GET", base+path, nil, 404, nil)
	var retainedData struct {
		Items []retained `json:"items"`
	}
	h.request(t, "GET", base+"/retained-data", nil, 200, &retainedData)
	if len(retainedData.Items) != 1 || retainedData.Items[0].ID != appID {
		t.Fatalf("retained %+v", retainedData)
	}
	// 卸载后只删除该包保留的数据，并让另一包的数据保持可用。
	check(t, h.backends.Storage.Set(t.Context(), appID, "settings", []byte("true")))
	check(t, h.backends.Storage.Set(t.Context(), themeID, "settings", []byte("false")))
	h.command(t, "POST", "/clear-data", map[string]any{"pluginId": appID}, "")
	h.assertStored(t, appID, "settings", "")
	h.assertStored(t, themeID, "settings", "false")
	h.request(t, "GET", base+"/retained-data", nil, 200, &retainedData)
	if len(retainedData.Items) != 0 {
		t.Fatal("retained data was not cleared")
	}
}

func TestInstallRollback(t *testing.T) {
	var h testHost
	h.start(t)
	plan := h.preview(t, nil)
	original := plan.Steps[1].Distribution.Tarball
	plan.Steps[1].Distribution.Tarball = "https://invalid.invalid/"
	h.command(t, "POST", "/install", map[string]any{"target": plan.Target, "revision": revision(plan.Plan)}, changed)
	plan.Steps[1].Distribution.Tarball = original
	_, err := h.db.Exec("CREATE TRIGGER fail_insert BEFORE INSERT ON market_installed WHEN NEW.plugin_id='@sample/app' BEGIN SELECT RAISE(ABORT,'failure'); END")
	check(t, err)
	h.command(t, "POST", "/install", plan.confirmation(), failed)
	files, err := os.ReadDir(h.assets.Directory)
	check(t, err)
	if len(files) != 0 {
		t.Fatalf("uncommitted assets left behind: %v", files)
	}
	h.restart(t)
	if len(h.market.snapshot()) != 0 {
		t.Fatal("partial installation survived restart")
	}
	var attempts struct {
		Items []attempt `json:"items"`
	}
	h.request(t, "GET", base+"/install-attempts", nil, 200, &attempts)
	if len(attempts.Items) != 1 || attempts.Items[0].State != "failed" {
		t.Fatalf("attempts %+v", attempts)
	}
	h.request(t, "DELETE", base+"/install-attempts/"+url.QueryEscape(appID), nil, 204, nil)
	h.request(t, "GET", base+"/install-attempts", nil, 200, &attempts)
	if len(attempts.Items) != 0 {
		t.Fatal("failed attempt not dismissed")
	}
}

func TestShutdownInterruptsDownload(t *testing.T) {
	var h testHost
	h.start(t)
	started := make(chan struct{})
	plan := h.preview(t, func(w http.ResponseWriter, r *http.Request) bool {
		close(started)
		<-r.Context().Done()
		return true
	})
	t.Cleanup(h.market.Close)
	h.request(t, "POST", base+"/install", plan.confirmation(), 202, nil)
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("download did not start")
	}
	h.restart(t)
	attempts, err := h.market.attempts(t.Context())
	check(t, err)
	if len(attempts) != 1 || attempts[0].State != "interrupted" || len(h.market.snapshot()) != 0 {
		t.Fatalf("attempts %+v", attempts)
	}
}

func TestRepositoryRemovedDuringDownload(t *testing.T) {
	var h testHost
	h.start(t)
	began, release := make(chan struct{}), make(chan struct{})
	plan := h.preview(t, func(w http.ResponseWriter, r *http.Request) bool {
		close(began)
		select {
		case <-release:
			return false
		case <-r.Context().Done():
			return true
		}
	})
	t.Cleanup(h.market.Close)
	var op operation
	h.request(t, "POST", base+"/install", plan.confirmation(), 202, &op)
	select {
	case <-began:
	case <-time.After(5 * time.Second):
		t.Fatal("download did not start")
	}
	h.request(t, "DELETE", repositoryBase+"/repositories/"+plan.Target.RepositoryID, nil, 204, nil)
	close(release)
	h.wait(t, op.ID, changed)
	if len(h.market.snapshot()) != 0 {
		t.Fatal("stale catalog plan committed")
	}
}

func TestUpdateReusesDependencyAndCollectsReplacedBundle(t *testing.T) {
	var h testHost
	h.start(t)
	plan := h.preview(t, nil)
	h.command(t, "POST", "/install", plan.confirmation(), "")
	old := h.market.snapshot()
	var update installPreview
	h.request(t, "POST", base+"/install-plan", plan.Target, 200, &update)
	if len(update.Steps) != 2 || update.Steps[0].Action != "reuse" || update.Steps[1].Action != "update" {
		t.Fatalf("unexpected update %+v", update)
	}
	h.command(t, "POST", "/install", update.confirmation(), "")
	next := h.market.snapshot()
	if next[themeID].entryURL != old[themeID].entryURL || next[appID].entryURL == old[appID].entryURL {
		t.Fatal("incorrect activation set")
	}
	files, err := os.ReadDir(h.assets.Directory)
	check(t, err)
	if len(files) != 2 {
		t.Fatalf("stale bundles after update %v", files)
	}
	h.request(t, "GET", old[appID].entryURL, nil, 404, nil)
	h.request(t, "GET", next[appID].entryURL, nil, 200, nil)
}

func TestDependencySatisfiesFailedAttemptWithoutDowngrade(t *testing.T) {
	var h testHost
	h.start(t)
	initial := h.preview(t, nil)
	dependency := initial.Steps[0]
	var first installPreview
	h.request(t, "POST", base+"/install-plan", dependency.Source, 200, &first)
	_, err := h.db.Exec("CREATE TRIGGER fail_install BEFORE INSERT ON market_installed BEGIN SELECT RAISE(ABORT,'failure'); END")
	check(t, err)
	h.command(t, "POST", "/install", first.confirmation(), failed)
	_, err = h.db.Exec("DROP TRIGGER fail_install")
	check(t, err)
	retry := struct {
		catalog.Source
		Retry bool `json:"retry"`
	}{dependency.Source, true}
	var stale installPreview
	h.request(t, "POST", base+"/install-plan", retry, 200, &stale)

	// The next catalog keeps 1.0 available. Installing its consumer will
	// choose 1.1 as a dependency, superseding the earlier standalone attempt.
	pkg := dependency.Package
	pkg.Version = "1.1.0"
	data := bundle(t, pkg, nil)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write(data) }))
	t.Cleanup(server.Close)
	hash := sha256.Sum256(data)
	dist := catalog.Distribution{Tarball: server.URL + "/theme.tgz", Integrity: "sha256-" + base64.StdEncoding.EncodeToString(hash[:])}
	raw, err := json.Marshal(map[string]any{"package": pkg, "distributions": []catalog.Distribution{dist}})
	check(t, err)
	_, err = h.db.Exec("UPDATE repositories SET catalog=json_insert(catalog,'$[0].versions[#]',json(?)) WHERE id=?", string(raw), dependency.Source.RepositoryID)
	check(t, err)
	var plan installPreview
	h.request(t, "POST", base+"/install-plan", initial.Target, 200, &plan)
	if len(plan.Steps) != 2 || plan.Steps[0].Package.Version != "1.1.0" {
		t.Fatal(plan)
	}
	h.command(t, "POST", "/install", plan.confirmation(), "")
	attempts, err := h.market.attempts(t.Context())
	check(t, err)
	if len(attempts) != 0 {
		t.Fatalf("unexpected attempts %+v", attempts)
	}
	h.request(t, "POST", base+"/install-plan", retry, 409, nil)
	h.command(t, "POST", "/install", stale.confirmation(), changed)
	// A stale marker left by an older host cannot be used to downgrade either.
	_, err = h.db.Exec("INSERT INTO market_attempts VALUES (?,?,?,'interrupted')", themeID, dependency.Source.Version, dependency.Source.RepositoryID)
	check(t, err)
	h.request(t, "POST", base+"/install-plan", retry, 409, nil)

	// An explicitly selected older version is still allowed.
	var downgrade installPreview
	h.request(t, "POST", base+"/install-plan", dependency.Source, 200, &downgrade)
	h.command(t, "POST", "/install", downgrade.confirmation(), "")
	if p := h.market.snapshot()[themeID]; p.pkg.Version != "1.0.0" || !p.running() {
		t.Fatal("explicit downgrade failed")
	}
}

func TestInstallHonorsConfirmedEnabledIntent(t *testing.T) {
	var h testHost
	h.start(t)
	plan := h.preview(t, nil)
	h.command(t, "POST", "/install", plan.confirmation(), "")
	for _, id := range []string{appID, themeID} {
		h.command(t, "PATCH", "/plugins/"+url.QueryEscape(id), map[string]any{"enabled": false, "impactRevision": h.market.snapshot().impact(id).Revision}, "")
	}
	var update installPreview
	h.request(t, "POST", base+"/install-plan", plan.Target, 200, &update)
	if len(update.Steps) != 2 || update.Steps[0].Enabled || update.Steps[1].Enabled {
		t.Fatal(update)
	}
	update.Steps[0].Enabled = true
	h.command(t, "POST", "/install", map[string]any{"target": update.Target, "revision": revision(update.Plan)}, changed)
	update.Steps[0].Enabled = false
	h.command(t, "POST", "/install", update.confirmation(), "")
	h.restart(t)
	current := h.market.snapshot()
	if current[appID].enabled || current[themeID].enabled {
		t.Fatal("unexpected activation after restart")
	}
}

func TestDependencyClearsSatisfiedAttemptsFromOtherRepositories(t *testing.T) {
	var h testHost
	h.start(t)
	first := h.preview(t, nil)
	second := h.preview(t, nil)
	if second.Steps[0].Source.RepositoryID == first.Steps[0].Source.RepositoryID {
		t.Fatal("expected a different dependency source")
	}
	for _, version := range []string{"0.9.0", "1.0.0", "1.1.0"} {
		_, err := h.db.Exec("INSERT INTO market_attempts VALUES (?,?,?,'failed')", themeID, version, first.Target.RepositoryID)
		check(t, err)
		var plan installPreview
		h.request(t, "POST", base+"/install-plan", second.Target, 200, &plan)
		h.command(t, "POST", "/install", plan.confirmation(), "")
		attempts, err := h.market.attempts(t.Context())
		check(t, err)
		if version == "1.1.0" {
			if len(attempts) != 1 || attempts[0].Target.Version != version {
				t.Fatal("pending upgrade lost", attempts)
			}
		} else if len(attempts) != 0 {
			t.Fatal("superseded attempt retained", attempts)
		}
	}
}

func TestCleanupStatus(t *testing.T) {
	var updates int
	b := &runtime.Service{Directory: t.TempDir()}
	s := &Service{Backends: b, Publish: func(id, topic string, data any) {
		status, ok := data.(map[string]bool)
		if id != PluginID || topic != "marketplace.cleanup" || !ok || len(status) != 1 || status["restartRequired"] {
			t.Fatalf("unexpected cleanup event %s %s %v", id, topic, data)
		}
		updates++
	}}
	b.CleanupChanged = s.PublishCleanup
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	b.Storage = &storage.Service{DB: db}
	if err := b.Init(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	mux := http.NewServeMux()
	s.Register(mux)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", base+"/cleanup", nil))
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"restartRequired":false}` || updates != 1 {
		t.Fatal(w.Code, w.Body.String(), updates)
	}
}

func TestBlockedBrowserPluginHasManagementDiagnostic(t *testing.T) {
	var h testHost
	h.start(t)
	plan := h.preview(t, nil)
	h.command(t, "POST", "/install", plan.confirmation(), "")
	key := h.market.snapshot()[themeID].key
	h.market.Close()
	check(t, h.assets.Remove(key))
	h.restart(t)
	if p := h.market.snapshot()[themeID]; !p.enabled || p.issue != "MARKETPLACE_PACKAGE_MISSING" {
		t.Fatal("expected missing package for enabled provider")
	}
	var view pluginView
	h.request(t, "GET", base+"/plugins/"+url.QueryEscape(appID), nil, 200, &view)
	if !view.Enabled || view.HasBackend || view.Runtime != nil || view.Blocked == nil ||
		view.Blocked.Code != "PLUGIN_DEPENDENCY_NOT_RUNNING" || view.Blocked.PluginID != themeID ||
		h.market.snapshot()[appID].entryURL != "" {
		t.Fatalf("unexpected consumer view %+v", view)
	}
}

func TestLargeInstallPreviewUsesCompactConfirmation(t *testing.T) {
	var h testHost
	h.start(t)
	plan := h.previewWithDescription(t, nil, strings.Repeat("a", 600<<10))
	data, err := json.Marshal(plan)
	check(t, err)
	if len(data) <= 1<<20 || plan.Revision != revision(plan.Plan) {
		t.Fatal("expected a large preview bound to the complete plan")
	}
	h.request(t, "POST", base+"/install", map[string]any{"target": plan.Target, "revision": "invalid"}, 400, nil)
	h.request(t, "POST", base+"/install", map[string]any{"target": plan.Target, "revision": plan.Revision, "plan": nil}, 400, nil)
	op := h.command(t, "POST", "/install", plan.confirmation(), "")
	if op.Change.Revision != plan.Revision || !slices.Equal(op.Completed, []string{themeID, appID}) {
		t.Fatal("operation did not install the confirmed plan")
	}
}

func TestIssueClassifiesWrappedAssetErrors(t *testing.T) {
	for err, want := range map[error]string{
		assets.ErrMissing:  "MARKETPLACE_PACKAGE_MISSING",
		assets.ErrPackage:  "MARKETPLACE_PACKAGE_INVALID",
		assets.ErrIdentity: "MARKETPLACE_PACKAGE_IDENTITY_MISMATCH",
		assets.ErrFetch:    "MARKETPLACE_PLUGIN_FETCH_FAILED",
		assets.ErrFrontend: "MARKETPLACE_FRONTEND_INVALID",
	} {
		if got := assetIssue(fmt.Errorf("stage: %w", err), invalidBackend); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	if got := assetIssue(errors.New(assets.ErrMissing.Error()), invalidBackend); got != invalidBackend {
		t.Fatal("matched an error by text")
	}
}

func TestInventoryIsolatedFromRegistry(t *testing.T) {
	var h testHost
	h.start(t)
	plan := h.preview(t, nil)
	h.command(t, "POST", "/install", plan.confirmation(), "")
	inventory := h.market.Inventory()
	p := inventory.Installed[appID]
	if p.Version != "1.0.0" || p.Native || p.DependsOn[themeID] == "" {
		t.Fatal(p)
	}
	p.DependsOn[themeID] = "*changed*"
	delete(inventory.Installed, themeID)
	fresh := h.market.Inventory()
	if fresh.Revision != inventory.Revision || len(fresh.Installed) != 2 || fresh.Installed[appID].DependsOn[themeID] == "*changed*" {
		t.Fatal("caller mutated the published registry")
	}
	h.command(t, "PATCH", "/plugins/"+url.QueryEscape(appID), map[string]any{"enabled": false, "impactRevision": h.market.snapshot().impact(appID).Revision}, "")
	if h.market.Inventory().Revision == inventory.Revision {
		t.Fatal("enablement change did not invalidate the inventory")
	}
}

func (h *testHost) assertStored(t *testing.T, id, key, want string) {
	t.Helper()
	value, err := h.backends.Storage.Get(t.Context(), id, key)
	check(t, err)
	if string(value) != want {
		t.Fatalf("%s[%s] = %q, want %q", id, key, value, want)
	}
}
