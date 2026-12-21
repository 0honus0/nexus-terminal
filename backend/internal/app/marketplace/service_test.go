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
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/0honus0/nexus-terminal/backend/internal/hostapi"
	"github.com/0honus0/nexus-terminal/backend/internal/infra/httpserver"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/catalog"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/registry/api"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/runtime"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/runtime/api"
	"github.com/0honus0/nexus-terminal/backend/internal/system/auth/login"
	"github.com/google/uuid"
)

func TestMissingLoginPackageDoesNotBlockStartup(t *testing.T) {
	var h testHost
	h.start(t)
	plan := h.preview(t, nil)
	h.command(t, "POST", "/install", plan.confirmation(), "")
	h.plugins.Close()
	for id, enabled := range map[string]bool{"previous-login": true, "disabled-login": false} {
		pkg := plan.Steps[0].Package
		pkg.Name = id
		pkg.Nexus.Entry.Backend = "native/backend.so"
		pkg.Nexus.Login = &login.Spec{ID: "temp", Start: "begin", Finish: "complete"}
		raw, err := json.Marshal(pkg)
		check(t, err)
		_, err = h.db.Exec("INSERT INTO plugin_installations VALUES (?,?,?,?,?)", id, string(raw), plan.Target.RepositoryID, uuid.NewString(), enabled)
		check(t, err)
	}
	h.restart(t)
	current := h.snapshot()
	if current[appID].entryURL == "" || current["previous-login"].issue == "" {
		t.Fatal("startup did not isolate the unavailable login provider")
	}
	for _, id := range []string{"previous-login", "disabled-login"} {
		p, ok := current[id]
		if !ok || p.entryURL != "" || len(h.loginMethods()) != 0 {
			t.Fatal("missing provider lost or active", id)
		}
		h.command(t, "PATCH", "/plugins/"+id, map[string]any{"enabled": true}, current["previous-login"].issue)
		h.command(t, "POST", "/uninstall", map[string]any{"pluginId": id, "revision": h.impact(id).Revision, "data": "keep"}, "")
	}
}

func TestCloseDrainsPluginData(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var h testHost
		h.start(t)
		closed := make(chan struct{})
		check(t, h.plugins.WithPluginData(t.Context(), h.plugins.Inventory().Revision, nil, func() error {
			go func() {
				h.plugins.Close()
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
		err := h.plugins.WithPluginData(t.Context(), h.plugins.Inventory().Revision, nil, func() error {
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
	t.Cleanup(h.plugins.Close)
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
	if len(h.snapshot()) != 0 {
		t.Fatal("published partial installation")
	}
	close(release)
	installed := h.wait(t, first.ID, "")
	if !slices.Equal(installed.Completed, []string{themeID, appID}) {
		t.Fatalf("unexpected packages %q", installed.Completed)
	}
	h.wait(t, other.ID, changed)
	old := h.snapshot()[appID].entryURL
	h.request(t, "GET", old, nil, 200, nil)
	path := "/plugins/" + url.QueryEscape(appID)
	var view registryapi.View
	h.request(t, "GET", base+path, nil, 200, &view)
	if !view.Enabled || view.HasBackend || view.ID != appID || view.Issue != nil {
		t.Fatalf("unexpected plugin %+v", view)
	}
	var deps, app registryapi.Impact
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
	if h.snapshot()[appID].Enabled || h.snapshot()[themeID].entryURL == "" {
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
	check(t, h.backends.Storage.Namespace(appID).Set(t.Context(), "settings", []byte("true")))
	check(t, h.backends.Storage.Namespace(themeID).Set(t.Context(), "settings", []byte("false")))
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
	h.command(t, "POST", "/install", map[string]any{"target": plan.Target, "revision": catalog.Revision(plan.Plan)}, changed)
	plan.Steps[1].Distribution.Tarball = original
	_, err := h.db.Exec("CREATE TRIGGER fail_insert BEFORE INSERT ON plugin_installations WHEN NEW.plugin_id='@sample/app' BEGIN SELECT RAISE(ABORT,'failure'); END")
	check(t, err)
	h.command(t, "POST", "/install", plan.confirmation(), failed)
	files, err := os.ReadDir(h.assets.Directory)
	check(t, err)
	if len(files) != 0 {
		t.Fatalf("uncommitted assets left behind: %v", files)
	}
	h.restart(t)
	if len(h.snapshot()) != 0 {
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
	t.Cleanup(h.plugins.Close)
	h.request(t, "POST", base+"/install", plan.confirmation(), 202, nil)
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("download did not start")
	}
	// A slow fetch must not occupy the restore slot. This write is queued
	// behind the fetch and must reach a terminal state before registry teardown.
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	check(t, h.plugins.WithPluginData(ctx, h.plugins.Inventory().Revision, nil, func() error { return nil }))
	_, err := h.db.Exec("INSERT INTO plugin_retained VALUES(?,?)", appID, "1.0.0")
	check(t, err)
	var queued operation
	h.request(t, "POST", base+"/clear-data", map[string]any{"pluginId": appID}, 202, &queued)
	done := make(chan struct{})
	go func() { h.plugins.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		h.market.Close()
		<-done
		t.Fatal("registry waited for an uncancelled download")
	}
	ops := h.market.list()
	if len(ops) != 2 || ops[0].State != "failed" || ops[1].ID != queued.ID || !ops[1].Committed || ops[1].State != "succeeded" {
		t.Fatalf("shutdown lost accepted operation: %+v", ops)
	}
	retained, err := h.market.retained(t.Context())
	if err != nil || len(retained) != 0 {
		t.Fatal("queued clear did not commit", err)
	}
	h.restart(t)
	attempts, err := h.market.attempts(t.Context())
	check(t, err)
	if len(attempts) != 1 || attempts[0].State != "interrupted" || len(h.snapshot()) != 0 {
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
	t.Cleanup(h.plugins.Close)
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
	if len(h.snapshot()) != 0 {
		t.Fatal("stale catalog plan committed")
	}
}

func TestDownloadDiscardsStagingAfterInventoryChange(t *testing.T) {
	var h testHost
	h.start(t)
	began, release := make(chan struct{}), make(chan struct{})
	plan := h.preview(t, func(_ http.ResponseWriter, r *http.Request) bool {
		close(began)
		select {
		case <-release:
			return false
		case <-r.Context().Done():
			return true
		}
	})
	t.Cleanup(h.plugins.Close)
	var dependency installPreview
	h.request(t, "POST", base+"/install-plan", plan.Steps[0].Source, 200, &dependency)
	h.command(t, "POST", "/install", dependency.confirmation(), "")
	h.request(t, "POST", base+"/install-plan", plan.Target, 200, &plan)
	var op operation
	h.request(t, "POST", base+"/install", plan.confirmation(), 202, &op)
	select {
	case <-began:
	case <-time.After(5 * time.Second):
		t.Fatal("download not started")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if issue := h.plugins.SetEnabled(ctx, themeID, false, h.impact(themeID).Revision); issue != "" {
		t.Fatal(issue)
	}
	close(release)
	h.wait(t, op.ID, changed)
	files, err := os.ReadDir(h.assets.Directory)
	check(t, err)
	if current := h.snapshot(); len(files) != 1 || len(current) != 1 || current[themeID].Enabled {
		t.Fatalf("stale plan replaced current activation or leaked assets: %+v %v", current, files)
	}
}

func TestUpdateReusesDependencyAndCollectsReplacedBundle(t *testing.T) {
	var h testHost
	h.start(t)
	plan := h.preview(t, nil)
	h.command(t, "POST", "/install", plan.confirmation(), "")
	old := h.snapshot()
	var update installPreview
	h.request(t, "POST", base+"/install-plan", plan.Target, 200, &update)
	if len(update.Steps) != 2 || update.Steps[0].Action != "reuse" || update.Steps[1].Action != "update" {
		t.Fatalf("unexpected update %+v", update)
	}
	h.command(t, "POST", "/install", update.confirmation(), "")
	next := h.snapshot()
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
	_, err := h.db.Exec("CREATE TRIGGER fail_install BEFORE INSERT ON plugin_installations BEGIN SELECT RAISE(ABORT,'failure'); END")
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
	if p := h.snapshot()[themeID]; p.pkg.Version != "1.0.0" || p.entryURL == "" {
		t.Fatal("explicit downgrade failed")
	}
}

func TestInstallHonorsConfirmedEnabledIntent(t *testing.T) {
	var h testHost
	h.start(t)
	plan := h.preview(t, nil)
	h.command(t, "POST", "/install", plan.confirmation(), "")
	for _, id := range []string{appID, themeID} {
		h.command(t, "PATCH", "/plugins/"+url.QueryEscape(id), map[string]any{"enabled": false, "impactRevision": h.impact(id).Revision}, "")
	}
	var update installPreview
	h.request(t, "POST", base+"/install-plan", plan.Target, 200, &update)
	if len(update.Steps) != 2 || update.Steps[0].Enabled || update.Steps[1].Enabled {
		t.Fatal(update)
	}
	update.Steps[0].Enabled = true
	h.command(t, "POST", "/install", map[string]any{"target": update.Target, "revision": catalog.Revision(update.Plan)}, changed)
	update.Steps[0].Enabled = false
	h.command(t, "POST", "/install", update.confirmation(), "")
	h.restart(t)
	current := h.snapshot()
	if current[appID].Enabled || current[themeID].Enabled {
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
	s := &Service{app: &hostapi.AppContext{Host: hostapi.Extensions{Runtime: b}, State: publishFunc(func(id, topic string, data any) {
		status, ok := data.(map[string]bool)
		if id != PluginID || topic != "marketplace.cleanup" || !ok || len(status) != 1 || status["restartRequired"] {
			t.Fatalf("unexpected cleanup event %s %s %v", id, topic, data)
		}
		updates++
	})}}
	unsubscribe := b.Subscribe(runtimeapi.Observer{CleanupChanged: s.publishCleanup})
	defer unsubscribe()
	if err := b.Init(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	routes := new(httpserver.Router)
	s.registerHTTP(httpserver.Routes(routes.Group(repositoryBase)))
	mux, err := routes.Build(func(next http.Handler) http.Handler { return next }, http.NotFoundHandler())
	check(t, err)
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
	key := h.snapshot()[themeID].key
	h.plugins.Close()
	check(t, h.assets.Remove(key))
	h.restart(t)
	if p := h.snapshot()[themeID]; !p.Enabled || p.issue != "MARKETPLACE_PACKAGE_MISSING" {
		t.Fatal("expected missing package for enabled provider")
	}
	var view registryapi.View
	h.request(t, "GET", base+"/plugins/"+url.QueryEscape(appID), nil, 200, &view)
	if !view.Enabled || view.HasBackend || view.Runtime != nil || view.Blocked == nil ||
		view.Blocked.Code != "PLUGIN_DEPENDENCY_NOT_RUNNING" || view.Blocked.PluginID != themeID ||
		h.snapshot()[appID].entryURL != "" {
		t.Fatalf("unexpected consumer view %+v", view)
	}
}

func TestLargeInstallPreviewUsesCompactConfirmation(t *testing.T) {
	var h testHost
	h.start(t)
	plan := h.previewWithDescription(t, nil, strings.Repeat("a", 600<<10))
	data, err := json.Marshal(plan)
	check(t, err)
	if len(data) <= 1<<20 || plan.Revision != catalog.Revision(plan.Plan) {
		t.Fatal("expected a large preview bound to the complete plan")
	}
	h.request(t, "POST", base+"/install", map[string]any{"target": plan.Target, "revision": "invalid"}, 400, nil)
	h.request(t, "POST", base+"/install", map[string]any{"target": plan.Target, "revision": plan.Revision, "plan": nil}, 400, nil)
	op := h.command(t, "POST", "/install", plan.confirmation(), "")
	if op.Change.Revision != plan.Revision || !slices.Equal(op.Completed, []string{themeID, appID}) {
		t.Fatal("operation did not install the confirmed plan")
	}
}

func TestInventoryIsolatedFromRegistry(t *testing.T) {
	var h testHost
	h.start(t)
	plan := h.preview(t, nil)
	h.command(t, "POST", "/install", plan.confirmation(), "")
	inventory := h.plugins.Inventory()
	p := inventory.Owners[appID]
	if p.Version != "1.0.0" || p.HasStorage || p.DependsOn[themeID] == "" {
		t.Fatal(p)
	}
	p.DependsOn[themeID] = "*changed*"
	delete(inventory.Owners, themeID)
	fresh := h.plugins.Inventory()
	if fresh.Revision != inventory.Revision || len(fresh.Owners) != 2+len(h.builtins) || fresh.Owners[appID].DependsOn[themeID] == "*changed*" {
		t.Fatal("caller mutated the published registry")
	}
	h.command(t, "PATCH", "/plugins/"+url.QueryEscape(appID), map[string]any{"enabled": false, "impactRevision": h.impact(appID).Revision}, "")
	if h.plugins.Inventory().Revision == inventory.Revision {
		t.Fatal("enablement change did not invalidate the inventory")
	}
}

func (h *testHost) assertStored(t *testing.T, id, key, want string) {
	t.Helper()
	value, err := h.backends.Storage.Namespace(id).Get(t.Context(), key)
	check(t, err)
	if string(value) != want {
		t.Fatalf("%s[%s] = %q, want %q", id, key, value, want)
	}
}

func TestInstalledPluginsRestoredThroughMarketplace(t *testing.T) {
	var h testHost
	h.start(t)
	h.command(t, "POST", "/install", h.preview(t, nil).confirmation(), "")
	h.restart(t)
	var list struct{ Items []registryapi.View }
	h.request(t, "GET", base+"/plugins", nil, 200, &list)
	if len(list.Items) != 2 || h.entries[appID] == "" {
		t.Fatal("installed applications were not restored")
	}
	h.request(t, "GET", h.entries[appID], nil, 200, nil)
	baseline := h.plugins.Baseline()
	baseline[appID].Package.Nexus.DependsOn[themeID] = "corrupt"
	view, _ := h.plugins.Lookup(appID)
	if view.DependsOn[themeID] == "corrupt" {
		t.Fatal("baseline leaked the live dependency map")
	}
	view.DependsOn[themeID] = "corrupt"
	if h.plugins.Baseline()[appID].Package.Nexus.DependsOn[themeID] == "corrupt" {
		t.Fatal("lookup leaked the live dependency map")
	}
}

func TestRegistryInventoryPublication(t *testing.T) {
	var h testHost
	h.start(t)
	previous := ""
	verify := func(count int) {
		t.Helper()
		var list struct {
			Items    []registryapi.View
			Revision string
		}
		h.request(t, "GET", base+"/plugins", nil, 200, &list)
		if len(list.Items) != count || list.Revision == previous || list.Revision != h.inventoryRevision || list.Revision != h.plugins.Inventory().Revision {
			t.Fatalf("snapshot %v, notified %s after %s", list, h.inventoryRevision, previous)
		}
		previous = list.Revision
	}
	verify(0)
	h.command(t, "POST", "/install", h.preview(t, nil).confirmation(), "")
	verify(2)
	if code := h.plugins.SetEnabled(t.Context(), appID, false, h.impact(appID).Revision); code != "" {
		t.Fatal(code)
	}
	verify(2)
	if code := h.plugins.Uninstall(t.Context(), appID, h.impact(appID).Revision, false); code != "" {
		t.Fatal(code)
	}
	verify(1)
}
