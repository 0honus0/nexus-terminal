package store

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/0honus0/nexus-terminal/backend/internal/infra/sqlite/api"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/store/api"
)

func TestRestoreReference(t *testing.T) {
	ctx := t.Context()
	records := testStore(t)
	db := records.db
	const consumer, provider = "@test/reader", "@test/library"
	original := json.RawMessage(`{"books":["a"]}`)
	if err := records.Namespace(provider).SetReference(ctx, consumer, original); err != nil {
		t.Fatal(err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	check := func(id string, want bool) {
		t.Helper()
		got, err := records.HasReferences(ctx, tx, id)
		if err != nil || got != want {
			t.Fatalf("provider %s referenced=%t, want %t, err=%v", id, got, want, err)
		}
	}
	check(provider, true)
	check(consumer, false)
	if err := records.CheckDependencies(ctx, tx, consumer, nil); err != storeapi.ErrStorageReferenced {
		t.Fatal("dropped a referenced provider", err)
	}
	if err := records.CheckDependencies(ctx, tx, consumer, map[string]string{provider: "*"}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []json.RawMessage{nil, []byte("null"), []byte{}, []byte("{"), []byte(`"` + strings.Repeat("a", 1<<20) + `"`)} {
		if err := records.RestoreReference(ctx, tx, consumer, provider, bad); err != ErrInvalidReferences {
			t.Fatalf("unexpected result for %d bytes: %v", len(bad), err)
		}
	}
	if err := records.RestoreReference(ctx, tx, consumer, consumer, original); err != ErrInvalidReferences {
		t.Fatal("accepted a self-reference")
	}
	var raw string
	if err := tx.QueryRow("SELECT value FROM backend_references").Scan(&raw); err != nil || raw != string(original) {
		t.Fatal("invalid records changed stored data", err)
	}
	for _, id := range []string{consumer, "@test/other"} {
		if err := records.RestoreReference(ctx, tx, id, provider, json.RawMessage(`["b"]`)); err != nil {
			t.Fatal(err)
		}
	}
	if err := records.ClearReferences(ctx, tx, consumer); err != nil {
		t.Fatal(err)
	}
	check(provider, true)
	if err := records.ClearReferences(ctx, tx, "@test/other"); err != nil {
		t.Fatal(err)
	}
	check(provider, false)
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT value FROM backend_references").Scan(&raw); err != nil || raw != string(original) {
		t.Fatal("reference transaction did not roll back", err)
	}
}

func TestTemporaryReferenceTrigger(t *testing.T) {
	records := testStore(t)
	db := records.db
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec("CREATE TEMP TRIGGER stale AFTER DELETE ON backend_references BEGIN SELECT 1; END"); err != nil {
		t.Fatal(err)
	}
	if err := records.CheckRestore(t.Context(), tx); err != sqliteapi.ErrTrigger {
		t.Fatal("unexpected trigger check", err)
	}
}

func TestReferenceIsolationAndDeletion(t *testing.T) {
	records := testStore(t)
	ctx := t.Context()
	first, second := records.Namespace("first"), records.Namespace("second")
	for _, ns := range []Namespace{first, second} {
		for _, consumer := range []string{"one", "two"} {
			if err := ns.SetReference(ctx, consumer, json.RawMessage("true")); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := first.SetReference(ctx, "first", json.RawMessage("null")); err != ErrInvalidReferences {
		t.Fatal("accepted self reference deletion", err)
	}
	if err := first.SetReference(ctx, "one", json.RawMessage("null")); err != nil {
		t.Fatal(err)
	}
	if value, err := first.Reference(ctx, "one"); err != nil || value != nil {
		t.Fatal("reference still present", err)
	}
	if values, err := first.References(ctx); err != nil || len(values) != 1 {
		t.Fatal("removed another consumer", err)
	}
	if values, err := second.References(ctx); err != nil || len(values) != 2 {
		t.Fatal("removed another provider", err)
	}
}
