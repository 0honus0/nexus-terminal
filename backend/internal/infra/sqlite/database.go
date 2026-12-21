// Package sqlite owns the host connection pool and transactional schema setup.
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/sqlitedialect"
	_ "modernc.org/sqlite"
)

type initializer struct {
	name string
	run  func(context.Context, bun.Tx) error
}

// Database has a single owner. Registration and initialization run on the
// startup goroutine before the pool is shared with request handlers.
type Database struct {
	orm          *bun.DB
	initializers []initializer
	sealed       bool
}

func Open(ctx context.Context, path string) (*Database, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	file, err := os.OpenFile(absolute, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := file.Close(); err != nil {
		return nil, err
	}
	dsn := url.URL{
		Scheme:   "file",
		Path:     filepath.ToSlash(absolute),
		RawQuery: "_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_txlock=immediate",
	}
	pool, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, err
	}
	pool.SetMaxOpenConns(1)
	var mode string
	if err := pool.QueryRowContext(ctx, "PRAGMA journal_mode=WAL").Scan(&mode); err != nil {
		return nil, errors.Join(err, pool.Close())
	}
	if !strings.EqualFold(mode, "wal") {
		return nil, errors.Join(fmt.Errorf("sqlite: expected WAL journal mode, got %q", mode), pool.Close())
	}
	return &Database{orm: bun.NewDB(pool, sqlitedialect.New())}, nil
}

// SQL exposes the same pool to modules using database/sql transactions.
func (db *Database) SQL() *sql.DB { return db.orm.DB }

func (db *Database) Close() error { return db.orm.Close() }

// Scope binds the initializer name. Trusted modules share the same ORM and
// connection pool. The name does not grant or restrict table access.
type Scope struct {
	database *Database
	name     string
}

func (db *Database) Scope(name string) *Scope {
	return &Scope{database: db, name: name}
}

// SQL keeps secrets and binary payloads driver-bound without ORM interpolation.
func (s *Scope) SQL() *sql.DB { return s.database.SQL() }

func (s *Scope) ORM() *bun.DB { return s.database.orm }

// Register schedules the module's schema step in declaration order.
// The callback must use tx exclusively, including reads on the same database.
func (s *Scope) Register(run func(context.Context, bun.Tx) error) error {
	db, name := s.database, s.name
	if db.sealed {
		return errors.New("sqlite: schema registration is closed")
	}
	if strings.TrimSpace(name) == "" || run == nil {
		return errors.New("sqlite: invalid initializer")
	}
	for _, step := range db.initializers {
		if step.name == name {
			return fmt.Errorf("sqlite: duplicate initializer %q", name)
		}
	}
	db.initializers = append(db.initializers, initializer{name, run})
	return nil
}

// Initialize commits all schemas together. A failed startup discards this
// instance, so partially executed callbacks are never replayed.
func (db *Database) Initialize(ctx context.Context) error {
	if db.sealed {
		return errors.New("sqlite: initialization already attempted")
	}
	db.sealed = true
	steps := db.initializers
	db.initializers = nil
	return db.orm.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		for _, step := range steps {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := step.run(ctx, tx); err != nil {
				return fmt.Errorf("sqlite: initialize %q: %w", step.name, err)
			}
		}
		return ctx.Err()
	})
}
