package backup

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/0honus0/nexus-terminal/backend/internal/infra/httpserver"
	"github.com/0honus0/nexus-terminal/backend/internal/infra/httpserver/api"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/registry/api"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/store"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/store/api"
	"github.com/0honus0/nexus-terminal/backend/internal/system/version"
)

const (
	credentialsID = "@example/vault"
	connectionsID = "@example/records"
	filesID       = "@example/files"
	desktopID     = "@example/client"
	workspaceID   = "@example/app"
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
		if _, err := s.parseArchive(raw); err != want {
			t.Fatalf("expected %v, got %v", want, err)
		}
	}
	favorites := row{ID: "favorites", Value: "[]"}
	check(create(filesID, favorites), nil)
	check(create(filesID, favorites, favorites), errInvalid)
	secret := row{ID: "favorites", Value: `"protected"`, Secret: true}
	check(create(filesID, favorites, secret), nil)
	check(create(filesID, secret, secret), errInvalid)
	// encoding/json would otherwise convert a damaged secret to U+FFFD.
	raw, err := json.Marshal(create(filesID, secret))
	if err != nil {
		t.Fatal(err)
	}
	raw = bytes.Replace(raw, []byte("protected"), []byte{0xff}, 1)
	if _, err := s.parseArchive(raw); err != errInvalid {
		t.Fatal("invalid UTF-8 was silently changed")
	}
	for _, bad := range []row{
		{ID: "", Value: `"text"`, Secret: true},
		{ID: "key", Value: `null`, Secret: true},
		{ID: "key", Value: `{}`, Secret: true},
		{ID: "key", Value: `"unterminated`, Secret: true},
		{ID: "key", Value: `"` + strings.Repeat("x", 1<<20) + `"`, Secret: true},
	} {
		check(create(credentialsID, bad), errInvalid)
	}
	obsolete := create(credentialsID, favorites)
	obsolete.Entries[1].Table.Version--
	check(obsolete, errMismatch)
	for _, version := range []string{"", "v1.0.0", "9007199254740992.0.0", "0.9007199254740992.0"} {
		bad := create(filesID, favorites)
		bad.Packages[0].PluginVersion, bad.Entries[1].PluginVersion = version, version
		check(bad, errMismatch)
	}
	check(create(filesID, row{ID: "preferences", Value: `{"confirmDeletion":false}`}), nil)
	check(create(filesID, row{ID: "future", Value: "{}"}), nil)
	check(create(filesID, row{ID: "bad", Value: "{"}), errInvalid)
	check(create(workspaceID, row{ID: "layouts.compact", Value: `{"newSchema": 3}`}), nil)
	check(create(desktopID, row{ID: "newKey", Value: `true`}), nil)
	check(create("@other/new", favorites), nil)
	// A document and private records can have the same owner.
	check(create("@nexus-terminal/settings", favorites), nil)
	for _, id := range []string{"invalid/name", ""} {
		check(create(id, favorites), errMismatch)
	}
	incomplete := create(connectionsID, favorites)
	incomplete.Packages[0].DependsOn = map[string]string{credentialsID: version.Host}
	check(incomplete, nil)
	if _, err := incomplete.checkTarget(registryapi.Inventory{Owners: map[string]registryapi.DataOwner{
		connectionsID: {Version: version.Host, HasStorage: true, DependsOn: incomplete.Packages[0].DependsOn}, credentialsID: {Version: version.Host, HasStorage: true},
	}}); err != errDependency {
		t.Fatal("missing native dependency accepted", err)
	}
	missing := create(filesID, favorites)
	missing.References = nil
	check(missing, errMismatch)
	a := create(filesID, favorites)
	if missing, err := a.checkTarget(registryapi.Inventory{}); err != errDependency || len(missing) != 1 || missing[0] != (targetRequirement{filesID, version.Host, ""}) {
		t.Fatal(err)
	}
	receiver := registryapi.Inventory{Owners: map[string]registryapi.DataOwner{filesID: {Version: version.Host, HasStorage: true}}}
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

// Use only storage and reference operations when preparing a fixture. Neither
// the tests nor the backup service should depend on the SQLite layout.
func inTransaction(t *testing.T, s *Service, action func(*sql.Tx)) {
	t.Helper()
	tx, err := s.app.Host.DB.SQL().BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	action(tx)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func setRows(t *testing.T, s *Service, id string, rows []row) {
	t.Helper()
	inTransaction(t, s, func(tx *sql.Tx) {
		if err := s.app.Host.Snapshot.ReplaceStorage(t.Context(), tx, id, rows); err != nil {
			t.Fatal(err)
		}
	})
}

func storageRows(t *testing.T, s *Service, id string) []row {
	t.Helper()
	rows := []row{}
	inTransaction(t, s, func(tx *sql.Tx) {
		err := s.app.Host.Snapshot.WalkStorage(t.Context(), tx, id, func(r row) error {
			rows = append(rows, r)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	})
	return rows
}

func setReference(t *testing.T, s *Service, tx *sql.Tx, consumer, provider, value string) {
	t.Helper()
	if err := s.app.Host.Snapshot.RestoreReference(t.Context(), tx, consumer, provider, json.RawMessage(value)); err != nil {
		t.Fatal(err)
	}
}

func references(t *testing.T, s *Service) []reference {
	t.Helper()
	var result []reference
	inTransaction(t, s, func(tx *sql.Tx) {
		err := s.app.Host.Snapshot.WalkReferences(t.Context(), tx, func(consumer, provider string, value json.RawMessage) error {
			result = append(result, reference{consumer, provider, string(value)})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	})
	return result
}

func TestPluginCommitRollsBack(t *testing.T) {
	events := 0
	s, mux := host(t, func(string, string, any) { events++ })
	call(t, mux, "PATCH", settingsPath, map[string]any{"theme": "dark"}, 200, nil)
	ctx := t.Context()
	original := row{ID: "original", Value: "true"}
	setRows(t, s, filesID, []row{original})
	a, err := s.capture(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var initial snapshot
	call(t, mux, "PATCH", settingsPath, map[string]any{"theme": "light"}, 200, &initial)
	before := events
	a.Packages = []backupPackage{{PluginID: credentialsID}}
	inTransaction(t, s, func(tx *sql.Tx) {
		if err := s.checkDatabase(ctx, tx, a); err != nil {
			t.Fatal(err)
		}
	})
	inTransaction(t, s, func(tx *sql.Tx) { setReference(t, s, tx, connectionsID, credentialsID, "{}") })
	if err := s.commitArchive(ctx, a); err != errRelationship {
		t.Fatalf("missed a new out-of-scope reference: %v", err)
	}
	a.Packages = []backupPackage{{PluginID: filesID}}
	duplicate := row{ID: "new", Value: "[1]"}
	a.Entries = append(a.Entries, entry{PluginID: filesID, Rows: []row{duplicate, duplicate}})
	if err := s.commitArchive(ctx, a); err == nil {
		t.Fatal("unexpected commit")
	}
	// Fail after namespace replacement, during the reference write.
	a.Entries[1].Rows = []row{duplicate}
	a.Packages = append(a.Packages, backupPackage{PluginID: credentialsID}, backupPackage{PluginID: connectionsID})
	a.References = []reference{{Consumer: connectionsID, Provider: credentialsID, Value: "null"}}
	if err := s.commitArchive(ctx, a); !errors.Is(err, store.ErrInvalidReferences) {
		t.Fatalf("reference failure: %v", err)
	}
	var saved snapshot
	call(t, mux, "GET", settingsPath, nil, 200, &saved)
	if !maps.Equal(saved.Preferences, initial.Preferences) || saved.Revision != initial.Revision || events != before {
		t.Fatal("settings or event escaped rollback")
	}
	if !slices.Equal(storageRows(t, s, filesID), []row{original}) {
		t.Fatal("plugin data lost on rollback")
	}
	if !slices.Equal(references(t, s), []reference{{connectionsID, credentialsID, "{}"}}) {
		t.Fatal("references lost on rollback")
	}
}

func TestOpaqueStorageAcrossInstallations(t *testing.T) {
	source, _ := host(t, func(string, string, any) {})
	target, _ := host(t, func(string, string, any) {})
	ctx := t.Context()
	// Private keys and JSON need not follow any particular document, index,
	// metadata, or serialization convention. Equal names are legal across the
	// regular and encrypted namespaces.
	const private = "{ \"future\": [9007199254740993, \"<dark>\", null], \"type\": 2 }"
	material := "ephemeral-fixture-material"
	var rows []row
	for i := range 590 {
		rows = append(rows, row{ID: fmt.Sprintf("item-%d", i), Value: fmt.Sprintf("%q", strings.Repeat("x", 16000)), Secret: true})
	}
	setRows(t, source, credentialsID, rows)
	// Only the current secret should cross hosts, including when the
	// plugin replaces and then removes another key before the snapshot.
	retired := "retired-fixture-material"
	for _, op := range []struct {
		id    string
		value *string
	}{{"retired", &retired}, {"opaque", &retired}, {"retired", nil}, {"opaque", &material}} {
		if err := source.app.Host.Snapshot.(*store.Service).Namespace(credentialsID).Commit(ctx, "opaque", json.RawMessage(private), op.id, op.value); err != nil {
			t.Fatal(err)
		}
	}
	// Adding the second namespace makes the encoded source ciphertext plus
	// the ordinary JSON exceed 16 MiB. Portable values still fit the archive.
	var other []row
	for i := range 5 {
		// HTML escaping inside the encrypted file would push this over 16 MiB.
		other = append(other, row{ID: fmt.Sprintf("other-%d", i), Value: fmt.Sprintf("%q", strings.Repeat("界<&", 197000))})
	}
	setRows(t, source, connectionsID, other)
	setRows(t, target, credentialsID, []row{{ID: "remove-me", Value: "true"}})
	a, err := source.capture(ctx)
	if err != nil {
		t.Fatal(err)
	}
	inTransaction(t, source, func(tx *sql.Tx) {
		var size int
		for _, id := range []string{credentialsID, connectionsID} {
			e := entry{id, version.Host, storageTable, []row{}}
			if err := e.captureRows(ctx, tx, source.app.Host.Snapshot, &size); err != nil {
				t.Fatal(err)
			}
			a.Packages = append(a.Packages, backupPackage{PluginID: id, PluginVersion: version.Host})
			a.Entries = append(a.Entries, e)
		}
		if size <= 13<<20 {
			t.Fatal("expected a large snapshot")
		}
	})
	for _, record := range a.Entries[1].Rows {
		if strings.Contains(record.Value, retired) {
			t.Fatal("snapshot retained a removed secret")
		}
	}
	file, err := encodeArchive(a, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains([]byte(file.Payload), []byte(material)) {
		t.Fatal("unencrypted export")
	}
	imported, err := target.decodeArchive(file, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(target.app.Host.Snapshot.(*store.Service).KeyPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("preview created an installation key: %v", err)
	}
	// Sealing fails after replacement has begun. Earlier writes must roll back.
	keyPath := target.app.Host.Snapshot.(*store.Service).KeyPath
	target.app.Host.Snapshot.(*store.Service).KeyPath = t.TempDir()
	if err := target.commitArchive(ctx, imported); err == nil {
		t.Fatal("restored without a usable target key")
	}
	target.app.Host.Snapshot.(*store.Service).KeyPath = keyPath
	if !slices.Equal(storageRows(t, target, credentialsID), []row{{ID: "remove-me", Value: "true"}}) {
		t.Fatal("failed sealing changed target data")
	}
	if err := target.commitArchive(ctx, imported); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{credentialsID, connectionsID} {
		want, got := storageRows(t, source, id), storageRows(t, target, id)
		if !slices.Equal(want, got) {
			t.Fatalf("changed storage rows for %s", id)
		}
	}
	got, err := target.app.Host.Snapshot.(*store.Service).Namespace(credentialsID).Secret(ctx, "opaque")
	if err != nil || got == nil || *got != material {
		t.Fatal("restored secret was unusable")
	}
	saved, err := target.app.Host.Snapshot.(*store.Service).Namespace(credentialsID).Get(ctx, "opaque")
	if err != nil || string(saved) != private {
		t.Fatal("restored JSON changed")
	}
	sourceKey, err := os.ReadFile(source.app.Host.Snapshot.(*store.Service).KeyPath)
	if err != nil {
		t.Fatal(err)
	}
	targetKey, err := os.ReadFile(target.app.Host.Snapshot.(*store.Service).KeyPath)
	if err != nil || bytes.Equal(sourceKey, targetKey) {
		t.Fatal("installation keys not independent")
	}
	wrong := store.Service{KeyPath: source.app.Host.Snapshot.(*store.Service).KeyPath}
	inTransaction(t, target, func(tx *sql.Tx) {
		if err := wrong.WalkStorage(ctx, tx, credentialsID, func(row) error { return nil }); err == nil {
			t.Fatal("source key accepted on the target")
		}
	})
}

func TestStorageBudgets(t *testing.T) {
	s, _ := host(t, func(string, string, any) {})
	setRows(t, s, filesID, []row{{ID: "sample", Value: "true"}})
	inTransaction(t, s, func(tx *sql.Tx) {
		e := entry{PluginID: filesID}
		total := captureLimit
		if err := e.captureRows(t.Context(), tx, s.app.Host.Snapshot, &total); err != errTooLarge || len(e.Rows) != 0 {
			t.Fatal("oversized snapshot buffered")
		}
	})
	// Row count alone does not determine the size of a portable archive.
	e := entry{PluginID: desktopID}
	for i := range 16385 {
		e.Rows = append(e.Rows, row{ID: fmt.Sprintf("rdp.%064x", i), Value: `"` + strings.Repeat("AB:", 31) + `AB"`})
	}
	if err := validateStorage(s.app.Host.Snapshot, e.Rows); err != nil {
		t.Fatal(err)
	}
}

func TestRestoreEmptyConnections(t *testing.T) {
	s, _ := host(t, func(string, string, any) {})
	ctx := t.Context()
	inTransaction(t, s, func(tx *sql.Tx) {
		setReference(t, s, tx, connectionsID, credentialsID, "{}")
		setReference(t, s, tx, "@test/consumer", "@test/provider", "{}")
	})
	setRows(t, s, credentialsID, []row{{ID: "record", Value: "true"}, {ID: "record", Secret: true, Value: "\"fixture\""}})
	a, err := s.capture(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{credentialsID, connectionsID} {
		a.Packages = append(a.Packages, backupPackage{PluginID: id, PluginVersion: version.Host})
		a.Entries = append(a.Entries, entry{id, version.Host, storageTable, []row{}})
	}
	if err := s.validate(a); err != nil {
		t.Fatal(err)
	}
	if err := s.commitArchive(ctx, a); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(references(t, s), []reference{{"@test/consumer", "@test/provider", "{}"}}) {
		t.Fatal("unexpected remaining references")
	}
	if len(storageRows(t, s, credentialsID)) != 0 {
		t.Fatal("empty namespace did not clear both kinds of storage")
	}
}

func TestOpaqueReferenceSnapshot(t *testing.T) {
	s, _ := host(t, func(string, string, any) {})
	ctx := t.Context()
	// json.RawMessage embedded in an outer JSON object would strip spaces
	// and expand the angle brackets past the 1 MiB reference limit.
	original := `{ "future": [ "` + strings.Repeat("<", 180000) + `" ] }`
	inTransaction(t, s, func(tx *sql.Tx) {
		setReference(t, s, tx, connectionsID, credentialsID, original)
		setReference(t, s, tx, "@other/consumer", "@other/provider", "{}")
	})
	a, err := s.capture(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{connectionsID, credentialsID} {
		a.Packages = append(a.Packages, backupPackage{PluginID: id, PluginVersion: version.Host})
		a.Entries = append(a.Entries, entry{id, version.Host, storageTable, []row{}})
	}
	a.Packages[0].DependsOn = map[string]string{credentialsID: version.Host}
	tx, err := s.app.Host.DB.SQL().BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var size int
	if err := a.captureReferences(ctx, tx, s.app.Host.Snapshot, &size); err != nil {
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
	a, err = s.decodeArchive(file, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	inTransaction(t, s, func(tx *sql.Tx) {
		if err := s.app.Host.Snapshot.ClearReferences(ctx, tx, connectionsID); err != nil {
			t.Fatal(err)
		}
	})
	if err := s.commitArchive(ctx, a); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(references(t, s), reference{connectionsID, credentialsID, original}) {
		t.Fatal("opaque reference changed during transfer")
	}
	a.References = append(a.References, a.References[0])
	if s.validate(a) != errRelationship {
		t.Fatal("duplicate pair accepted")
	}
	a.References = a.References[:1]
	a.References[0].Provider = filesID
	if s.validate(a) != errRelationship {
		t.Fatal("out of scope provider accepted")
	}
	a.References[0].Provider = credentialsID
	a.Packages[0].DependsOn = nil
	if s.validate(a) != errRelationship {
		t.Fatal("undeclared reference accepted")
	}
}

func TestInventoryChangedProblem(t *testing.T) {
	w := httptest.NewRecorder()
	httpserver.Handle(func(c httpapi.Request) { archiveFailure(c, registryapi.ErrInventoryChanged, "BACKUP_RESTORE_FAILED") })(w, httptest.NewRequest("POST", "/", nil))
	var problem struct{ Code string }
	if w.Code != 409 || json.Unmarshal(w.Body.Bytes(), &problem) != nil || problem.Code != "BACKUP_RESTORE_PLAN_CHANGED" {
		t.Fatalf("unexpected problem: %d %s", w.Code, w.Body)
	}
}

type rejectingStorage struct {
	storeapi.Snapshot
	failure error
}

func (s rejectingStorage) CheckRestore(context.Context, *sql.Tx) error { return s.failure }

func TestRestoreUsesRegisteredStorageChecks(t *testing.T) {
	s, _ := host(t, func(string, string, any) {})
	ctx := t.Context()
	a, err := s.capture(ctx)
	if err != nil {
		t.Fatal(err)
	}
	failure := errors.New("storage unavailable")
	s.app.Host.Snapshot = rejectingStorage{Snapshot: s.app.Host.Snapshot, failure: failure}
	if err := s.commitArchive(ctx, a); !errors.Is(err, failure) {
		t.Fatalf("missing registered restore check: %v", err)
	}
}

func TestRestoreMatchesPortableDocumentsByIdentity(t *testing.T) {
	s, mux := host(t, func(string, string, any) {})
	ctx := t.Context()
	a, err := s.capture(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if a.Entries[0].PluginVersion != "" || a.Entries[0].Table.Version != s.sources[0].DocumentVersion() {
		t.Fatal("document version follows release")
	}
	// A second target document shares the same schema, but has a different
	// owner. It must never receive the first owner's rows.
	extra := s.sources[0]
	extra.Owner = "additional"
	s.sources = append([]storeapi.Source{extra}, s.sources...)
	if err := s.validate(a); err != nil || len(a.documents) != 1 || a.documents[0].source.Owner == extra.Owner {
		t.Fatal("target-only source matched", err)
	}
	other := a.Entries[0]
	other.PluginID = extra.Owner
	a.Entries = append(a.Entries, other)
	if err := s.validate(a); err != nil || len(a.documents) != 2 || a.documents[0].source.Owner != extra.Owner {
		t.Fatal("archive order controlled locks", err)
	}
	a.Entries[1] = a.Entries[0]
	if err := s.validate(a); err != errMismatch {
		t.Fatal("duplicate document accepted", err)
	}
	a.Entries = []entry{}
	if err := s.validate(a); err != nil {
		t.Fatal(err)
	}
	var before, after snapshot
	call(t, mux, "PATCH", settingsPath, map[string]any{"theme": "dark"}, 200, &before)
	if err := s.commitArchive(ctx, a); err != nil {
		t.Fatal(err)
	}
	call(t, mux, "GET", settingsPath, nil, 200, &after)
	if before.Revision != after.Revision || !maps.Equal(before.Preferences, after.Preferences) {
		t.Fatal("target-only settings changed")
	}
}

func TestLinkedStorageIsNotAnInstallablePackage(t *testing.T) {
	s, _ := host(t, func(string, string, any) {})
	a, err := s.capture(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	id := s.sources[0].Owner
	a.Packages = []backupPackage{{PluginID: id, PluginVersion: registryapi.LinkedStorageVersion}}
	a.Entries = append(a.Entries, entry{id, registryapi.LinkedStorageVersion, storageTable, []row{}})
	if err := s.validate(a); err != nil {
		t.Fatal(err)
	}
	if req, err := a.checkTarget(registryapi.Inventory{}); err != errMismatch || len(req) != 0 {
		t.Fatal("offered installation of a linked owner", req, err)
	}
	owner := registryapi.DataOwner{Version: registryapi.LinkedStorageVersion, HasStorage: true}
	if _, err := a.checkTarget(registryapi.Inventory{Owners: map[string]registryapi.DataOwner{id: owner}}); err != nil {
		t.Fatal(err)
	}
}
