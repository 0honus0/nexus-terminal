package auth

import (
	"context"
	"time"

	"github.com/uptrace/bun"
)

const schema = `
CREATE TABLE IF NOT EXISTS auth_owner (
	id TEXT PRIMARY KEY NOT NULL CHECK (id = 'owner'),
	username TEXT NOT NULL,
	salt BLOB NOT NULL,
	password_hash BLOB NOT NULL,
	version INTEGER NOT NULL CHECK (version > 0)
);
CREATE TABLE IF NOT EXISTS auth_session (
	digest BLOB PRIMARY KEY NOT NULL,
	expires INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS auth_session_expires ON auth_session(expires);
`

func initSchema(ctx context.Context, tx bun.Tx) error {
	_, err := tx.ExecContext(ctx, schema)
	return err
}

type owner struct {
	name       string
	salt, hash []byte
	version    int64
}

// Credentials and session digests stay driver-bound. Never format these
// values into ORM-generated SQL.
func (s *Service) loadOwner(ctx context.Context) (owner, error) {
	var o owner
	err := s.db.SQL().QueryRowContext(ctx,
		"SELECT username, salt, password_hash, version FROM auth_owner WHERE id = 'owner'",
	).Scan(&o.name, &o.salt, &o.hash, &o.version)
	return o, err
}

func (s *Service) Username(ctx context.Context) (string, error) {
	var name string
	err := s.db.ORM().NewSelect().Table("auth_owner").Column("username").Where("id = ?", "owner").Scan(ctx, &name)
	return name, err
}

func (s *Service) ownerVersion(ctx context.Context) (int64, error) {
	var version int64
	err := s.db.ORM().NewSelect().Table("auth_owner").Column("version").Where("id = ?", "owner").Scan(ctx, &version)
	return version, err
}

func (s *Service) accountState(ctx context.Context, digest []byte) (string, int64, error) {
	var name string
	var expires int64
	err := s.db.SQL().QueryRowContext(ctx, `SELECT username, COALESCE(expires, 0)
 FROM auth_owner LEFT JOIN auth_session ON digest = ?`, digest).Scan(&name, &expires)
	return name, expires, err
}

func (s *Service) deleteSession(ctx context.Context, digest []byte) error {
	_, err := s.db.SQL().ExecContext(ctx, "DELETE FROM auth_session WHERE digest = ?", digest)
	return err
}

func (s *Service) sessionExpiry(ctx context.Context, digest []byte) (int64, error) {
	var expires int64
	err := s.db.SQL().QueryRowContext(ctx, "SELECT expires FROM auth_session WHERE digest = ?", digest).Scan(&expires)
	return expires, err
}

// Account changes, revocation and rotation must share one transaction.
func (s *Service) commitSession(ctx context.Context, o owner, change bool, previous, digest []byte, expires int64) error {
	tx, err := s.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	switch {
	case change:
		// 校验密码期间可能已经注销。更新时再次检查会话及账号版本。
		err = tx.QueryRowContext(ctx, `
			UPDATE auth_owner SET salt = ?, password_hash = ?, version = version + 1
			WHERE version = ? AND EXISTS (
				SELECT 1 FROM auth_session WHERE digest = ? AND expires > ?
			) RETURNING version`, o.salt, o.hash, o.version, previous, time.Now().UnixMilli()).Scan(&o.version)
	case o.version == 0:
		err = tx.QueryRowContext(ctx, `
			INSERT INTO auth_owner(id, username, salt, password_hash, version) VALUES ('owner', ?, ?, ?, 1)
			ON CONFLICT(id) DO NOTHING RETURNING version`, o.name, o.salt, o.hash).Scan(&o.version)
	}
	if err != nil {
		return err
	}
	if change {
		_, err = tx.ExecContext(ctx, "DELETE FROM auth_session")
	} else {
		_, err = tx.ExecContext(ctx, "DELETE FROM auth_session WHERE digest = ? OR expires <= ?", previous, time.Now().UnixMilli())
	}
	if err != nil {
		return err
	}
	var inserted int
	if err := tx.QueryRowContext(ctx, `
		INSERT INTO auth_session(digest, expires)
		SELECT ?, ? FROM auth_owner WHERE version = ? RETURNING 1`,
		digest, expires, o.version).Scan(&inserted); err != nil {
		return err
	}
	if s.stopped() {
		return context.Canceled
	}
	return tx.Commit()
}
