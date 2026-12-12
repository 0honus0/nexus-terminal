package preferences

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/0honus0/nexus-terminal/internal/backend"
	"github.com/0honus0/nexus-terminal/internal/catalog"
	"github.com/0honus0/nexus-terminal/internal/market"
	"github.com/0honus0/nexus-terminal/internal/version"
)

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
	check(create(filesID, row{ID: "unregistered", Value: "{}"}), errInvalid)
	for _, id := range []string{"@nexus-terminal/passkey", "@nexus-terminal/oidc", "unknown"} {
		check(create(id, favorites), errMismatch)
	}
	check(create(connectionsID, documentRows("catalog", []byte(`{"revision":1,"connections":[],"tags":[],"targetPins":{},"jumpPins":{}}`))...), errRelationship)
	doc := []byte(`{"commands":[],"themes":[],"preferences":{}}`)
	idx := row{ID: "catalog", Value: fmt.Sprintf(`{"document":{"size":%d,"slot":true}}`, len(doc))}
	chunk := row{ID: "catalog.true.0", Value: fmt.Sprintf("%q", base64.StdEncoding.EncodeToString(doc))}
	check(create(workspaceID, idx), errInvalid)
	check(create(workspaceID, idx, chunk), nil)
	check(create(workspaceID, idx, chunk, row{ID: "catalog.false.0", Value: chunk.Value}), errInvalid)
	a := create(filesID, favorites)
	if err := a.checkTarget(market.Inventory{}); err != errDependency {
		t.Fatal(err)
	}
	m := catalog.Manifest{Name: filesID, Version: version.Host, Type: "module", Nexus: catalog.Nexus{Kind: "application", Entry: catalog.Entry{Backend: "native/backend.so"}}}
	receiver := market.Inventory{Installed: map[string]catalog.Installed{filesID: {Package: m, Previous: catalog.Previous{Version: version.Host}}}}
	if err := a.checkTarget(receiver); err != nil {
		t.Fatal(err)
	}
	a.Packages[0].PluginVersion = "9.0.0"
	if err := a.checkTarget(receiver); err != errVersion {
		t.Fatal(err)
	}
	a.Entries[1].Rows[0].Value = strings.Repeat("x", archiveLimit)
	if _, err := encodeArchive(a, "fixture"); err != errTooLarge {
		t.Fatal("oversized export accepted")
	}
}

func TestPluginCommitRollsBack(t *testing.T) {
	events := 0
	s, _ := host(t, func(string, string, any) { events++ })
	before := events
	ctx := t.Context()
	_, err := s.DB.Exec(`CREATE TABLE backend_storage(plugin_id TEXT,key TEXT,value BLOB,PRIMARY KEY(plugin_id,key));
 INSERT INTO backend_storage VALUES ('@nexus-terminal/file-manager','favorites','[]');
 CREATE TABLE backend_references(consumer_id TEXT,provider_id TEXT,value BLOB);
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
	saved, err := s.read(ctx)
	if err != nil || !maps.Equal(saved.Preferences, defaults) || saved.Revision != 0 || events != before {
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
				"notes": strings.Repeat("界", 500), "createdAt": 100, "updatedAt": 101,
			})
		}
	}
	pack := func(name string, v any) []row {
		t.Helper()
		data, err := json.Marshal(v)
		if err != nil || len(data) <= 1<<20 {
			t.Fatal("expected large document")
		}
		return documentRows(name, data)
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
		if err := e.captureRows(ctx, tx, &capturedBytes); err != nil || len(e.Rows) != len(p.rows) {
			t.Fatalf("uncommitted rows in backup: %v", err)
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
	if err != nil || len(imported.references.Targets) != len(items) {
		t.Fatalf("reference reconstruction failed: %v", err)
	}
	receiver := &Service{Backends: &backend.Service{Directory: t.TempDir()}}
	e := &imported.Entries[1]
	if err := receiver.transferVault(e, false); err != nil {
		t.Fatal(err)
	}
	raw, err := readDocument(e)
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
	rows := documentRows("vault", []byte(`{"revision":0,"items":[]}`))
	for _, bad := range [][]row{
		rows[:1], rows[1:], {rows[0], rows[1], rows[1]},
		{rows[0], {ID: "vault.false.0", Value: rows[1].Value}},
		{rows[0], {ID: "vault.true.0", Value: `"AA=="`}},
		{{ID: "vault", Value: `{"document":{"size":1}}`}, rows[1]},
	} {
		if _, err := readDocument(&entry{PluginID: credentialsID, Rows: bad}); err == nil {
			t.Fatal("accepted missing, duplicated or corrupt chunks")
		}
	}
	// Row count alone does not determine the size of a portable archive.
	e := entry{PluginID: desktopID}
	for i := range 16385 {
		e.Rows = append(e.Rows, row{ID: fmt.Sprintf("rdp.%064x", i), Value: `"` + strings.Repeat("AB:", 31) + `AB"`})
	}
	if err := new(archive).validateStorage(&e, nil); err != nil {
		t.Fatal(err)
	}
}

func TestArchiveRequiredFields(t *testing.T) {
	const id = "aaaaaaaa-1111-4444-8888-000000000001"
	for _, plugin := range []string{connectionsID, credentialsID} {
		t.Run(plugin, func(t *testing.T) {
			meta := map[string]any{"id": id, "name": "fixture", "createdAt": 0, "updatedAt": 0}
			doc := map[string]any{"revision": 0}
			name := "catalog"
			if plugin == credentialsID {
				name = "vault"
				meta["type"], meta["username"], meta["hasPassphrase"] = "password", "fixture", false
				secret := fmt.Sprintf(`{"id":%q,"type":"password","password":"fixture"}`, id)
				doc["items"] = []any{map[string]any{"metadata": meta, "sealed": secret}}
			} else {
				meta["type"], meta["host"], meta["port"] = "vnc", "test.invalid", 5900
				doc["connections"], doc["tags"] = []any{meta}, []any{}
				doc["targetPins"], doc["jumpPins"] = map[string]string{}, map[string]string{}
			}
			check := func(field string, want error) {
				t.Helper()
				raw, err := json.Marshal(doc)
				if err != nil {
					t.Fatal(err)
				}
				e := entry{PluginID: plugin, Rows: documentRows(name, raw)}
				if err := new(archive).validateStorage(&e, map[string]string{}); err != want {
					t.Fatalf("%s: expected %v, got %v", field, want, err)
				}
			}
			check("zero values", nil)
			for _, field := range []string{"revision", "createdAt", "updatedAt", "hasPassphrase"} {
				fields := meta
				if field == "revision" {
					fields = doc
				}
				saved, ok := fields[field]
				if !ok {
					continue
				}
				delete(fields, field)
				check("missing "+field, errInvalid)
				fields[field] = nil
				check("null "+field, errInvalid)
				fields[field] = saved
			}
		})
	}
}

func TestDesktopCredentialRestore(t *testing.T) {
	s, _ := host(t, func(string, string, any) {})
	ctx := t.Context()
	if _, err := s.DB.Exec(`CREATE TABLE backend_storage(plugin_id TEXT,key TEXT,value BLOB,PRIMARY KEY(plugin_id,key));
        CREATE TABLE backend_references(consumer_id TEXT,provider_id TEXT,value BLOB)`); err != nil {
		t.Fatal(err)
	}
	const id = "cccccccc-1111-4444-8888-000000000001"
	for _, kind := range []string{"rdp", "vnc"} {
		t.Run(kind, func(t *testing.T) {
			a, err := s.capture(ctx)
			if err != nil {
				t.Fatal(err)
			}
			catalog := fmt.Sprintf(`{"revision":1,"connections":[
                {"id":"aaaaaaaa-1111-4444-8888-000000000001","name":"desktop","host":"test.invalid","type":%q,"port":1234,"credentialId":%q,"createdAt":100,"updatedAt":101},
                {"id":"aaaaaaaa-1111-4444-8888-000000000002","name":"guest","host":"test.invalid","type":"vnc","port":5900,"createdAt":0,"updatedAt":0}
            ],"tags":[],"targetPins":{},"jumpPins":{}}`, kind, id)
			a.Packages = []backupPackage{
				{PluginID: connectionsID, PluginVersion: version.Host},
				{PluginID: credentialsID, PluginVersion: version.Host},
			}
			a.Entries = append(a.Entries,
				entry{connectionsID, version.Host, storageTable, documentRows("catalog", []byte(catalog))},
				entry{credentialsID, version.Host, storageTable, nil})
			vaultRows := func(typ string) []row {
				secret := fmt.Sprintf(`{"id":%q,"type":%q,%q:"fixture"}`, id, typ, typ)
				raw := fmt.Sprintf(`{"revision":1,"items":[{"metadata":{"id":%q,"name":"fixture","username":"fixture","type":%q,"createdAt":0,"updatedAt":0,"hasPassphrase":false},"sealed":%q}]}`, id, typ, secret)
				return documentRows("vault", []byte(raw))
			}
			a.Entries[2].Rows = vaultRows("privateKey")
			if err := a.validate(); err != errRelationship {
				t.Fatalf("expected private key rejection, got %v", err)
			}
			a.Entries[2].Rows = vaultRows("password")
			if err := a.validate(); err != nil {
				t.Fatal(err)
			}
			s.Backends = &backend.Service{Directory: t.TempDir()}
			if err := s.transferVault(&a.Entries[2], false); err != nil {
				t.Fatal(err)
			}
			if err := s.commitArchive(ctx, a); err != nil {
				t.Fatal(err)
			}
			var raw []byte
			if err := s.DB.QueryRow("SELECT value FROM backend_references WHERE consumer_id=? AND provider_id=?", connectionsID, credentialsID).Scan(&raw); err != nil {
				t.Fatal(err)
			}
			var refs map[string][]string
			if json.Unmarshal(raw, &refs) != nil || !slices.Equal(refs["desktops"], []string{id}) ||
				refs["targets"] == nil || len(refs["targets"]) != 0 ||
				refs["proxies"] == nil || len(refs["proxies"]) != 0 {
				t.Fatalf("incorrect desktop references %s", raw)
			}
		})
	}
}
