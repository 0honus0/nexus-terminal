// Package sqliteapi defines the database operations available in an application scope.
package sqliteapi

import (
	"context"
	"database/sql"
	"errors"

	"github.com/uptrace/bun"
)

type Database interface {
	Register(func(context.Context, bun.Tx) error) error
	SQL() *sql.DB
	ORM() *bun.DB
	CheckReplacement(context.Context, *sql.Tx, string) error
}

var (
	ErrTrigger    = errors.New("restore would fire a trigger")
	ErrForeignKey = errors.New("restore would affect related rows")
)
