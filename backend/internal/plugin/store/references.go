package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"unicode/utf8"

	"github.com/0honus0/nexus-terminal/backend/internal/plugin/catalog"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/store/api"
)

var ErrInvalidReferences = errors.New("invalid plugin reference record")

func validPair(consumer, provider string) bool {
	return consumer != provider && catalog.ValidName(consumer) && catalog.ValidName(provider)
}

func (*Service) ValidReference(consumer, provider string, value json.RawMessage) bool {
	return validPair(consumer, provider) &&
		len(value)+len(`{"value":}`) <= 1<<20 && utf8.Valid(value) && json.Valid(value) && !bytes.Equal(bytes.TrimSpace(value), []byte("null"))
}

func (*Service) ClearReferences(ctx context.Context, tx *sql.Tx, consumer string) error {
	_, err := tx.ExecContext(ctx, "DELETE FROM backend_references WHERE consumer_id=?", consumer)
	return err
}

func (s *Service) RestoreReference(ctx context.Context, tx *sql.Tx, consumer, provider string, value json.RawMessage) error {
	if !s.ValidReference(consumer, provider, value) {
		return ErrInvalidReferences
	}
	return writeReference(ctx, tx, consumer, provider, value)
}

type referenceWriter interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

// Runtime callbacks and restore transactions use the same pair-scoped write.
func writeReference(ctx context.Context, db referenceWriter, consumer, provider string, value json.RawMessage) error {
	_, err := db.ExecContext(ctx, `INSERT INTO backend_references(consumer_id,provider_id,value) VALUES(?,?,?)
		ON CONFLICT(consumer_id,provider_id) DO UPDATE SET value=excluded.value`, consumer, provider, []byte(value))
	return err
}

// WalkReferences reads the opaque records written by plugins in the same
// snapshot as their storage. A consumer can have multiple providers.
func (*Service) WalkReferences(ctx context.Context, tx *sql.Tx, visit func(consumer, provider string, value json.RawMessage) error) error {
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

// CheckDependencies runs in the installation transaction. Replacing the
// manifest must not leave an opaque reference without a direct provider.
func (*Service) CheckDependencies(ctx context.Context, tx *sql.Tx, consumer string, providers map[string]string) error {
	rows, err := tx.QueryContext(ctx, "SELECT provider_id FROM backend_references WHERE consumer_id=?", consumer)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return err
		}
		if providers[id] == "" {
			return storeapi.ErrStorageReferenced
		}
	}
	return rows.Err()
}

func (*Service) HasReferences(ctx context.Context, tx *sql.Tx, id string) (bool, error) {
	var found bool
	err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM backend_references WHERE provider_id=?)", id).Scan(&found)
	return found, err
}

// Remove removes a consumer's references and stored data in the
// caller's uninstall transaction. Retained consumers still protect providers.
func (s *Service) Remove(ctx context.Context, tx *sql.Tx, id string) error {
	referenced, err := s.HasReferences(ctx, tx, id)
	if err != nil {
		return err
	}
	if referenced {
		return storeapi.ErrStorageReferenced
	}
	if err := s.ClearReferences(ctx, tx, id); err != nil {
		return err
	}
	return clearRecords(ctx, tx, id)
}

func (n Namespace) References(ctx context.Context) ([]json.RawMessage, error) {
	rows, err := n.service.db.QueryContext(ctx, "SELECT value FROM backend_references WHERE provider_id=? ORDER BY consumer_id", n.id)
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
	return values, rows.Err()
}

func (n Namespace) Reference(ctx context.Context, consumer string) (json.RawMessage, error) {
	if !validPair(consumer, n.id) {
		return nil, ErrInvalidReferences
	}
	var value []byte
	err := n.service.db.QueryRowContext(ctx, "SELECT value FROM backend_references WHERE consumer_id=? AND provider_id=?", consumer, n.id).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return value, err
}

func (n Namespace) SetReference(ctx context.Context, consumer string, value json.RawMessage) error {
	if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
		if !validPair(consumer, n.id) {
			return ErrInvalidReferences
		}
		_, err := n.service.db.ExecContext(ctx, "DELETE FROM backend_references WHERE consumer_id=? AND provider_id=?", consumer, n.id)
		return err
	}
	if !n.service.ValidReference(consumer, n.id, value) {
		return ErrInvalidReferences
	}
	return writeReference(ctx, n.service.db, consumer, n.id, value)
}
