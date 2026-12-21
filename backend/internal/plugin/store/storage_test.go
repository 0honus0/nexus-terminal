package store

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/0honus0/nexus-terminal/backend/internal/infra/sqlite"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/store/api"
	"github.com/0honus0/nexus-terminal/backend/internal/system/module"
)

func testStore(t *testing.T) *Service {
	t.Helper()
	db, err := sqlite.Open(t.Context(), filepath.Join(t.TempDir(), "store.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	s := &Service{KeyPath: filepath.Join(t.TempDir(), "key")}
	if err := s.Register(&module.Context{DB: db.Scope("store")}); err != nil {
		t.Fatal(err)
	}
	if err := db.Initialize(t.Context()); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestCommitAtomicity(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	orig := "original"
	if err := s.Namespace("a").Commit(ctx, "index", []byte("1"), "id", &orig); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("CREATE TRIGGER reject BEFORE UPDATE ON backend_storage BEGIN SELECT RAISE(ABORT,'write failed'); END"); err != nil {
		t.Fatal(err)
	}
	next := "next"
	for _, v := range []*string{&next, nil} {
		if err := s.Namespace("a").Commit(ctx, "index", []byte("2"), "id", v); err == nil {
			t.Fatal("expected rejected index publication")
		}
		got, err := s.Namespace("a").Secret(ctx, "id")
		if err != nil || got == nil || *got != orig {
			t.Fatal("secret change was not rolled back", err)
		}
	}
	if _, err := s.db.Exec("DROP TRIGGER reject"); err != nil {
		t.Fatal(err)
	}
	if err := s.Namespace("a").Commit(ctx, "index", []byte("2"), "id", nil); err != nil {
		t.Fatal(err)
	}
	if v, err := s.Namespace("a").Secret(ctx, "id"); err != nil || v != nil {
		t.Fatal("secret was retained", err)
	}
	if v, err := s.Namespace("a").Get(ctx, "index"); err != nil || string(v) != "2" {
		t.Fatal("missing index", err)
	}
}

func TestPortableRecords(t *testing.T) {
	ctx := t.Context()
	source, target := testStore(t), testStore(t)
	plain := strings.Repeat("<>&", 250000)
	const key = "same"
	if err := source.Namespace("a").Commit(ctx, key, []byte("42"), key, &plain); err != nil {
		t.Fatal(err)
	}
	var sealed string
	if err := source.db.QueryRow("SELECT value FROM backend_secrets").Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	for _, scope := range []string{"a", recordDomain("a", "other"), recordDomain("b", key)} {
		if _, err := source.open(scope, sealed); err == nil {
			t.Fatal("ciphertext accepted outside record domain")
		}
	}
	if _, err := target.open(recordDomain("a", key), sealed); err == nil {
		t.Fatal("accepted foreign installation key")
	}
	tx, err := source.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var records []storeapi.StorageRow
	if err := source.WalkStorage(ctx, tx, "a", func(r storeapi.StorageRow) error { records = append(records, r); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(records) != 2 {
		t.Fatal("lost same-name record")
	}
	restore := func(records []storeapi.StorageRow) error {
		tx, err := target.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := target.ReplaceStorage(ctx, tx, "a", records); err != nil {
			return err
		}
		return tx.Commit()
	}
	if err := restore(records); err != nil {
		t.Fatal(err)
	}
	if err := restore([]storeapi.StorageRow{{ID: key, Value: "43"}, {ID: key, Secret: true, Value: "null"}}); err == nil {
		t.Fatal("malformed restore succeeded")
	}
	if v, err := target.Namespace("a").Secret(ctx, key); err != nil || v == nil || *v != plain {
		t.Fatal("secret lost after failed restore", err)
	}
	if v, err := target.Namespace("a").Get(ctx, key); err != nil || string(v) != "42" {
		t.Fatal("index changed after failed restore", err)
	}
	tooLarge := strings.Repeat("x", 1<<20)
	if err := target.Namespace("a").Commit(ctx, key, []byte("0"), key, &tooLarge); err == nil {
		t.Fatal("unreadable secret accepted")
	}
}
