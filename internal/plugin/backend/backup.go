package backend

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/0honus0/nexus-terminal/internal/plugin/catalog"
)

type StorageRow struct {
	ID    string `json:"id"`
	Value string `json:"value"`
}

// Valid includes the JSON envelope in the same budget as storage.set.
// Key characters are restricted to ASCII and need no escaping.
func (r StorageRow) Valid() bool {
	return keyPattern.MatchString(r.ID) && len(r.ID)+len(r.Value)+len(`{"key":"","value":}`) <= 1<<20 && json.Valid([]byte(r.Value))
}

// WalkStorage streams the plugin's own JSON rows so the caller can impose a
// single archive budget across all namespaces without buffering an entire DB.
func WalkStorage(ctx context.Context, tx *sql.Tx, id string, visit func(StorageRow) error) error {
	rows, err := tx.QueryContext(ctx, "SELECT key,value FROM backend_storage WHERE plugin_id=? ORDER BY key", id)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var r StorageRow
		if err := rows.Scan(&r.ID, &r.Value); err != nil {
			return err
		}
		if err := visit(r); err != nil {
			return err
		}
	}
	return rows.Err()
}

// ReplaceStorage runs in the same transaction as the owner's settings and
// reference index. Only the caller's validated plugin namespace is replaced.
func ReplaceStorage(ctx context.Context, tx *sql.Tx, id string, rows []StorageRow) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM backend_storage WHERE plugin_id=?", id); err != nil {
		return err
	}
	for _, r := range rows {
		if !r.Valid() {
			return errInvalid
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO backend_storage(plugin_id,key,value) VALUES(?,?,?)", id, r.ID, []byte(r.Value)); err != nil {
			return err
		}
	}
	return nil
}

var ErrInvalidReferences = errors.New("invalid plugin reference record")

func ValidReference(consumer, provider string, value json.RawMessage) bool {
	return consumer != provider && catalog.ValidName(consumer) && catalog.ValidName(provider) &&
		len(value)+len(consumer)+len(`{"consumer":"","value":}`) <= 1<<20 && json.Valid(value) && !bytes.Equal(bytes.TrimSpace(value), []byte("null"))
}

func ClearReferences(ctx context.Context, tx *sql.Tx, consumer string) error {
	_, err := tx.ExecContext(ctx, "DELETE FROM backend_references WHERE consumer_id=?", consumer)
	return err
}

func RestoreReference(ctx context.Context, tx *sql.Tx, consumer, provider string, value json.RawMessage) error {
	if !ValidReference(consumer, provider, value) {
		return ErrInvalidReferences
	}
	return setReferences(ctx, tx, consumer, provider, value)
}

type referenceWriter interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

// Runtime callbacks and restore transactions use the same pair-scoped write.
func setReferences(ctx context.Context, db referenceWriter, consumer, provider string, value json.RawMessage) error {
	if value == nil || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
		_, err := db.ExecContext(ctx, "DELETE FROM backend_references WHERE consumer_id=? AND provider_id=?", consumer, provider)
		return err
	}
	_, err := db.ExecContext(ctx, `INSERT INTO backend_references(consumer_id,provider_id,value) VALUES(?,?,?)
		ON CONFLICT(consumer_id,provider_id) DO UPDATE SET value=excluded.value`, consumer, provider, []byte(value))
	return err
}

// WalkReferences reads the opaque records written by plugins in the same
// snapshot as their storage. A consumer can have multiple providers.
func WalkReferences(ctx context.Context, tx *sql.Tx, visit func(consumer, provider string, value json.RawMessage) error) error {
	rows, err := tx.QueryContext(ctx, "SELECT consumer_id,provider_id,value FROM backend_references ORDER BY consumer_id,provider_id")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var consumer, provider string
		var data []byte
		if err := rows.Scan(&consumer, &provider, &data); err != nil {
			return err
		}
		if err := visit(consumer, provider, data); err != nil {
			return err
		}
	}
	return rows.Err()
}
