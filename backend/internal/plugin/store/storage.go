// Package store owns installation-local JSON values and sealed records.
// The caller supplies the namespace from an admitted instance, never a request.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"regexp"
	"sync"
	"unicode/utf8"

	"github.com/0honus0/nexus-terminal/backend/internal/plugin/store/api"
	"github.com/0honus0/nexus-terminal/backend/internal/system/module"
	"github.com/uptrace/bun"
)

type Service struct {
	sources []storeapi.Source
	sealed  bool
	db      *sql.DB
	KeyPath string
	keyMu   sync.Mutex
	key     []byte
}

var errInvalid = errors.New("invalid storage record")
var validKey = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,128}$`)

// Register owns the whole plugin namespace, including reference protection.
// Only the host registers the schema. Runtime instances never receive the pool.
func (*Service) ID() string { return "plugin/store" }

func (s *Service) Register(app *module.Context) error {
	if app == nil || app.DB == nil {
		return errors.New("store: missing database")
	}
	if s.db != nil {
		return errors.New("store: already registered")
	}
	scope := app.DB
	if app.Directory != "" {
		s.KeyPath = filepath.Join(app.Directory, "backend.key")
	}
	if err := scope.Register(initSchema); err != nil {
		return err
	}
	s.db = scope.SQL()
	return nil
}

func initSchema(ctx context.Context, tx bun.Tx) error {
	_, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS backend_storage (
 plugin_id TEXT NOT NULL, key TEXT NOT NULL, value BLOB NOT NULL,
 PRIMARY KEY(plugin_id,key)
 ) WITHOUT ROWID;
 CREATE TABLE IF NOT EXISTS backend_secrets (
 plugin_id TEXT NOT NULL, key TEXT NOT NULL, value TEXT NOT NULL,
 PRIMARY KEY(plugin_id,key)
 ) WITHOUT ROWID;
 CREATE TABLE IF NOT EXISTS backend_references (
 consumer_id TEXT NOT NULL, provider_id TEXT NOT NULL, value BLOB NOT NULL,
 PRIMARY KEY(consumer_id,provider_id)
 ) WITHOUT ROWID;
 CREATE INDEX IF NOT EXISTS backend_references_by_provider ON backend_references(provider_id,consumer_id);`)
	return err
}

// Namespace is bound by the runtime using the admitted plugin's identity.
type Namespace struct {
	service *Service
	id      string
}

func (s *Service) Namespace(id string) Namespace { return Namespace{service: s, id: id} }

func (n Namespace) Get(ctx context.Context, key string) (json.RawMessage, error) {
	if !validKey.MatchString(key) {
		return nil, errInvalid
	}
	var v []byte
	err := n.service.db.QueryRowContext(ctx, "SELECT value FROM backend_storage WHERE plugin_id=? AND key=?", n.id, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err == nil && !json.Valid(v) {
		return nil, errInvalid
	}
	return v, err
}

func (n Namespace) Delete(ctx context.Context, key string) error {
	if !validKey.MatchString(key) {
		return errInvalid
	}
	_, err := n.service.db.ExecContext(ctx, "DELETE FROM backend_storage WHERE plugin_id=? AND key=?", n.id, key)
	return err
}

const putJSON = `INSERT INTO backend_storage(plugin_id,key,value) VALUES(?,?,?)
 ON CONFLICT(plugin_id,key) DO UPDATE SET value=excluded.value`

func (n Namespace) Set(ctx context.Context, key string, value json.RawMessage) error {
	if !validJSON(key, value) {
		return errInvalid
	}
	_, err := n.service.db.ExecContext(ctx, putJSON, n.id, key, []byte(value))
	return err
}

func validJSON(key string, value []byte) bool {
	return validKey.MatchString(key) && len(key)+len(value)+len(`{"key":"","value":}`) <= 1<<20 && utf8.Valid(value) && json.Valid(value)
}

// Records use a distinct authenticated domain from the public sealing API.
// A ciphertext cannot be moved between keys or opened through crypto.open.
func recordDomain(pluginID, key string) string { return pluginID + "\x00" + key }

func (n Namespace) Secret(ctx context.Context, key string) (*string, error) {
	if !validKey.MatchString(key) {
		return nil, errInvalid
	}
	var sealed string
	err := n.service.db.QueryRowContext(ctx, "SELECT value FROM backend_secrets WHERE plugin_id=? AND key=?", n.id, key).Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	value, err := n.service.open(recordDomain(n.id, key), sealed)
	if err != nil {
		return nil, err
	}
	return &value, nil
}

// Commit publishes one JSON value and its associated secret change atomically.
// A nil secret deletes the record. Ordinary Set never changes sealed records.
func (n Namespace) Commit(ctx context.Context, key string, value json.RawMessage, id string, secret *string) error {
	if !validJSON(key, value) || !validKey.MatchString(id) {
		return errInvalid
	}
	var sealed string
	var err error
	if secret != nil {
		if _, err := encodeSecret(*secret); err != nil {
			return err
		}
		sealed, err = n.service.seal(recordDomain(n.id, id), *secret)
		if err != nil {
			return err
		}
	}
	tx, err := n.service.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if secret == nil {
		_, err = tx.ExecContext(ctx, "DELETE FROM backend_secrets WHERE plugin_id=? AND key=?", n.id, id)
	} else {
		_, err = tx.ExecContext(ctx, `INSERT INTO backend_secrets(plugin_id,key,value) VALUES(?,?,?)
   ON CONFLICT(plugin_id,key) DO UPDATE SET value=excluded.value`, n.id, id, sealed)
	}
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, putJSON, n.id, key, []byte(value)); err != nil {
		return err
	}
	return tx.Commit()
}
