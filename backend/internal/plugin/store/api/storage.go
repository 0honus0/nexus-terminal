// Package storeapi separates private records from transactional snapshots.
package storeapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

var ErrStorageReferenced = errors.New("plugin storage is still referenced")

// Storage is permanently bound to the caller. No operation accepts a namespace.
type Storage interface {
	Get(context.Context, string) (json.RawMessage, error)
	Set(context.Context, string, json.RawMessage) error
	Delete(context.Context, string) error
	Seal(string) (string, error)
	Open(string) (string, error)
	Secret(context.Context, string) (*string, error)
	Commit(context.Context, string, json.RawMessage, string, *string) error
}

type StorageRow struct {
	ID     string `json:"id"`
	Value  string `json:"value"`
	Secret bool   `json:"secret,omitempty"`
}

type Snapshot interface {
	ValidStorage(StorageRow) bool
	ValidReference(consumer, provider string, value json.RawMessage) bool
	WalkReferences(context.Context, *sql.Tx, func(consumer, provider string, value json.RawMessage) error) error
	ClearReferences(context.Context, *sql.Tx, string) error
	RestoreReference(context.Context, *sql.Tx, string, string, json.RawMessage) error
	CheckRestore(context.Context, *sql.Tx) error
	WalkStorage(context.Context, *sql.Tx, string, func(StorageRow) error) error
	ReplaceStorage(context.Context, *sql.Tx, string, []StorageRow) error
}
