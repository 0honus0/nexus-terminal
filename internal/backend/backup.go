package backend

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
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

// Keep retained connections safe when only credentials are being restored.
func HasCredentialReferences(ctx context.Context, tx *sql.Tx) (bool, error) {
	var found bool
	err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM backend_references WHERE provider_id=?)", credentials).Scan(&found)
	return found, err
}

func ReplaceCredentialReferences(ctx context.Context, tx *sql.Tx, targets, proxies, desktops []string) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM backend_references WHERE consumer_id=? AND provider_id=?", connections, credentials); err != nil {
		return err
	}
	if len(targets)+len(proxies)+len(desktops) == 0 {
		return nil
	}
	data, err := json.Marshal(map[string][]string{"targets": targets, "proxies": proxies, "desktops": desktops})
	if err != nil || len(data)+len(connections)+len(`{"consumer":"","value":}`) > 1<<20 {
		return errors.New("BACKUP_RESTORE_RELATIONSHIP_UNSAFE")
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO backend_references(consumer_id,provider_id,value) VALUES(?,?,?)", connections, credentials, data)
	return err
}
