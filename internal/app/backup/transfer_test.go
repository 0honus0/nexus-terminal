package backup

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/0honus0/nexus-terminal/internal/app/marketplace"
	"github.com/0honus0/nexus-terminal/internal/platform/version"
	"github.com/0honus0/nexus-terminal/internal/plugin/backend"
	"github.com/0honus0/nexus-terminal/internal/plugin/catalog"
)

type vault struct {
	Revision *int64 `json:"revision"`
	Items    []struct {
		Metadata struct {
			ID            string `json:"id"`
			Type          string `json:"type"`
			Name          string `json:"name"`
			Username      string `json:"username"`
			HasPassphrase *bool  `json:"hasPassphrase"`
			CreatedAt     *int64 `json:"createdAt"`
			UpdatedAt     *int64 `json:"updatedAt"`
		} `json:"metadata"`
		Sealed string `json:"sealed"`
	} `json:"items"`
}

const (
	credentialsID = "@nexus-terminal/credentials"
	connectionsID = "@nexus-terminal/connections"
	filesID       = "@nexus-terminal/file-manager"
	desktopID     = "@nexus-terminal/remote-desktop"
	workspaceID   = "@nexus-terminal/workspace"
)

func fixtureRows(name string, data []byte) []row {
	return documentRows(name, data, fmt.Sprintf(`{"document":{"slot":true,"size":%d}}`, len(data)))
}

func TestPluginArchiveChecks(t *testing.T) {
	s, _ := host(t, func(string, string, any) {})
	create := func(id string, rows ...row) *archive {
		t.Helper()
		a, err := s.capture(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		a.Packages = append(a.Packages, backupPackage{PluginID: id, PluginVersion: version.Host})
		a.Entries = append(a.Entries, entry{id, version.Host, storageTable, rows})
		return a
	}
	check := func(a *archive, want error) {
		t.Helper()
		raw, err := json.Marshal(a)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := parseArchive(raw); err != want {
			t.Fatalf("expected %v, got %v", want, err)
		}
	}
	favorites := row{ID: "favorites", Value: "[]"}
	check(create(filesID, favorites), nil)
	check(create(filesID, favorites, favorites), errInvalid)
	check(create(filesID, row{ID: "preferences", Value: `{"confirmDeletion":false}`}), nil)
	check(create(filesID, row{ID: "future", Value: "{}"}), nil)
	check(create(filesID, row{ID: "bad", Value: "{"}), errInvalid)
	check(create(workspaceID, row{ID: "layouts.compact", Value: `{"newSchema": 3}`}), nil)
	check(create(desktopID, row{ID: "newKey", Value: `true`}), nil)
	for _, id := range []string{"@nexus-terminal/passkey", "@nexus-terminal/oidc", "unknown"} {
		check(create(id, favorites), errMismatch)
	}
	incomplete := create(connectionsID, favorites)
	incomplete.Packages[0].DependsOn = map[string]string{credentialsID: version.Host}
	check(incomplete, errDependency)
	missing := create(filesID, favorites)
	missing.References = nil
	check(missing, errMismatch)
	a := create(filesID, favorites)
	if missing, err := a.checkTarget(marketplace.Inventory{}); err != errDependency || len(missing) != 1 || missing[0] != (targetRequirement{filesID, version.Host, ""}) {
		t.Fatal(err)
	}
	m := catalog.Manifest{Name: filesID, Version: version.Host, Type: "module", Nexus: catalog.Nexus{Kind: "application", Entry: catalog.Entry{Backend: "native/backend.so"}}}
	receiver := marketplace.Inventory{Installed: map[string]catalog.Installed{filesID: {Package: m, Previous: catalog.Previous{Version: version.Host}}}}
	if missing, err := a.checkTarget(receiver); err != nil || len(missing) != 0 {
		t.Fatal(err)
	}
	a.Packages[0].PluginVersion = "9.0.0"
	if missing, err := a.checkTarget(receiver); err != errVersion || len(missing) != 1 || missing[0] != (targetRequirement{filesID, "9.0.0", version.Host}) {
		t.Fatal(err)
	}
	a.Entries[1].Rows[0].Value = strings.Repeat("x", archiveLimit)
	if _, err := encodeArchive(a, "fixture"); err != errTooLarge {
		t.Fatal("oversized export accepted")
	}
}

func TestPluginCommitRollsBack(t *testing.T) {
	events := 0
	s, mux := host(t, func(string, string, any) { events++ })
	var initial snapshot
	call(t, mux, "GET", settingsPath, nil, 200, &initial)
	before := events
	ctx := t.Context()
	_, err := s.DB.Exec(`CREATE TABLE backend_storage(plugin_id TEXT,key TEXT,value BLOB,PRIMARY KEY(plugin_id,key));
 INSERT INTO backend_storage VALUES ('@nexus-terminal/file-manager','favorites','[]');
 CREATE TABLE backend_references(consumer_id TEXT,provider_id TEXT,value BLOB,PRIMARY KEY(consumer_id,provider_id));
 INSERT INTO backend_references VALUES ('@nexus-terminal/connections','@nexus-terminal/credentials','{}');`)
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.capture(ctx)
	if err != nil {
		t.Fatal(err)
	}
	a.settings["theme"] = "dark"
	a.Packages = append(a.Packages, backupPackage{PluginID: credentialsID})
	if err := s.commitArchive(ctx, a); err != errRelationship {
		t.Fatal("allowed orphaned credential references")
	}
	a.Packages = nil
	// Simulate a late constraint failure after clearing the plugin namespace.
	duplicate := backend.StorageRow{ID: "favorites", Value: "[1]"}
	a.Entries = append(a.Entries, entry{PluginID: filesID, Rows: []row{duplicate, duplicate}})
	if err := s.commitArchive(ctx, a); err == nil {
		t.Fatal("unexpected commit")
	}
	var saved snapshot
	call(t, mux, "GET", settingsPath, nil, 200, &saved)
	if !maps.Equal(saved.Preferences, initial.Preferences) || saved.Revision != initial.Revision || events != before {
		t.Fatal("settings or event escaped rollback")
	}
	var raw string
	if err := s.DB.QueryRow("SELECT value FROM backend_storage WHERE plugin_id=? AND key='favorites'", filesID).Scan(&raw); err != nil || raw != "[]" {
		t.Fatal("plugin data lost on rollback")
	}
	if _, err := s.DB.Exec("CREATE TRIGGER unexpected AFTER UPDATE ON preferences BEGIN DELETE FROM backend_storage; END"); err != nil {
		t.Fatal(err)
	}
	if err := s.commitArchive(ctx, a); err != errTrigger {
		t.Fatal("trigger check bypassed")
	}
}

func TestLargeCredentialArchive(t *testing.T) {
	s, _ := host(t, func(string, string, any) {})
	s.Backends = &backend.Service{Directory: t.TempDir()}
	ctx := t.Context()
	if _, err := s.DB.Exec(`CREATE TABLE backend_storage(plugin_id TEXT,key TEXT,value BLOB,PRIMARY KEY(plugin_id,key))`); err != nil {
		t.Fatal(err)
	}
	var items []map[string]any
	var profiles []map[string]any
	// The local vault alone exceeds 16 MiB, but removing its inner
	// ciphertext encoding leaves room for the connection catalog too.
	for i := range 590 {
		id := fmt.Sprintf("cccccccc-1111-4444-8888-%012d", i)
		secret := fmt.Sprintf(`{"id":%q,"type":"password","password":%q}`, id, strings.Repeat("x", 16000))
		cipher, err := s.Backends.Seal(credentialsID, secret)
		if err != nil {
			t.Fatal(err)
		}
		items = append(items, map[string]any{"metadata": map[string]any{
			"id": id, "name": "fixture", "username": "fixture", "type": "password",
			"hasPassphrase": false, "createdAt": 100, "updatedAt": 101,
		}, "sealed": cipher})
		for j := range 2 {
			profiles = append(profiles, map[string]any{
				"id": fmt.Sprintf("aaaaaaaa-1111-4444-8888-%012d", 2*i+j), "credentialId": id,
				"name": "fixture", "host": "test.invalid", "type": "ssh", "port": 22,
				"username": "", "domain": "", "tags": []string{}, "notes": strings.Repeat("界", 500), "createdAt": 100, "updatedAt": 101,
			})
		}
	}
	pack := func(name string, v any) []row {
		t.Helper()
		data, err := json.Marshal(v)
		if err != nil || len(data) <= 1<<20 {
			t.Fatal("expected large document")
		}
		return fixtureRows(name, data)
	}
	creds := pack("vault", map[string]any{"items": items, "revision": 1})
	conns := pack("catalog", map[string]any{"connections": profiles, "revision": 2, "tags": []any{}, "targetPins": map[string]string{}, "jumpPins": map[string]string{}})
	a, err := s.capture(ctx)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var capturedBytes int
	for _, p := range []struct {
		id, key string
		rows    []row
	}{{credentialsID, "vault", creds}, {connectionsID, "catalog", conns}} {
		leftover := row{ID: p.key + ".false.0", Value: `"uncommitted"`}
		if err := backend.ReplaceStorage(ctx, tx, p.id, append(p.rows, leftover)); err != nil {
			t.Fatal(err)
		}
		e := entry{p.id, version.Host, storageTable, []row{}}
		if err := e.captureRows(ctx, tx, &capturedBytes); err != nil {
			t.Fatalf("snapshot failed: %v", err)
		}
		if slices.Contains(e.Rows, leftover) != (p.id == connectionsID) {
			t.Fatal("only vault ciphertext from the inactive slot should be excluded")
		}
		if p.id == credentialsID {
			if capturedBytes <= archiveLimit {
				t.Fatal("fixture did not cross the archive limit before vault conversion")
			}
			if err := s.transferVault(&e, true); err != nil {
				t.Fatal(err)
			}
		}
		a.Packages = append(a.Packages, backupPackage{PluginID: p.id, PluginVersion: version.Host})
		a.Entries = append(a.Entries, e)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	archiveFile, err := encodeArchive(a, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	imported, err := decodeArchive(archiveFile, "fixture")
	if err != nil || len(imported.Entries[2].Rows) != len(conns)+1 {
		t.Fatalf("snapshot roundtrip failed: %v", err)
	}
	receiver := &Service{Backends: &backend.Service{Directory: t.TempDir()}}
	e := &imported.Entries[1]
	if err := receiver.transferVault(e, false); err != nil {
		t.Fatal(err)
	}
	raw, _, err := readDocument(e)
	var result vault
	if err != nil || json.Unmarshal(raw, &result) != nil || len(result.Items) != len(items) {
		t.Fatal("restored vault invalid")
	}
	for _, item := range result.Items {
		meta := item.Metadata
		if meta.CreatedAt == nil || *meta.CreatedAt != 100 || meta.UpdatedAt == nil || *meta.UpdatedAt != 101 || meta.HasPassphrase == nil || *meta.HasPassphrase {
			t.Fatal("credential metadata changed during transfer")
		}
		if _, err := s.Backends.Open(credentialsID, item.Sealed); err == nil {
			t.Fatal("source key accepted")
		}
		value, err := receiver.Backends.Open(credentialsID, item.Sealed)
		if err != nil || !strings.Contains(value, item.Metadata.ID) {
			t.Fatal("target key failed")
		}
	}
}

func TestDocumentArchiveValidation(t *testing.T) {
	rows := fixtureRows("vault", []byte(`{"revision":0,"items":[]}`))
	for _, bad := range [][]row{
		rows[:1], rows[1:], {rows[0], rows[1], rows[1]},
		{rows[0], {ID: "vault.false.0", Value: rows[1].Value}},
		{rows[0], {ID: "vault.true.0", Value: `"AA=="`}},
		{{ID: "vault", Value: `{"document":{"size":1}}`}, rows[1]},
	} {
		if _, _, err := readDocument(&entry{PluginID: credentialsID, Rows: bad}); err == nil {
			t.Fatal("accepted missing, duplicated or corrupt chunks")
		}
	}
	// Row count alone does not determine the size of a portable archive.
	e := entry{PluginID: desktopID}
	for i := range 16385 {
		e.Rows = append(e.Rows, row{ID: fmt.Sprintf("rdp.%064x", i), Value: `"` + strings.Repeat("AB:", 31) + `AB"`})
	}
	if err := validateStorage(e.Rows); err != nil {
		t.Fatal(err)
	}
}

func TestRestoreEmptyConnections(t *testing.T) {
	s, _ := host(t, func(string, string, any) {})
	ctx := t.Context()
	if _, err := s.DB.Exec(`CREATE TABLE backend_storage(plugin_id TEXT,key TEXT,value BLOB,PRIMARY KEY(plugin_id,key));
 CREATE TABLE backend_references(consumer_id TEXT,provider_id TEXT,value BLOB,PRIMARY KEY(consumer_id,provider_id));
 INSERT INTO backend_references VALUES (?,?,'{}'),('@test/consumer','@test/provider','{}')`, connectionsID, credentialsID); err != nil {
		t.Fatal(err)
	}
	a, err := s.capture(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{credentialsID, connectionsID} {
		a.Packages = append(a.Packages, backupPackage{PluginID: id, PluginVersion: version.Host})
		a.Entries = append(a.Entries, entry{id, version.Host, storageTable, []row{}})
	}
	if err := a.validate(); err != nil {
		t.Fatal(err)
	}
	if err := s.commitArchive(ctx, a); err != nil {
		t.Fatal(err)
	}
	var count int
	var consumer, provider string
	if err := s.DB.QueryRow("SELECT COUNT(*),consumer_id,provider_id FROM backend_references").Scan(&count, &consumer, &provider); err != nil || count != 1 || consumer != "@test/consumer" || provider != "@test/provider" {
		t.Fatalf("unexpected remaining references %d %s %s %v", count, consumer, provider, err)
	}
}

func TestOpaqueReferenceSnapshot(t *testing.T) {
	s, _ := host(t, func(string, string, any) {})
	ctx := t.Context()
	// json.RawMessage embedded in an outer JSON object would strip spaces
	// and expand the angle brackets past the 1 MiB reference limit.
	original := `{ "future": [ "` + strings.Repeat("<", 180000) + `" ] }`
	_, err := s.DB.Exec(`CREATE TABLE backend_storage(plugin_id TEXT,key TEXT,value BLOB,PRIMARY KEY(plugin_id,key));
 CREATE TABLE backend_references(consumer_id TEXT,provider_id TEXT,value BLOB,PRIMARY KEY(consumer_id,provider_id));
 INSERT INTO backend_references VALUES (?,?,?),('@other/consumer','@other/provider','{}')`, connectionsID, credentialsID, original)
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.capture(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{connectionsID, credentialsID} {
		a.Packages = append(a.Packages, backupPackage{PluginID: id, PluginVersion: version.Host})
		a.Entries = append(a.Entries, entry{id, version.Host, storageTable, []row{}})
	}
	a.Packages[0].DependsOn = map[string]string{credentialsID: version.Host}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var size int
	if err := a.captureReferences(ctx, tx, &size); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if len(a.References) != 1 || size == 0 {
		t.Fatal(a.References)
	}
	file, err := encodeArchive(a, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	a, err = decodeArchive(file, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec("DELETE FROM backend_references WHERE consumer_id=?", connectionsID); err != nil {
		t.Fatal(err)
	}
	if err := s.commitArchive(ctx, a); err != nil {
		t.Fatal(err)
	}
	var raw string
	if err := s.DB.QueryRow("SELECT value FROM backend_references WHERE consumer_id=?", connectionsID).Scan(&raw); err != nil || raw != original {
		t.Fatal("opaque reference changed during transfer", err)
	}
	a.References = append(a.References, a.References[0])
	if a.validate() != errRelationship {
		t.Fatal("duplicate pair accepted")
	}
	a.References = a.References[:1]
	a.References[0].Provider = filesID
	if a.validate() != errRelationship {
		t.Fatal("out of scope provider accepted")
	}
	a.References[0].Provider = credentialsID
	a.Packages[0].DependsOn = nil
	if a.validate() != errRelationship {
		t.Fatal("undeclared reference accepted")
	}
}

func TestVaultPreviewEnvelope(t *testing.T) {
	s, _ := host(t, func(string, string, any) {})
	a, err := s.capture(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	a.Packages = []backupPackage{{PluginID: credentialsID, PluginVersion: version.Host}}
	a.Entries = append(a.Entries, entry{credentialsID, version.Host, storageTable, nil})
	check := func(name string, rows []row, want error) {
		t.Helper()
		a.Entries[1].Rows = rows
		raw, err := json.Marshal(a)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := parseArchive(raw); err != want {
			t.Errorf("%s: got %v, want %v", name, err, want)
		}
	}
	extra := row{ID: "vault.settings", Value: `{"mode":"other"}`}
	valid := fixtureRows("vault", []byte(`{"revision":7,"items":[{"sealed":"{\"future\":1}"}]}`))
	check("independent keys only", []row{extra}, nil)
	check("unknown secret shape", append(valid, extra), nil)
	check("missing index", valid[1:], errInvalid)
	check("missing chunk", valid[:1], errInvalid)
	check("retired slot", append(valid, row{ID: "vault.false.0", Value: valid[1].Value}), errInvalid)
	check("trailing block", append(valid, row{ID: "vault.true.1", Value: valid[1].Value}), errInvalid)
	for _, invalid := range []string{
		`{}`, `{"items":null}`, `{"items":[{}]}`, `{"items":[{"sealed":null}]}`,
		`{"items":[{"sealed":"ciphertext"}]}`, `{"items":[{"sealed":"{"}]}`,
	} {
		check(invalid, fixtureRows("vault", []byte(invalid)), errInvalid)
	}
}

func TestVaultCaptureAndIndependentKeys(t *testing.T) {
	s, _ := host(t, func(string, string, any) {})
	ctx := t.Context()
	s.Backends = &backend.Service{Directory: t.TempDir()}
	if _, err := s.DB.Exec(`CREATE TABLE backend_storage(plugin_id TEXT,key TEXT,value BLOB,PRIMARY KEY(plugin_id,key))`); err != nil {
		t.Fatal(err)
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	extra := row{ID: "vault.options", Value: `{ "layout": "opaque" }`}
	staged := row{ID: "vault.true.0", Value: `"staged"`}
	capture := func(rows []row) entry {
		t.Helper()
		if err := backend.ReplaceStorage(ctx, tx, credentialsID, rows); err != nil {
			t.Fatal(err)
		}
		e := entry{PluginID: credentialsID, Rows: []row{}}
		var size int
		if err := e.captureRows(ctx, tx, &size); err != nil {
			t.Fatal(err)
		}
		if err := s.transferVault(&e, true); err != nil {
			t.Fatal(err)
		}
		return e
	}
	if got := capture([]row{staged, extra}); !slices.Equal(got.Rows, []row{extra}) {
		t.Fatal("an unpublished first generation must leave only independent keys")
	}
	const secret = `{"future":1}`
	local, err := s.Backends.Seal(credentialsID, secret)
	if err != nil {
		t.Fatal(err)
	}
	rows := fixtureRows("vault", []byte(fmt.Sprintf(`{"items":[{"sealed":%q,"opaque":42}],"revision":2}`, local)))
	const future = `{"counter":9007199254740993,"modes":["<dark>",null]}`
	rows[0].Value = strings.Replace(rows[0].Value, "true", "false", 1)
	rows[0].Value = strings.Replace(rows[0].Value, "{", `{"future":`+future+",", 1)
	rows[1].ID = "vault.false.0"
	e := capture(append(rows, staged, extra))
	if len(e.Rows) != 3 || !slices.Contains(e.Rows, extra) || slices.Contains(e.Rows, staged) {
		t.Fatal("capture failed to preserve independent keys and isolate the active slot")
	}
	checkIndex := func() {
		t.Helper()
		var index map[string]json.RawMessage
		if json.Unmarshal([]byte(e.Rows[0].Value), &index) != nil || string(index["future"]) != future {
			t.Fatal("vault index metadata changed during transfer")
		}
	}
	checkIndex()
	target := &Service{Backends: &backend.Service{Directory: t.TempDir()}}
	if err := target.transferVault(&e, false); err != nil {
		t.Fatal(err)
	}
	checkIndex()
	doc, err := readVault(&e, true)
	if err != nil || doc == nil || len(doc.values) != 1 || string(doc.items[0]["opaque"]) != "42" || !slices.Contains(e.Rows, extra) {
		t.Fatal("transfer lost independent data", err)
	}
	if got, err := target.Backends.Open(credentialsID, doc.values[0]); err != nil || got != secret {
		t.Fatal("target failed to open transferred item", err)
	}
}
