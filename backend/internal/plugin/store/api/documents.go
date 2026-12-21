package storeapi

import (
	"context"
	"database/sql"
)

// Document owns one portable document. WithRestore holds the owner's
// write lock through commit, and publishes only after the transaction succeeds.
type Document interface {
	DocumentName() string
	DocumentVersion() int
	Export(context.Context, *sql.Tx) (string, error)
	Validate(string) error
	CheckRestore(context.Context, *sql.Tx) error
	WithRestore(context.Context, string, func(WriteRestore) error) error
}

type WriteRestore func(*sql.Tx) error

// Source binds a document to the owner supplied by the runtime.
type Source struct {
	Owner string
	Document
}

type Documents interface {
	Register(Document) error
	Sources() []Source
}
