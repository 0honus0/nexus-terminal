package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/0honus0/nexus-terminal/backend/internal/app/settings"
	"github.com/0honus0/nexus-terminal/backend/internal/hostapi"
	"github.com/0honus0/nexus-terminal/backend/internal/infra/httpserver"
	"github.com/0honus0/nexus-terminal/backend/internal/infra/httpserver/api"
	"github.com/0honus0/nexus-terminal/backend/internal/infra/sqlite"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/registry/api"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/store"
	"github.com/0honus0/nexus-terminal/backend/internal/system/module"

	"github.com/google/uuid"
)

const (
	settingsRoot = "/settings"
	settingsPath = settingsRoot + "/preferences"
	backupPath   = "/backup"
)

type snapshot struct {
	Preferences map[string]any
	Revision    int64
}

// Unit tests add synthetic packages to a document-only snapshot.
// Loader tests cover the complete registry and real mutation lock.
type emptyRegistry struct{ registryapi.Registry }

func (emptyRegistry) Inventory() registryapi.Inventory { return registryapi.Inventory{} }
func (emptyRegistry) ValidReference(_, provider string, deps map[string]string) bool {
	return deps[provider] != ""
}
func (emptyRegistry) WithPluginData(_ context.Context, _ string, roots []string, run func() error) error {
	if len(roots) != 0 {
		return errDependency
	}
	return run()
}

type publishFunc func(string, string, any)

func (p publishFunc) Publish(topic string, value any) { p(PluginID, topic, value) }

func host(t *testing.T, publish func(string, string, any)) (*Service, http.Handler) {
	t.Helper()
	database, err := sqlite.Open(t.Context(), filepath.Join(t.TempDir(), "host.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	records := &store.Service{KeyPath: filepath.Join(t.TempDir(), "test.key")}
	routes := new(httpserver.Router)
	prefs := new(settings.Service)
	if err := prefs.Register(&hostapi.AppContext{ID: settings.PluginID, HTTP: httpserver.Routes(routes.Group(settingsRoot)), Host: hostapi.Extensions{Documents: records.Documents(settings.PluginID), DB: database.Scope(settings.PluginID)}}); err != nil {
		t.Fatal(err)
	}
	if err := records.Register(&module.Context{DB: database.Scope("store")}); err != nil {
		t.Fatal(err)
	}
	s := new(Service)
	t.Cleanup(s.Close)
	if err := s.Register(&hostapi.AppContext{ID: PluginID, Log: slog.Default(), State: publishFunc(publish), HTTP: httpserver.Routes(routes.Group(backupPath)),
		Host: hostapi.Extensions{Plugins: emptyRegistry{}, Snapshot: records, Documents: records.Documents(PluginID), DB: database.Scope(PluginID)}}); err != nil {
		t.Fatal(err)
	}
	mux, err := routes.Build(func(next http.Handler) http.Handler { return next }, http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Initialize(t.Context()); err != nil {
		t.Fatal(err)
	}
	unsubscribe, err := prefs.Subscribe(t.Context(), func(name string, value any) { publish(settings.PluginID, name, value) })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(unsubscribe)
	if err := records.Init(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.Init(t.Context()); err != nil {
		t.Fatal(err)
	}
	return s, mux
}

func call(t *testing.T, mux http.Handler, method, path string, body any, status int, dst any) {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != status {
		t.Fatalf("%s %s returned %d, expected %d: %s", method, path, w.Code, status, w.Body.String())
	}
	if dst != nil {
		if err := json.Unmarshal(w.Body.Bytes(), dst); err != nil {
			t.Fatal(err)
		}
	}
}

func TestBackupLifecycle(t *testing.T) {
	var events []string
	var initialStatuses int
	var holdPublication <-chan struct{}
	s, mux := host(t, func(id, name string, value any) {
		if id == settings.PluginID && holdPublication != nil {
			<-holdPublication
		}
		if id == PluginID && name == "backup.status" {
			if job := value.(jobStatus).Job; job != nil {
				events = append(events, job.State)
			} else {
				initialStatuses++
			}
		}
	})
	if initialStatuses != 1 {
		t.Fatalf("got %d initial backup snapshots, want 1", initialStatuses)
	}
	var initial snapshot
	call(t, mux, "GET", settingsPath, nil, 200, &initial)
	var status jobStatus
	call(t, mux, "GET", backupPath+"/status", nil, 200, &status)
	if status.Job != nil {
		t.Fatalf("unexpected initial restore status %+v", status)
	}
	password := "测试-password"
	var file backupFile
	call(t, mux, "POST", backupPath+"/export", exportRequest{password}, 200, &file)
	if file.Format != 1 || file.Payload == "" {
		t.Fatal("missing archive")
	}
	var problem struct{ Code string }
	call(t, mux, "POST", backupPath+"/preview", importRequest{"wrong", file}, 400, &problem)
	if problem.Code != "BACKUP_DECRYPT_FAILED" {
		t.Fatalf("incorrect error: %s", problem.Code)
	}
	var plan struct {
		Token  string
		JobID  string
		Tables []struct {
			PluginID string
			Table    string
			Rows     int
		}
	}
	input := importRequest{password, file}
	call(t, mux, "POST", backupPath+"/preview", input, 200, &plan)
	if uuid.Validate(plan.Token) != nil || uuid.Validate(plan.JobID) != nil || plan.Token == plan.JobID ||
		len(plan.Tables) != 1 || plan.Tables[0].PluginID != settings.PluginID || plan.Tables[0].Table != "preferences" || plan.Tables[0].Rows != 1 {
		t.Fatalf("invalid preview: %+v", plan)
	}
	req := restoreRequest{input, plan.Token}
	expired := s.previews[0]
	expired.token = uuid.NewString()
	expired.expires = time.Now().Add(-time.Minute)
	s.previews = append(s.previews, expired)
	call(t, mux, "POST", backupPath+"/restore", restoreRequest{input, expired.token}, 409, &problem)
	if problem.Code != "BACKUP_PREVIEW_EXPIRED" {
		t.Fatal("expired preview accepted")
	}
	tampered := req
	tampered.File.Payload = "AAAA" + file.Payload
	call(t, mux, "POST", backupPath+"/restore", tampered, 409, &problem)
	if problem.Code != "BACKUP_PREVIEW_EXPIRED" {
		t.Fatalf("unbound token: %s", problem.Code)
	}
	call(t, mux, "PATCH", settingsPath, map[string]any{"theme": "dark"}, 200, nil)

	// Hold publication after commit to check that the HTTP request returns
	// while the accepted job still owns the backup slot.
	var job restoreJob
	var done chan struct{}
	func() {
		release := make(chan struct{})
		defer close(release)
		holdPublication = release
		call(t, mux, "POST", backupPath+"/restore", req, 202, &job)
		if uuid.Validate(job.ID) != nil || job.ID != plan.JobID || job.State != "restoring" {
			t.Fatalf("incorrect job: %+v", job)
		}
		call(t, mux, "POST", backupPath+"/export", exportRequest{password}, 409, &problem)
		if problem.Code != "BACKUP_BUSY" {
			t.Fatalf("busy request: %s", problem.Code)
		}
		call(t, mux, "GET", backupPath+"/status", nil, 200, &status)
		if status.Job == nil || *status.Job != job {
			t.Fatalf("running status: %+v", status)
		}
		s.mu.Lock()
		done = s.active
		s.mu.Unlock()
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("restore did not finish")
	}
	call(t, mux, "GET", backupPath+"/status", nil, 200, &status)
	if status.Job == nil || status.Job.ID != job.ID || status.Job.State != "succeeded" || !slices.Equal(events, []string{"restoring", "succeeded"}) {
		t.Fatalf("final status: %+v, events %v", status, events)
	}
	var saved snapshot
	call(t, mux, "GET", settingsPath, nil, 200, &saved)
	if saved.Revision != 2 || !maps.Equal(saved.Preferences, initial.Preferences) {
		t.Fatalf("restored preferences: %+v", saved)
	}
	call(t, mux, "POST", backupPath+"/restore", req, 409, &problem)
	if problem.Code != "BACKUP_PREVIEW_EXPIRED" {
		t.Fatal("accepted a consumed token")
	}
	s.Close()
	call(t, mux, "POST", backupPath+"/export", exportRequest{password}, 503, nil)
}

func TestArchiveRejectsUnsupportedEntries(t *testing.T) {
	s, _ := host(t, func(string, string, any) {})
	for _, mutate := range []func(*archive){
		func(a *archive) { a.Packages = []backupPackage{{}} },
		func(a *archive) { a.Entries = append(a.Entries, a.Entries[0]) },
		func(a *archive) { a.Entries[0].PluginID = "other" },
		func(a *archive) { a.Entries[0].Table.Version++ },
		func(a *archive) { a.Entries[0].Rows[0].Value = "{}" },
		func(a *archive) { a.Entries[0].Rows[0].ID = "other" },
		func(a *archive) { a.Entries[0].Rows[0].Secret = true },
	} {
		input, err := s.capture(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		mutate(input)
		raw, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.parseArchive(raw); err == nil {
			t.Fatalf("accepted unsupported archive %s", raw)
		}
	}
}

func TestRestoreFailure(t *testing.T) {
	s, mux := host(t, func(string, string, any) {})
	values, err := s.capture(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.app.Host.DB.SQL().Close(); err != nil {
		t.Fatal(err)
	}
	httpserver.Handle(func(c httpapi.Request) {
		if !s.begin(c) {
			t.Fatal("busy")
		}
	})(httptest.NewRecorder(), httptest.NewRequest("POST", "/", nil))
	job := restoreJob{ID: uuid.NewString(), State: "restoring"}
	s.apply(job, values)
	var status jobStatus
	call(t, mux, "GET", backupPath+"/status", nil, 200, &status)
	if status.Job == nil || status.Job.ID != job.ID || status.Job.State != "failed" {
		t.Fatalf("incorrect failed-job status %+v", status)
	}
}

func TestPreviewListsMissingPluginsWithoutIssuingToken(t *testing.T) {
	s, mux := host(t, func(string, string, any) {})
	a, err := s.capture(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{filesID, workspaceID} {
		a.Packages = append(a.Packages, backupPackage{PluginID: id, PluginVersion: "0.0.3"})
		a.Entries = append(a.Entries, entry{id, "0.0.3", storageTable, []row{{ID: "name", Value: "true"}}})
	}
	const password = "fixture-password"
	file, err := encodeArchive(a, password)
	if err != nil {
		t.Fatal(err)
	}
	var problem struct {
		Code, Token, JobID string
		Details            []struct{ PluginID, Required, Installed string }
	}
	call(t, mux, "POST", backupPath+"/preview", importRequest{password, file}, 409, &problem)
	if problem.Code != errDependency.Error() || problem.Token != "" || problem.JobID != "" || len(problem.Details) != 2 || len(s.previews) != 0 {
		t.Fatalf("unexpected missing plugin problem: %+v", problem)
	}
	for i, item := range problem.Details {
		if item.PluginID != a.Packages[i].PluginID || item.Required != "0.0.3" || item.Installed != "" {
			t.Fatalf("requirement %d: %+v", i, item)
		}
	}
	var wrong struct {
		Code    string
		Details json.RawMessage
	}
	call(t, mux, "POST", backupPath+"/preview", importRequest{"incorrect", file}, 400, &wrong)
	if wrong.Code != errDecrypt.Error() || len(wrong.Details) != 0 {
		t.Fatal("unopened archive exposed plugin details")
	}
}
