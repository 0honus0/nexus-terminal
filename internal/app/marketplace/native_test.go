//go:build linux && cgo && !android

package marketplace

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/0honus0/nexus-terminal/internal/plugin/catalog"
)

// Version 2 intentionally ships a library which still registers as version 1.
func (h *testHost) nativeRepository(t *testing.T) string {
	t.Helper()
	entry := catalog.Entry{Frontend: "web/index.js", Backend: "native/backend.so"}
	manifest := catalog.Manifest{Name: appID, Type: "module", PeerDependencies: map[string]string{"nexus-terminal": ">=0.0.1"}, Nexus: catalog.Nexus{Kind: "extension", Entry: entry}}
	if !manifest.Supported() {
		t.Skip("native plugins require glibc")
	}
	libraries := map[string][]byte{}
	for _, version := range []string{"1.0.0", "1.1.0"} {
		libraries[version] = nativeLibrary(t, appID, version)
	}
	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	var releases []any
	for _, version := range []string{"1.0.0", "1.1.0", "2.0.0", "3.0.0"} {
		manifest.Version = version
		manifest.Nexus.Entry = entry
		library := libraries[version]
		switch version {
		case "1.1.0":
			manifest.Nexus.Entry.Frontend = ""
		case "2.0.0":
			library = libraries["1.0.0"]
		case "3.0.0":
			manifest.Nexus.Entry.Backend = ""
		}
		data := bundle(t, manifest, library)
		path := "/" + version + ".tgz"
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) { w.Write(data) })
		sum := sha256.Sum256(data)
		d := catalog.Distribution{Tarball: server.URL + path, Integrity: "sha256-" + base64.StdEncoding.EncodeToString(sum[:])}
		if manifest.Native() {
			d.Platform = &catalog.Platform{OS: "linux", Arch: runtime.GOARCH, Libc: "glibc", ABI: "1"}
		}
		releases = append(releases, map[string]any{"package": manifest, "distributions": []catalog.Distribution{d}})
	}
	mux.HandleFunc("/catalog", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode([]any{map[string]any{"id": appID, "versions": releases}})
	})
	var repo catalog.Repository
	h.request(t, "POST", strings.TrimSuffix(base, "/manager")+"/repositories", map[string]string{"url": server.URL + "/catalog"}, 201, &repo)
	return repo.ID
}

func (h *testHost) installVersion(t *testing.T, repo, version, issue string) {
	t.Helper()
	var plan installPreview
	h.request(t, "POST", base+"/install-plan", catalog.Source{Kind: "repository", PluginID: appID, Version: version, RepositoryID: repo}, 200, &plan)
	if len(plan.Blockers) != 0 || len(plan.Steps) != 1 {
		t.Fatalf("bad plan %+v", plan)
	}
	h.command(t, "POST", "/install", plan.confirmation(), issue)
}

func (h *testHost) checkBackendVersion(t *testing.T, id, want string) {
	t.Helper()
	var result struct {
		Version string `json:"version"`
	}
	h.request(t, "GET", "/api/plugins/"+url.QueryEscape(id)+"/test", nil, 200, &result)
	if result.Version != want {
		t.Fatalf("%s backend version %q, want %q", id, result.Version, want)
	}
}

func TestNativeActivationRollbackAndRetirement(t *testing.T) {
	var h testHost
	h.start(t)
	repo := h.nativeRepository(t)
	h.installVersion(t, repo, "1.0.0", "")
	old := h.market.snapshot()[appID]
	endpoint := "/api/plugins/" + url.QueryEscape(appID) + "/test"
	path := "/plugins/" + url.QueryEscape(appID)
	if v := old.view(); !v.HasBackend || v.Runtime == nil || v.Runtime.Runtime != "running" || v.Runtime.Readiness.State != "ready" {
		t.Fatalf("unexpected view %+v", v)
	}
	h.request(t, "GET", endpoint, nil, 200, nil)
	h.command(t, "PATCH", path, map[string]any{"enabled": true}, "")
	if h.backends.Pending() {
		t.Fatal("idempotent enable retired an active backend")
	}
	_, err := h.db.Exec("INSERT INTO backend_storage(plugin_id,key,value) VALUES(?, 'key', ?)", appID, []byte("true"))
	check(t, err)
	assertRows := func(want int) {
		t.Helper()
		var count int
		check(t, h.db.QueryRow("SELECT COUNT(*) FROM backend_storage WHERE plugin_id=?", appID).Scan(&count))
		if count != want {
			t.Fatalf("expected %d rows, got %d", want, count)
		}
	}
	h.installVersion(t, repo, "2.0.0", invalidBackend)
	if current := h.market.snapshot()[appID]; current.key != old.key || current.entryURL != old.entryURL {
		t.Fatal("failed upgrade retired the live package")
	}
	h.request(t, "GET", old.entryURL, nil, 200, nil)
	h.request(t, "GET", endpoint, nil, 200, nil)
	assertRows(1)

	// Revert a database failure after the old instance was paused.
	_, err = h.db.Exec("CREATE TRIGGER block_data BEFORE DELETE ON backend_storage BEGIN SELECT RAISE(ABORT,'storage busy'); END")
	check(t, err)
	remove := func(data, issue string) {
		t.Helper()
		h.command(t, "POST", "/uninstall", map[string]any{"pluginId": appID, "revision": h.market.snapshot().impact(appID).Revision, "data": data}, issue)
	}
	remove("clear", failed)
	assertRows(1)
	h.request(t, "GET", endpoint, nil, 200, nil)
	_, err = h.db.Exec("DROP TRIGGER block_data")
	check(t, err)

	h.installVersion(t, repo, "1.1.0", "")
	assertRows(1)
	h.request(t, "GET", old.entryURL, nil, 404, nil)
	h.checkBackendVersion(t, appID, "1.1.0")
	if v := h.market.snapshot()[appID]; v.entryURL != "" || v.runtime() == nil || v.runtime().Version != "1.1.0" {
		t.Fatal("backend-only upgrade did not replace mixed package")
	}
	h.command(t, "PATCH", path, map[string]any{"enabled": false, "impactRevision": h.market.snapshot().impact(appID).Revision}, "")
	h.request(t, "GET", endpoint, nil, 404, nil)
	h.command(t, "PATCH", path, map[string]any{"enabled": true}, "")
	h.checkBackendVersion(t, appID, "1.1.0")
	h.restart(t)
	h.checkBackendVersion(t, appID, "1.1.0")
	remove("keep", "")
	h.request(t, "GET", endpoint, nil, 404, nil)
	assertRows(1)
	h.installVersion(t, repo, "1.0.0", "")
	h.installVersion(t, repo, "3.0.0", "")
	h.request(t, "GET", endpoint, nil, 404, nil)
	if v := h.market.snapshot()[appID].view(); v.HasBackend || v.Runtime != nil {
		t.Fatalf("stale runtime %+v", v)
	}
	assertRows(1)
	remove("clear", "")
	assertRows(0)
}

func nativeLibrary(t *testing.T, id, version string) []byte {
	t.Helper()
	file := filepath.Join(t.TempDir(), "backend.so")
	cc := os.Getenv("CC")
	if cc == "" {
		cc = "cc"
	}
	cmd := exec.CommandContext(t.Context(), cc, "-shared", "-fPIC", "-I../../../sdk/native", `-DVERSION="`+version+`"`, `-DPLUGIN_ID="`+id+`"`, "-o", file, "testdata/backend.c")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("compiling native fixture: %v %s", err, out)
	}
	library, err := os.ReadFile(file)
	check(t, err)
	return library
}

func TestDisabledUpgradeChecksRegistrationBeforeReplacement(t *testing.T) {
	var h testHost
	h.start(t)
	repo := h.nativeRepository(t)
	h.installVersion(t, repo, "1.0.0", "")
	path := "/plugins/" + url.QueryEscape(appID)
	h.command(t, "PATCH", path, map[string]any{"enabled": false, "impactRevision": h.market.snapshot().impact(appID).Revision}, "")
	old := h.market.snapshot()[appID]
	h.installVersion(t, repo, "2.0.0", invalidBackend)
	h.restart(t)
	current := h.market.snapshot()[appID]
	if current.key != old.key || current.pkg.Version != "1.0.0" || current.enabled || current.entryURL != "" {
		t.Fatal("invalid replacement changed disabled package")
	}
	if _, err := h.assets.BackendSource(current.key, current.pkg); err != nil {
		t.Fatal(err)
	}
	h.installVersion(t, repo, "1.1.0", "")
	endpoint := "/api/plugins/" + url.QueryEscape(appID) + "/test"
	h.request(t, "GET", endpoint, nil, 404, nil)
	if p := h.market.snapshot()[appID]; p.enabled || p.pkg.Version != "1.1.0" {
		t.Fatal("validating registration changed activation intent")
	}
	h.command(t, "PATCH", path, map[string]bool{"enabled": true}, "")
	h.request(t, "GET", endpoint, nil, 200, nil)
}

func TestCleanupAfterReusingIdleBackend(t *testing.T) {
	var h testHost
	h.start(t)
	var events []bool
	h.market.Publish = func(id, topic string, data any) {
		if id == PluginID && topic == "marketplace.cleanup" {
			events = append(events, data.(map[string]bool)["restartRequired"])
		}
		h.publish(id, topic, data)
	}
	h.backends.CleanupChanged = h.market.PublishCleanup
	h.installVersion(t, h.nativeRepository(t), "1.0.0", "")
	path := "/plugins/" + url.QueryEscape(appID)
	for _, enabled := range []bool{false, true} {
		body := map[string]any{"enabled": enabled}
		if !enabled {
			body["impactRevision"] = h.market.snapshot().impact(appID).Revision
		}
		h.command(t, "PATCH", path, body, "")
		var status map[string]bool
		h.request(t, "GET", base+"/cleanup", nil, 200, &status)
		want := !enabled
		if len(events) == 0 || events[len(events)-1] != want || status["restartRequired"] != want {
			t.Fatalf("enabled=%t, cleanup events %v, GET %v", enabled, events, status)
		}
	}
}
