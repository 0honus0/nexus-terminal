package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/0honus0/nexus-terminal/backend/internal/plugin/catalog"
)

const backup = "/api/plugins/%40nexus-terminal%2Fbackup"

func confirmPluginRestore(t *testing.T, target *device, input map[string]any, token, jobID string) {
	t.Helper()
	const topic = "backup.status"
	input["token"] = token
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	ws := target.subscribe(t, ctx, "@nexus-terminal/backup", topic)
	defer ws.CloseNow()
	type job struct{ ID, State, Error string }
	type status struct{ Job *job }
	if snapshot[status](t, ctx, ws, topic).Job != nil {
		t.Fatal("unexpected job")
	}
	var accepted job
	target.call(t, "POST", backup+"/restore", encode(t, input), 202, &accepted)
	if accepted.ID != jobID || accepted.ID == token {
		t.Fatal("unexpected restore job identity")
	}
	for _, want := range []string{"restoring", "succeeded"} {
		current := snapshot[status](t, ctx, ws, topic).Job
		if current == nil || current.ID != accepted.ID || current.State != want {
			t.Fatalf("restore failed: %+v", current)
		}
	}
}

// Use two independent host processes and the disposable loopback peer. Only an
// encrypted file crosses between them. The receiver already owns its key.
func TestNativeBackupAcrossHosts(t *testing.T) {
	t.Run("active", func(t *testing.T) { backupAcrossHosts(t, false) })
	t.Run("disabled", func(t *testing.T) { backupAcrossHosts(t, true) })
}

func backupAcrossHosts(t *testing.T, disabled bool) {
	const record = manager + "/plugins/%40nexus-terminal%2Fcredentials"
	disable := func(c *device) {
		t.Helper()
		var impact struct{ Revision string }
		c.call(t, "GET", record+"/runtime-impact", "", 200, &impact)
		nativeOperation(t, c, "PATCH", record, map[string]any{"enabled": false, "impactRevision": impact.Revision}, "")
		c.call(t, "GET", credentialsPath, "", 404, nil)
	}
	const workspace = "@nexus-terminal/workspace"
	var source localConnection
	source.start(t, workspace, fileManagerID)
	favorite := fileFavorites(t, &source.owner, "POST", "", `{"name":"source","path":"/source"}`, 1)
	source.owner.call(t, "PATCH", workspacePath+"/appearance/settings", `{"version":0,"value":{"preset":"preset:matrix"}}`, 200, nil)
	source.owner.call(t, "PATCH", settingsPath, `{"theme":"dark"}`, 200, nil)
	if disabled {
		disable(&source.owner)
	}
	var file json.RawMessage
	const password = "archive-fixture"
	source.owner.call(t, "POST", backup+"/export", encode(t, map[string]string{"password": password}), 200, &file)
	if bytes.Contains(file, []byte(source.password)) {
		t.Fatal("plaintext credential in backup response")
	}
	source.host.crash(t)

	dir := t.TempDir()
	var h hostProcess
	h.start(t, dir)
	var target device
	target.connect(t, &h, true)
	input := map[string]any{"file": file, "password": password}
	var problem struct {
		Code, Token, JobID string
		Details            []struct{ PluginID, Required, Installed string }
	}
	target.call(t, "POST", backup+"/preview", encode(t, input), 409, &problem)
	if problem.Code != "BACKUP_PLUGIN_DEPENDENCY_UNAVAILABLE" {
		t.Fatalf("missing plugin: %s", problem.Code)
	}
	if len(problem.Details) == 0 || problem.Token != "" || problem.JobID != "" {
		t.Fatal("missing plugin details or unexpected preview identifiers")
	}
	for _, item := range problem.Details {
		if item.PluginID == "" || item.Required == "" || item.Installed != "" {
			t.Fatal("missing required plugin identity")
		}
	}
	var repo catalog.Repository
	target.call(t, "POST", marketBase+"/repositories", encode(t, map[string]string{"url": packageRepository(t)}), 201, &repo)
	installPackage(t, &target, repo.ID, workspace)
	installPackage(t, &target, repo.ID, fileManagerID)
	target.call(t, "POST", credentialsPath, `{"credential":{"type":"password","name":"target","username":"fixture","password":"replace-me"}}`, 201, nil)
	key, err := os.ReadFile(filepath.Join(dir, "backend.key"))
	must(t, err)
	fileFavorites(t, &target, "POST", "", `{"name":"target","path":"/target"}`, 1)
	var raw json.RawMessage
	target.call(t, "POST", backup+"/preview", encode(t, input), 200, &raw)
	var preview struct {
		Token, JobID string
		Tables       []struct {
			PluginID, Table string
			Rows            int
		}
	}
	must(t, json.Unmarshal(raw, &preview))
	if preview.Token == "" || preview.JobID == "" || bytes.Contains(raw, []byte(source.password)) || bytes.Contains(raw, []byte(source.credentialID)) {
		t.Fatal("unsafe or incomplete preview")
	}
	// Other installed dependencies can contribute their own backup data.
	tables := map[[2]string]bool{}
	for _, item := range preview.Tables {
		tables[[2]string{item.PluginID, item.Table}] = true
	}
	if !tables[[2]string{"@nexus-terminal/settings", "preferences"}] || !tables[[2]string{"@nexus-terminal/settings", "storage"}] {
		t.Fatal("missing preferences in backup preview")
	}
	for _, id := range []string{workspace, fileManagerID, "@nexus-terminal/connections", "@nexus-terminal/credentials"} {
		if !tables[[2]string{id, "storage"}] {
			t.Fatalf("missing %s storage in backup preview", id)
		}
	}
	if disabled {
		disable(&target)
		stale := map[string]any{"file": file, "password": password, "token": preview.Token}
		var conflict struct{ Code string }
		target.call(t, "POST", backup+"/restore", encode(t, stale), 409, &conflict)
		if conflict.Code != "BACKUP_RESTORE_PLAN_CHANGED" {
			t.Fatalf("unexpected stale preview error %s", conflict.Code)
		}
		var prefs preferences
		target.call(t, "GET", settingsPath, "", 200, &prefs)
		if prefs.Preferences["theme"] == "dark" {
			t.Fatal("stale preview changed settings")
		}
		token, id := preview.Token, preview.JobID
		target.call(t, "POST", backup+"/preview", encode(t, input), 200, &preview)
		if preview.Token == "" || preview.Token == token || preview.JobID == "" || preview.JobID == id {
			t.Fatal("expected fresh preview identifiers")
		}
	}
	confirmPluginRestore(t, &target, input, preview.Token, preview.JobID)
	after, err := os.ReadFile(filepath.Join(dir, "backend.key"))
	must(t, err)
	if !bytes.Equal(key, after) {
		t.Fatal("local key was overwritten")
	}
	var prefs preferences
	target.call(t, "GET", settingsPath, "", 200, &prefs)
	if prefs.Preferences["theme"] != "dark" {
		t.Fatal("owner preferences were not restored")
	}
	if disabled {
		target.call(t, "GET", credentialsPath, "", 404, nil)
		nativeOperation(t, &target, "PATCH", record, map[string]bool{"enabled": true}, "")
	}
	if got := fileFavorites(t, &target, "GET", "", "", 1); got.ID != favorite.ID {
		t.Fatal("favorites were not replaced")
	}
	var appearance struct{ Settings struct{ Preset string } }
	target.call(t, "GET", workspacePath+"/appearance", "", 200, &appearance)
	if appearance.Settings.Preset != "preset:matrix" {
		t.Fatal("missing workspace appearance")
	}
	var vault struct{ Items []struct{ ID string } }
	target.call(t, "GET", credentialsPath, "", 200, &vault)
	if len(vault.Items) != 1 || vault.Items[0].ID != source.credentialID {
		t.Fatal("vault was not replaced")
	}
	target.call(t, "DELETE", credentialsPath+"/"+source.credentialID, "", 409, &problem)
	if problem.Code != "CREDENTIALS_IN_USE" {
		t.Fatal("missing restored credential references")
	}

	h.crash(t)
	for _, name := range []string{"host.sqlite", "host.sqlite-wal"} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if name == "host.sqlite-wal" && os.IsNotExist(err) {
			continue
		}
		must(t, err)
		if bytes.Contains(data, []byte(source.password)) {
			t.Fatal("plaintext credential on target")
		}
	}
	h.start(t, dir)
	target.connect(t, &h, false)
	test := map[string]any{"connectionId": source.id, "hostKeyFingerprint": source.pin}
	var result struct{ Result struct{ State string } }
	target.call(t, "POST", workspacePath+"/sessions/test", encode(t, test), 200, &result)
	if result.Result.State != "tested" {
		t.Fatal("restored credential was not usable after restart")
	}
	source.expectEvent(t, "authenticated")
	source.expectEvent(t, "released")
}
