package registryapi

import (
	"context"
	"database/sql"

	"github.com/0honus0/nexus-terminal/backend/internal/plugin/catalog"
)

// The provider owns durable installation intent. The registry coordinates
// writes with dependency checks, private data and activation.
type Installations interface {
	Load(context.Context) ([]Installation, error)
	Save(context.Context, *sql.Tx, Installation) error
	SetEnabled(context.Context, string, bool) error
	Remove(context.Context, *sql.Tx, string, string, bool) error
	Forget(context.Context, *sql.Tx, string) (bool, error)
	PublishRevision(string)
}

type Installation struct {
	Package  catalog.Manifest
	Source   catalog.Source
	AssetKey string
	Enabled  bool
}

type InstalledSnapshot struct {
	Revision string `json:"revision"`
	Items    []View `json:"items"`
}
