package backend

import (
	"context"
	"net/http"

	"github.com/0honus0/nexus-terminal/backend/internal/infra/httpserver"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/loader"
	"github.com/0honus0/nexus-terminal/backend/internal/system/auth"
	"github.com/0honus0/nexus-terminal/backend/internal/system/module"
	"github.com/0honus0/nexus-terminal/backend/internal/system/state"
)

func (app *application) start(ctx context.Context, config configuration) (http.Handler, error) {
	accounts := new(auth.Service)
	hub := new(state.Hub)
	registerHostRoutes(app.routes.Public())
	routes := app.routes.Group(apiRoot)
	host := &module.Registrar{
		Database: app.database,
		Life:     &app.life,
		Context: module.Context{
			Public:        app.routes.Public(),
			Auth:          accounts,
			State:         hub,
			HTTP:          routes,
			WS:            routes.Sockets(),
			Directory:     config.Directory,
			PublicOrigin:  config.PublicOrigin,
			SecureCookies: config.origin.Scheme == "https",
		},
	}
	if err := host.Register(ctx, accounts, hub); err != nil {
		return nil, err
	}
	if err := loader.Register(ctx, host); err != nil {
		return nil, err
	}
	return app.prepare(ctx, accounts.RequireSession, httpserver.StaticHandler{Files: config.StaticFiles, IndexRoute: desktopRoute})
}
