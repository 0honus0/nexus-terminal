package runtime

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"unicode/utf8"

	"github.com/0honus0/nexus-terminal/backend/internal/platform/storage"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/catalog"
)

func initReferences(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS backend_references (
 consumer_id TEXT NOT NULL,provider_id TEXT NOT NULL,value BLOB NOT NULL,
 PRIMARY KEY(consumer_id,provider_id)) WITHOUT ROWID`)
	return err
}

func CheckReferences(ctx context.Context, tx *sql.Tx) error {
	return storage.CheckReplacement(ctx, tx, "backend_references")
}

var ErrInvalidReferences = errors.New("invalid plugin reference record")

func ValidReference(consumer, provider string, value json.RawMessage) bool {
	return consumer != provider && catalog.ValidName(consumer) && catalog.ValidName(provider) &&
		len(value)+len(`{"value":}`) <= 1<<20 && utf8.Valid(value) && json.Valid(value) && !bytes.Equal(bytes.TrimSpace(value), []byte("null"))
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

var ErrStorageReferenced = errors.New("plugin storage is still referenced")

func HasReferences(ctx context.Context, tx *sql.Tx, id string) (bool, error) {
	var found bool
	err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM backend_references WHERE provider_id=?)", id).Scan(&found)
	return found, err
}

// ClearStorage removes a consumer's references and stored data in the
// caller's uninstall transaction. Retained consumers still protect providers.
func ClearStorage(ctx context.Context, tx *sql.Tx, id string) error {
	referenced, err := HasReferences(ctx, tx, id)
	if err != nil {
		return err
	}
	if referenced {
		return ErrStorageReferenced
	}
	if err := ClearReferences(ctx, tx, id); err != nil {
		return err
	}
	return storage.Clear(ctx, tx, id)
}

// Bind a reference to the direct RPC caller. An ancestor elsewhere in the
// dependency chain cannot be selected by passing an id in the request.
type callerKey struct{}

func (inst *Instance) references(ctx context.Context, method string, input []byte) ([]byte, error) {
	if len(input) > 1<<20 {
		return nil, errInvalid
	}
	db := inst.service.Storage.DB
	if method == "references.list" {
		rows, err := db.QueryContext(ctx, "SELECT value FROM backend_references WHERE provider_id=? ORDER BY consumer_id", inst.id)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		values := []json.RawMessage{}
		for rows.Next() {
			var value []byte
			if err := rows.Scan(&value); err != nil {
				return nil, err
			}
			values = append(values, value)
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return encodeMessage(map[string]any{"values": values})
	}
	caller, _ := ctx.Value(callerKey{}).(*Instance)
	if caller == nil || caller.dependsOn[inst.id] == "" || caller == inst || inst.service.instance(caller.id) != caller {
		return nil, errInvalid
	}
	if method == "references.get" {
		var value []byte
		err := db.QueryRowContext(ctx, "SELECT value FROM backend_references WHERE consumer_id=? AND provider_id=?", caller.id, inst.id).Scan(&value)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		return encodeMessage(map[string]any{"value": json.RawMessage(value)})
	}
	var req struct{ Value json.RawMessage }
	if json.Unmarshal(input, &req) != nil || len(req.Value) == 0 {
		return nil, errInvalid
	}
	if string(req.Value) != "null" && !ValidReference(caller.id, inst.id, req.Value) {
		return nil, errInvalid
	}
	return []byte("{}"), setReferences(ctx, db, caller.id, inst.id, req.Value)
}
