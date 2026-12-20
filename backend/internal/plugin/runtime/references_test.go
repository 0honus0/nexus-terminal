package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"testing"

	"github.com/0honus0/nexus-terminal/backend/internal/platform/storage"
)

func TestRestoreReference(t *testing.T) {
	ctx := t.Context()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	service := Service{Storage: &storage.Service{DB: db}, Directory: t.TempDir()}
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

func TestReferencesFollowImmediateCaller(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if err := initReferences(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	s := Service{Storage: &storage.Service{DB: db}, active: map[string]*Instance{}}
	p := Instance{service: &s, id: "@test/provider", request: t.Context()}
	caller := &Instance{service: &s, id: "@test/immediate", dependsOn: map[string]string{p.id: "*"}}
	s.active[caller.id] = caller
	input := []byte(`{"consumer":"@test/ancestor","value":[1]}`)
	if _, err := p.callback("references.set", input); err == nil {
		t.Fatal("accepted unauthenticated caller")
	}
	p.request = context.WithValue(t.Context(), callerKey{}, caller)
	if _, err := p.callback("references.set", input); err != nil {
		t.Fatal(err)
	}
	var owner string
	if err := db.QueryRow("SELECT consumer_id FROM backend_references").Scan(&owner); err != nil || owner != caller.id {
		t.Fatal("request chose caller", err)
	}
	if got, err := p.callback("references.list", nil); err != nil || string(got) != `{"values":[[1]]}` {
		t.Fatal(string(got), err)
	}
	ctx, cancel := context.WithCancel(p.request)
	cancel()
	p.request = ctx
	if _, err := p.callback("references.set", input); err == nil {
		t.Fatal("cancelled caller")
	}
	p.request = context.WithValue(t.Context(), callerKey{}, caller)
	delete(s.active, caller.id)
	if _, err := p.callback("references.get", nil); err == nil {
		t.Fatal("retired caller")
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec("CREATE TEMP TRIGGER stale AFTER DELETE ON backend_references BEGIN SELECT 1; END"); err != nil {
		t.Fatal(err)
	}
	if err := CheckReferences(t.Context(), tx); err != storage.ErrTrigger {
		t.Fatal("unexpected trigger check", err)
	}
}
