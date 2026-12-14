package storage

import (
	"context"
	"database/sql"
	"errors"
)

var (
	ErrTrigger    = errors.New("replacement table has a trigger")
	ErrForeignKey = errors.New("replacement table has incoming foreign keys")
)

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
		return ErrTrigger
	}
	if foreign {
		return ErrForeignKey
	}
	return nil
}
