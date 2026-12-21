package sqlite

import (
	"context"
	"database/sql"

	"github.com/0honus0/nexus-terminal/backend/internal/infra/sqlite/api"
)

func (*Scope) CheckReplacement(ctx context.Context, tx *sql.Tx, table string) error {
	return CheckReplacement(ctx, tx, table)
}

// CheckReplacement rejects indirect writes before a table is replaced. Each
// owner supplies its own table name. Use SQLite's identifier comparison rules
// even when another table names the parent with different capitalization.
// A TEMP trigger may target a regular table on the current connection.
func CheckReplacement(ctx context.Context, tx *sql.Tx, table string) error {
	var trigger, foreign bool
	err := tx.QueryRowContext(ctx, `SELECT
		EXISTS(SELECT 1 FROM main.sqlite_schema WHERE type='trigger' AND tbl_name=?1 COLLATE NOCASE)
		  OR EXISTS(SELECT 1 FROM temp.sqlite_schema WHERE type='trigger' AND tbl_name=?1 COLLATE NOCASE),
		EXISTS(SELECT 1 FROM main.sqlite_schema s JOIN pragma_foreign_key_list(s.name,'main') f
			WHERE s.type='table' AND f."table"=?1 COLLATE NOCASE)`, table).Scan(&trigger, &foreign)
	if err != nil {
		return err
	}
	if trigger {
		return sqliteapi.ErrTrigger
	}
	if foreign {
		return sqliteapi.ErrForeignKey
	}
	return nil
}
