package backend

import (
	"database/sql"
	"encoding/json"
	"strings"
	"testing"
)

func TestRestoreReference(t *testing.T) {
	ctx := t.Context()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	service := Service{DB: db, Directory: t.TempDir()}
	if err := service.Init(ctx); err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	const consumer, provider = "@test/reader", "@test/library"
	original := json.RawMessage(`{"books":["a"]}`)
	if err := setReferences(ctx, db, consumer, provider, original); err != nil {
		t.Fatal(err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	check := func(id string, want bool) {
		t.Helper()
		got, err := HasReferences(ctx, tx, id)
		if err != nil || got != want {
			t.Fatalf("provider %s referenced=%t, want %t, err=%v", id, got, want, err)
		}
	}
	check(provider, true)
	check(consumer, false)
	for _, bad := range []json.RawMessage{nil, []byte("null"), []byte{}, []byte("{"), []byte(`"` + strings.Repeat("a", 1<<20) + `"`)} {
		if err := RestoreReference(ctx, tx, consumer, provider, bad); err != ErrInvalidReferences {
			t.Fatalf("unexpected result for %d bytes: %v", len(bad), err)
		}
	}
	if err := RestoreReference(ctx, tx, consumer, consumer, original); err != ErrInvalidReferences {
		t.Fatal("accepted a self-reference")
	}
	var raw string
	if err := tx.QueryRow("SELECT value FROM backend_references").Scan(&raw); err != nil || raw != string(original) {
		t.Fatal("invalid records changed stored data", err)
	}
	for _, id := range []string{consumer, "@test/other"} {
		if err := RestoreReference(ctx, tx, id, provider, json.RawMessage(`["b"]`)); err != nil {
			t.Fatal(err)
		}
	}
	if err := ClearReferences(ctx, tx, consumer); err != nil {
		t.Fatal(err)
	}
	check(provider, true)
	if err := ClearReferences(ctx, tx, "@test/other"); err != nil {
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
