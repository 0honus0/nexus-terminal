package integration_test

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/0honus0/nexus-terminal/backend/internal/system/auth"
	"github.com/0honus0/nexus-terminal/backend/internal/system/module"
	"github.com/0honus0/nexus-terminal/backend/internal/system/state"

	"github.com/0honus0/nexus-terminal/backend/internal/infra/httpserver"
	"github.com/0honus0/nexus-terminal/backend/internal/infra/sqlite"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/catalog"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/native"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/runtime"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/store"
)

type workspaceAuth struct{ auth.Service }

func (*workspaceAuth) SessionID(*http.Request) string            { return "fixture" }
func (*workspaceAuth) SessionDone(*http.Request) <-chan struct{} { return make(chan struct{}) }

// Load the packaged Rust library directly so this test also checks the
// ABI independently of the market's dependency planner and install flow.
func TestNativeWorkspaceBackend(t *testing.T) {
	ctx := t.Context()
	var pkg catalog.Manifest
	var archive string
	for _, entry := range packageIndex(t) {
		if entry.ID == "@nexus-terminal/workspace" {
			pkg = entry.Versions[0].Package
			archive = filepath.Base(entry.Versions[0].Distributions[0].Tarball)
		}
	}
	if archive == "" {
		t.Fatal("workspace package missing")
	}
	source := native.Source{Path: filepath.Join(t.TempDir(), "backend.so")}
	file, err := os.Open(filepath.Join(filepath.Dir(os.Getenv("NEXUS_TEST_CATALOG")), archive))
	must(t, err)
	defer file.Close()
	compressed, err := gzip.NewReader(file)
	must(t, err)
	defer compressed.Close()
	entries := tar.NewReader(compressed)
	for {
		header, err := entries.Next()
		must(t, err)
		if header.Name != "package/"+pkg.Nexus.Entry.Backend {
			continue
		}
		out, err := os.Create(source.Path)
		must(t, err)
		digest := sha256.New()
		_, err = io.Copy(io.MultiWriter(out, digest), entries)
		must(t, out.Close())
		must(t, err)
		source.SHA256 = hex.EncodeToString(digest.Sum(nil))
		break
	}
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "host.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	records := &store.Service{KeyPath: filepath.Join(t.TempDir(), "backend.key")}
	if err := records.Register(&module.Context{DB: db.Scope("store")}); err != nil {
		t.Fatal(err)
	}
	if err := db.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	service := runtime.Service{
		Storage:   records,
		Directory: t.TempDir(),
	}
	routes := new(httpserver.Router)
	if err := service.Register(&module.Context{HTTP: routes.Group("/api"), Directory: t.TempDir(), State: new(state.Hub), Auth: new(workspaceAuth)}); err != nil {
		t.Fatal(err)
	}
	if err := service.Init(ctx); err != nil {
		t.Fatal(err)
	}
	defer service.Close()

	mux, err := routes.Build(func(next http.Handler) http.Handler { return next }, http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	activate := func() {
		t.Helper()
		instance, err := service.Prepare(ctx, source, pkg)
		if err != nil {
			t.Fatal(err)
		}
		service.Activate(pkg.Name, instance)
	}
	request := func(method, profile, body string, status int) string {
		t.Helper()
		req := httptest.NewRequest(method, "/api/plugins/%40nexus-terminal%2Fworkspace/layouts/"+profile, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		out := httptest.NewRecorder()
		mux.ServeHTTP(out, req)
		if out.Code != status {
			t.Fatalf("%s /layouts/%s returned %d, expected %d: %s", method, profile, out.Code, status, out.Body)
		}
		return out.Body.String()
	}
	emptyLayout := func(profile string) {
		t.Helper()
		body := request("GET", profile, "", 200)
		var response map[string]any
		must(t, json.Unmarshal([]byte(body), &response))
		if layout, ok := response["layout"]; !ok || layout != nil {
			t.Fatalf("expected an explicit null layout for %s", profile)
		}
	}
	activate()
	emptyLayout("compact")
	request("GET", "medium", "", 400)
	request("PUT", "wide", `{}`, 400)
	const value = `{"version":4,"locked":true,"dock":{"grid":{"width":640,"height":480,"orientation":"HORIZONTAL","root":{"type":"branch","data":[]}},"panels":{}}}`
	if body := request("PUT", "compact", value, 204); body != "" {
		t.Fatal(body)
	}
	emptyLayout("wide")
	service.Activate(pkg.Name, nil)
	request("GET", "compact", "", 404)
	activate()
	// An explicit stop leaves no active instance to stage alongside.
	images, err := os.ReadDir(service.Directory)
	must(t, err)
	if len(images) != 1 || service.Pending() {
		t.Fatal("workspace reactivation should reuse its only shadow")
	}
	body := request("GET", "compact", "", 200)
	var result struct {
		Layout struct {
			Version int
			Locked  bool
		}
	}
	if json.Unmarshal([]byte(body), &result) != nil || result.Layout.Version != 4 || !result.Layout.Locked {
		t.Fatal(body)
	}
}
