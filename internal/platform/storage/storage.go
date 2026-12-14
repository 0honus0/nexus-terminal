// Package storage owns installation-local JSON values and sealed records.
// The caller supplies the namespace from an admitted instance, never a request.
package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"sync"
	"unicode/utf8"
)

type Service struct {
	DB      *sql.DB
	KeyPath string
	keyMu   sync.Mutex
	key     []byte
}

var errInvalid = errors.New("invalid storage record")
var validKey = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,128}$`)

func (s *Service) Init(ctx context.Context) error {
	_, err := s.DB.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS backend_storage (
 plugin_id TEXT NOT NULL, key TEXT NOT NULL, value BLOB NOT NULL,
 PRIMARY KEY(plugin_id,key)
 ) WITHOUT ROWID;
 CREATE TABLE IF NOT EXISTS backend_secrets (
 plugin_id TEXT NOT NULL, key TEXT NOT NULL, value TEXT NOT NULL,
 PRIMARY KEY(plugin_id,key)
 ) WITHOUT ROWID`)
	return err
}

func (s *Service) Get(ctx context.Context, ns, key string) (json.RawMessage, error) {
	if !validKey.MatchString(key) {
		return nil, errInvalid
	}
	var v []byte
	err := s.DB.QueryRowContext(ctx, "SELECT value FROM backend_storage WHERE plugin_id=? AND key=?", ns, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err == nil && !json.Valid(v) {
		return nil, errInvalid
	}
	return v, err
}

func (s *Service) Delete(ctx context.Context, ns, key string) error {
	if !validKey.MatchString(key) {
		return errInvalid
	}
	_, err := s.DB.ExecContext(ctx, "DELETE FROM backend_storage WHERE plugin_id=? AND key=?", ns, key)
	return err
}

const putJSON = `INSERT INTO backend_storage(plugin_id,key,value) VALUES(?,?,?)
 ON CONFLICT(plugin_id,key) DO UPDATE SET value=excluded.value`

func (s *Service) Set(ctx context.Context, ns, key string, value json.RawMessage) error {
	if !validJSON(key, value) {
		return errInvalid
	}
	_, err := s.DB.ExecContext(ctx, putJSON, ns, key, []byte(value))
	return err
}

func validJSON(key string, value []byte) bool {
	return validKey.MatchString(key) && len(key)+len(value)+len(`{"key":"","value":}`) <= 1<<20 && utf8.Valid(value) && json.Valid(value)
}

// Records use a distinct authenticated domain from the public sealing API.
// A ciphertext cannot be moved between keys or opened through crypto.open.
func recordDomain(ns, key string) string { return ns + "\x00" + key }

func (s *Service) Secret(ctx context.Context, ns, key string) (*string, error) {
	if !validKey.MatchString(key) {
		return nil, errInvalid
	}
	var sealed string
	err := s.DB.QueryRowContext(ctx, "SELECT value FROM backend_secrets WHERE plugin_id=? AND key=?", ns, key).Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	value, err := s.Open(recordDomain(ns, key), sealed)
	if err != nil {
		return nil, err
	}
	return &value, nil
}

// Commit publishes one JSON value and its associated secret change atomically.
// A nil secret deletes the record. Ordinary Set never changes sealed records.
func (s *Service) Commit(ctx context.Context, ns, key string, value json.RawMessage, id string, secret *string) error {
	if !validJSON(key, value) || !validKey.MatchString(id) {
		return errInvalid
	}
	var sealed string
	var err error
	if secret != nil {
		if _, err := encodeSecret(*secret); err != nil {
			return err
		}
		sealed, err = s.Seal(recordDomain(ns, id), *secret)
		if err != nil {
			return err
		}
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if secret == nil {
		_, err = tx.ExecContext(ctx, "DELETE FROM backend_secrets WHERE plugin_id=? AND key=?", ns, id)
	} else {
		_, err = tx.ExecContext(ctx, `INSERT INTO backend_secrets(plugin_id,key,value) VALUES(?,?,?)
   ON CONFLICT(plugin_id,key) DO UPDATE SET value=excluded.value`, ns, id, sealed)
	}
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, putJSON, ns, key, []byte(value)); err != nil {
		return err
	}
	return tx.Commit()
}
