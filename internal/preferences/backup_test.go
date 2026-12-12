package preferences

import (
	"encoding/json"
	"maps"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/0honus0/nexus-terminal/internal/version"
	"github.com/google/uuid"
)

func TestBackupLifecycle(t *testing.T) {
	var events []string
	s, mux := host(t, func(id, name string, value any) {
		if id == backupID && name == "backup.status" {
			if job := value.(jobStatus).Job; job != nil {
				events = append(events, job.State)
			}
		}
	})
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
		Token    string
		Installs []any
		Tables   []struct {
			PluginID string
			Table    string
			Rows     int
		}
	}
	input := importRequest{password, file}
	call(t, mux, "POST", backupPath+"/preview", input, 200, &plan)
	if uuid.Validate(plan.Token) != nil || plan.Installs == nil || len(plan.Installs) != 0 ||
		len(plan.Tables) != 1 || plan.Tables[0].PluginID != settingsID || plan.Tables[0].Table != "preferences" || plan.Tables[0].Rows != 1 {
		t.Fatalf("invalid preview: %+v", plan)
	}
	req := restoreRequest{input, plan.Token}
	expired := s.backup.previews[0]
	expired.token = uuid.NewString()
	expired.expires = time.Now().Add(-time.Minute)
	s.backup.previews = append(s.backup.previews, expired)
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

	// Keep the write pending until the receiving HTTP request has already returned.
	var job restoreJob
	var done chan struct{}
	func() {
		s.write.Lock()
		defer s.write.Unlock()
		call(t, mux, "POST", backupPath+"/restore", req, 202, &job)
		if uuid.Validate(job.ID) != nil || job.State != "restoring" {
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
		s.backup.mu.Lock()
		done = s.backup.active
		s.backup.mu.Unlock()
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
	if saved.Revision != 2 || !maps.Equal(saved.Preferences, defaults) {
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
	values, err := json.Marshal(defaults)
	if err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*archive){
		func(a *archive) { a.Packages = []backupPackage{{}} },
		func(a *archive) { a.Entries = append(a.Entries, a.Entries[0]) },
		func(a *archive) { a.Entries[0].PluginID = "other" },
		func(a *archive) { a.Entries[0].Table.Version++ },
		func(a *archive) { a.Entries[0].Rows[0].Value = "{}" },
		func(a *archive) { a.Entries[0].Rows[0].ID = "other" },
	} {
		input := archive{Packages: []backupPackage{}, Entries: []entry{{settingsID, version.Host, settingsTable, []row{{ID: "owner", Value: string(values)}}}}}
		mutate(&input)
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
	if _, err := s.DB.Exec("DROP TABLE preferences"); err != nil {
		t.Fatal(err)
	}
	if !s.backup.begin(httptest.NewRecorder()) {
		t.Fatal("busy")
	}
	job := restoreJob{ID: uuid.NewString(), State: "restoring"}
	s.apply(job, &archive{settings: defaults})
	var status jobStatus
	call(t, mux, "GET", backupPath+"/status", nil, 200, &status)
	if status.Job == nil || status.Job.ID != job.ID || status.Job.State != "failed" {
		t.Fatalf("incorrect failed-job status %+v", status)
	}
}
