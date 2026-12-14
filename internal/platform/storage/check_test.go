package storage

import (
	"database/sql"
	"testing"

	_ "modernc.org/sqlite"
)

func TestCheckReplacement(t *testing.T) {
	ctx := t.Context()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(ctx, "CREATE TABLE records(id INTEGER PRIMARY KEY); CREATE TABLE other(id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name string
		ddl  string
		want error
	}{
		{"unrelated", "CREATE TRIGGER unrelated AFTER DELETE ON other BEGIN SELECT 1; END", nil},
		{"trigger", "CREATE TRIGGER indirect AFTER UPDATE ON RECORDS BEGIN DELETE FROM other; END", ErrTrigger},
		{"temp trigger", "CREATE TEMP TRIGGER indirect AFTER DELETE ON main.records BEGIN DELETE FROM other; END", ErrTrigger},
		{"incoming foreign key", "CREATE TABLE child(link REFERENCES ReCoRdS(id) ON DELETE CASCADE)", ErrForeignKey},
		{"unrelated foreign key", "CREATE TABLE child(link REFERENCES other(id) ON DELETE CASCADE)", nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			tx, err := db.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			if _, err := tx.ExecContext(ctx, test.ddl); err != nil {
				t.Fatal(err)
			}
			if err := CheckReplacement(ctx, tx, "records"); err != test.want {
				t.Fatalf("expected %v, got %v", test.want, err)
			}
		})
	}
}

func TestCheckStorageGuardsEveryNamespace(t *testing.T) {
	ctx := t.Context()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := Service{DB: db}
	if err := s.Init(ctx); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"backend_storage", "backend_secrets"} {
		t.Run(table, func(t *testing.T) {
			tx, err := db.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			if _, err := tx.ExecContext(ctx, "CREATE TABLE child(id TEXT, key TEXT, FOREIGN KEY(id,key) REFERENCES "+table+"(plugin_id,key))"); err != nil {
				t.Fatal(err)
			}
			if err := CheckStorage(ctx, tx); err != ErrForeignKey {
				t.Fatalf("incoming foreign key missed: %v", err)
			}
			if _, err := tx.ExecContext(ctx, "DROP TABLE child; CREATE TRIGGER unexpected AFTER DELETE ON "+table+" BEGIN SELECT 1; END"); err != nil {
				t.Fatal(err)
			}
			if err := CheckStorage(ctx, tx); err != ErrTrigger {
				t.Fatalf("trigger missed: %v", err)
			}
		})
	}
}
