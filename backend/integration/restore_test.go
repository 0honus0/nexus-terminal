package integration_test

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

func TestRestoreAcrossRestart(t *testing.T) {
	const backup = "/api/plugins/%40nexus-terminal%2Fbackup"
	const status = "backup.status"
	type job struct{ ID, State string }
	type notification struct{ Job *job }

	var h hostProcess
	var client device
	dir := t.TempDir()
	h.start(t, dir)
	client.connect(t, &h, true)

	var saved preferences
	client.call(t, "PATCH", settingsPath, `{"theme":"dark","wallpaper":"dunes","desktopStyle":"cream"}`, 200, nil)
	client.call(t, "PATCH", settingsRoot+"/pins", `{"keys":["builtin:settings"],"pinned":true}`, 200, &saved)
	const password = "fixture-archive"
	var file json.RawMessage
	client.call(t, "POST", backup+"/export", encode(t, map[string]string{"password": password}), 200, &file)
	input := map[string]any{"file": file, "password": password}
	var jobID string
	preview := func() string {
		t.Helper()
		var plan struct{ Token, JobID string }
		client.call(t, "POST", backup+"/preview", encode(t, input), 200, &plan)
		if plan.Token == "" || plan.JobID == "" || plan.Token == plan.JobID || jobID == plan.JobID {
			t.Fatal("missing preview token")
		}
		jobID = plan.JobID
		return encode(t, map[string]any{"file": file, "password": password, "token": plan.Token})
	}
	expired := preview()
	var changed preferences
	client.call(t, "PATCH", settingsPath, `{"theme":"light"}`, 200, &changed)
	h.crash(t)
	h.start(t, dir)
	var problem struct{ Code string }
	client.call(t, "POST", backup+"/restore", expired, 409, &problem)
	if problem.Code != "BACKUP_PREVIEW_EXPIRED" {
		t.Fatalf("unexpected problem: %s", problem.Code)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	ws := client.subscribe(t, ctx, "@nexus-terminal/backup", status)
	read := func() *job { return snapshot[notification](t, ctx, ws, status).Job }
	if read() != nil {
		t.Fatal("unexpected job before restore")
	}
	settings := client.subscribe(t, ctx, "@nexus-terminal/settings", "preferences")
	before := snapshot[preferences](t, ctx, settings, "preferences")
	if before.Revision != changed.Revision || !reflect.DeepEqual(before.Preferences, changed.Preferences) {
		t.Fatal("expired confirmation modified preferences")
	}
	var accepted job
	client.call(t, "POST", backup+"/restore", preview(), 202, &accepted)
	if accepted.ID != jobID {
		t.Fatal("accepted job did not match the new preview after restart")
	}
	for _, want := range []string{"restoring", "succeeded"} {
		got := read()
		if got == nil || got.ID != accepted.ID || got.State != want {
			t.Fatalf("want %s, got %+v", want, got)
		}
	}
	after := snapshot[preferences](t, ctx, settings, "preferences")
	if after.Revision != changed.Revision+1 || !reflect.DeepEqual(after.Preferences, saved.Preferences) {
		t.Fatal("unexpected restore snapshot")
	}
	h.crash(t)
	h.start(t, dir)
	var statusAfterRestart notification
	client.call(t, "GET", backup+"/status", "", 200, &statusAfterRestart)
	if statusAfterRestart.Job != nil {
		t.Fatal("restart replayed a stale job as a new restore")
	}
	var persisted preferences
	client.call(t, "GET", settingsPath, "", 200, &persisted)
	if persisted.Revision != after.Revision || !reflect.DeepEqual(persisted.Preferences, saved.Preferences) {
		t.Fatal("successful restore was lost on restart")
	}
}
