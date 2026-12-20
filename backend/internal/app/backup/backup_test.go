package backup

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/0honus0/nexus-terminal/backend/internal/app/settings"
	"github.com/0honus0/nexus-terminal/backend/internal/platform/storage"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/runtime"
	"github.com/google/uuid"
	_ "modernc.org/sqlite"
)

const settingsPath = "/api/plugins/%40nexus-terminal%2Fsettings/preferences"

type snapshot struct {
	Preferences map[string]any
	Revision    int64
}

func host(t *testing.T, publish func(string, string, any)) (*Service, *http.ServeMux) {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	prefs := &settings.Service{DB: db, Publish: publish}
	if err := prefs.Init(t.Context()); err != nil {
		t.Fatal(err)
	}
	store := &storage.Service{DB: db, KeyPath: filepath.Join(t.TempDir(), "test.key")}
	runtime := &runtime.Service{Storage: store, Directory: t.TempDir()}
	if err := runtime.Init(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(runtime.Close)
	s := &Service{DB: db, Publish: publish, Settings: prefs, Storage: store}
	t.Cleanup(s.Close)
	mux := http.NewServeMux()
	prefs.Register(mux)
	s.Register(mux)
	return s, mux
}

func call(t *testing.T, mux *http.ServeMux, method, path string, body any, status int, dst any) {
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
	s, mux := host(t, func(id, name string, value any) {
		if id == PluginID && name == "backup.status" {
			if job := value.(jobStatus).Job; job != nil {
				events = append(events, job.State)
			}
		}
	})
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
		s.Settings.Publish = func(string, string, any) { <-release }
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
		if _, err := parseArchive(raw); err == nil {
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
	if err := s.DB.Close(); err != nil {
		t.Fatal(err)
	}
	if !s.begin(httptest.NewRecorder()) {
		t.Fatal("busy")
	}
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
