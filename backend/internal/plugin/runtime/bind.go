package runtime

import (
	"log/slog"
	"net/url"

	"github.com/0honus0/nexus-terminal/backend/internal/hostapi"
	"github.com/0honus0/nexus-terminal/backend/internal/infra/httpserver"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/runtime/api"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/store/api"
)

// Bind runs during registration, after the loader has reserved the identity.
// Native plugins use the same namespace and publisher through ABI callbacks.
func (s *Service) Bind(id string, host hostapi.Extensions) *hostapi.AppContext {
	group := s.routes.Group("/" + url.PathEscape(id))
	publisher := newPublisher(s.State, id)
	s.linked = append(s.linked, publisher)
	// Project only the declared methods. A type assertion on a context
	// capability must not hand out the service's lifecycle or namespace factory.
	host.Runtime = struct{ runtimeapi.Runtime }{s}
	host.Snapshot = struct{ storeapi.Snapshot }{s.Storage}
	host.Documents = s.Storage.Documents(id)
	return &hostapi.AppContext{
		ID:      id,
		HTTP:    httpserver.Routes(group),
		WS:      group.Sockets(),
		State:   publisher,
		Storage: struct{ storeapi.Storage }{s.Storage.Namespace(id)},
		RPC:     &linkedRPC{service: s, id: id},
		Log:     slog.Default().With("source", id),
		Host:    host,
	}
}
