package storage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"unicode/utf8"
)

type StorageRow struct {
	ID     string `json:"id"`
	Value  string `json:"value"`
	Secret bool   `json:"secret,omitempty"`
}

func encodeSecret(value string) (string, error) {
	if !utf8.ValidString(value) || len(value) > 1<<20 {
		return "", errInvalid
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(value); err != nil {
		return "", err
	}
	buf.Truncate(buf.Len() - 1)
	if buf.Len()+len(`{"value":}`) > 1<<20 {
		return "", errInvalid
	}
	return buf.String(), nil
}

func (r StorageRow) Valid() bool {
	if !r.Secret {
		return validJSON(r.ID, []byte(r.Value))
	}
	var plain string
	if !validKey.MatchString(r.ID) || len(r.Value) == 0 || r.Value[0] != '"' || !utf8.ValidString(r.Value) || json.Unmarshal([]byte(r.Value), &plain) != nil {
		return false
	}
	_, err := encodeSecret(plain)
	return err == nil
}

// WalkStorage produces portable values inside the caller's read transaction.
// Only the encrypted archive may leave the host. No plugin callbacks are made.
func (s *Service) WalkStorage(ctx context.Context, tx *sql.Tx, ns string, visit func(StorageRow) error) error {
	rows, err := tx.QueryContext(ctx, `SELECT key,value,0 AS secret FROM backend_storage WHERE plugin_id=?
 UNION ALL SELECT key,value,1 FROM backend_secrets WHERE plugin_id=? ORDER BY secret,key`, ns, ns)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var r StorageRow
		if err := rows.Scan(&r.ID, &r.Value, &r.Secret); err != nil {
			return err
		}
		if r.Secret {
			plain, err := s.Open(recordDomain(ns, r.ID), r.Value)
			if err != nil {
				return err
			}
			raw, err := encodeSecret(plain)
			if err != nil {
				return err
			}
			r.Value = raw
		}
		if !r.Valid() {
			return errInvalid
		}
		if err := visit(r); err != nil {
			return err
		}
	}
	return rows.Err()
}

func CheckStorage(ctx context.Context, tx *sql.Tx) error {
	for _, table := range []string{"backend_storage", "backend_secrets"} {
		if err := CheckReplacement(ctx, tx, table); err != nil {
			return err
		}
	}
	return nil
}

func Clear(ctx context.Context, tx *sql.Tx, ns string) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM backend_storage WHERE plugin_id=?", ns); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "DELETE FROM backend_secrets WHERE plugin_id=?", ns)
	return err
}

// ReplaceStorage re-seals secrets on the receiving installation. The caller
// commits only after all namespaces and other snapshot participants succeed.
func (s *Service) ReplaceStorage(ctx context.Context, tx *sql.Tx, ns string, records []StorageRow) error {
	if err := Clear(ctx, tx, ns); err != nil {
		return err
	}
	for _, r := range records {
		if !r.Valid() {
			return errInvalid
		}
		if r.Secret {
			var plain string
			if err := json.Unmarshal([]byte(r.Value), &plain); err != nil {
				return err
			}
			sealed, err := s.Seal(recordDomain(ns, r.ID), plain)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO backend_secrets(plugin_id,key,value) VALUES(?,?,?)", ns, r.ID, sealed); err != nil {
				return err
			}
		} else if _, err := tx.ExecContext(ctx, "INSERT INTO backend_storage(plugin_id,key,value) VALUES(?,?,?)", ns, r.ID, []byte(r.Value)); err != nil {
			return err
		}
	}
	return nil
}
