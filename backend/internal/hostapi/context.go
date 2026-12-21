// Package hostapi assembles the instance context. Each service owns its contract.
package hostapi

import (
	"log/slog"

	"github.com/0honus0/nexus-terminal/backend/internal/infra/httpserver/api"
	"github.com/0honus0/nexus-terminal/backend/internal/infra/sqlite/api"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/registry/api"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/runtime/api"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/store/api"
)

type AppContext struct {
	ID      string
	HTTP    httpapi.Routes
	WS      httpapi.Sockets
	State   State
	Storage storeapi.Storage
	RPC     runtimeapi.RPC
	Log     *slog.Logger
	Host    Extensions
}

type State interface {
	Publish(topic string, value any)
}

// Extensions stay in process. They are never serialized through the native ABI.
type Extensions struct {
	DB        sqliteapi.Database
	Client    httpapi.Client
	Plugins   registryapi.Registry
	Runtime   runtimeapi.Runtime
	Snapshot  storeapi.Snapshot
	Documents storeapi.Documents
}
