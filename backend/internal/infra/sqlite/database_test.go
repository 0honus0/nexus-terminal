package sqlite

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/uptrace/bun"
)

func openTestDB(t *testing.T) *Database {
	t.Helper()
	db, err := Open(t.Context(), filepath.Join(t.TempDir(), "test #1.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	return db
}

func TestInitializationIsAtomic(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	var calls []string
	failed := errors.New("data rejected")
	schema := func(ctx context.Context, tx bun.Tx) error {
		calls = append(calls, "schema")
		_, err := tx.ExecContext(ctx, "CREATE TABLE items(id INTEGER PRIMARY KEY)")
		return err
	}
	if err := db.Scope("schema").Register(schema); err != nil {
		t.Fatal(err)
	}
	if err := db.Scope("schema").Register(schema); err == nil {
		t.Fatal("accepted duplicate schema")
	}
	if err := db.Scope("seed").Register(func(ctx context.Context, tx bun.Tx) error {
		calls = append(calls, "seed")
		if _, err := tx.ExecContext(ctx, "INSERT INTO items VALUES (1)"); err != nil {
			return err
		}
		return failed
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Initialize(ctx); !errors.Is(err, failed) {
		t.Fatalf("initialization: %v", err)
	}
	if err := db.Scope("late").Register(schema); err == nil {
		t.Fatal("accepted late step")
	}
	if err := db.Initialize(ctx); err == nil {
		t.Fatal("replayed failed initialization")
	}
	if !slices.Equal(calls, []string{"schema", "seed"}) {
		t.Fatalf("order: %v", calls)
	}
	var count int
	if err := db.SQL().QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema WHERE name='items'").Scan(&count); err != nil || count != 0 {
		t.Fatalf("schema persisted after rollback: count=%d err=%v", count, err)
	}
}

func TestDatabaseConnectionPolicy(t *testing.T) {
	db := openTestDB(t)
	if got := db.SQL().Stats().MaxOpenConnections; got != 1 {
		t.Fatalf("pool size %d", got)
	}
	for pragma, want := range map[string]string{"foreign_keys": "1", "journal_mode": "wal", "busy_timeout": "5000"} {
		var got string
		if err := db.SQL().QueryRowContext(t.Context(), "PRAGMA "+pragma).Scan(&got); err != nil || got != want {
			t.Errorf("%s=%s want %s: %v", pragma, got, want, err)
		}
	}
}

func TestCanceledInitialization(t *testing.T) {
	db := openTestDB(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := db.Scope("unused").Register(func(context.Context, bun.Tx) error { t.Fatal("called canceled initializer"); return nil }); err != nil {
		t.Fatal(err)
	}
	if err := db.Initialize(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("initialization: %v", err)
	}
}
