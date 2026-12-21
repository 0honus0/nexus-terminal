package store

import (
	"testing"

	"github.com/0honus0/nexus-terminal/backend/internal/infra/sqlite/api"
)

func TestCheckRestoreGuardsEveryNamespace(t *testing.T) {
	ctx := t.Context()
	records := testStore(t)
	db := records.db
	for _, table := range []string{"backend_storage", "backend_secrets", "backend_references"} {
		t.Run(table, func(t *testing.T) {
			tx, err := db.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			if _, err := tx.ExecContext(ctx, "CREATE TABLE child(id TEXT, key TEXT, FOREIGN KEY(id,key) REFERENCES "+table+"(plugin_id,key))"); err != nil {
				t.Fatal(err)
			}
			if err := records.CheckRestore(ctx, tx); err != sqliteapi.ErrForeignKey {
				t.Fatalf("incoming foreign key missed: %v", err)
			}
			if _, err := tx.ExecContext(ctx, "DROP TABLE child; CREATE TRIGGER unexpected AFTER DELETE ON "+table+" BEGIN SELECT 1; END"); err != nil {
				t.Fatal(err)
			}
			if err := records.CheckRestore(ctx, tx); err != sqliteapi.ErrTrigger {
				t.Fatalf("trigger missed: %v", err)
			}
		})
	}
}
