package module

import (
	"context"
	"net/http"

	"github.com/0honus0/nexus-terminal/backend/internal/infra/httpserver"
	"github.com/0honus0/nexus-terminal/backend/internal/infra/sqlite"
	"github.com/0honus0/nexus-terminal/backend/internal/system/auth/login"
)

type Sessions interface {
	SessionDone(*http.Request) <-chan struct{}
	SessionID(*http.Request) string
	Username(context.Context) (string, error)
}

type Auth interface {
	Sessions
	Authenticated(*http.Request) bool
	RegisterLogins(func() []login.Method) (func(), error)
	ProviderReady(context.Context, login.Provider) bool
}

type State interface {
	Publish(owner, topic string, value any)
	Revoke(owner, topic string)
}

// Context is the host-facing registration scope. Public endpoints are not
// available in the separate, plugin-facing AppContext.
type Context struct {
	HTTP  *httpserver.Group
	WS    *httpserver.SocketGroup
	DB    *sqlite.Scope
	Auth  Auth
	State State

	Public        httpserver.Registrar
	Directory     string
	PublicOrigin  string
	SecureCookies bool
}

type Service interface {
	ID() string
	Register(*Context) error
}
