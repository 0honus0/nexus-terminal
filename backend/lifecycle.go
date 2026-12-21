package backend

import (
	"context"
	"net/http"

	"github.com/0honus0/nexus-terminal/backend/internal/infra/httpserver"
	"github.com/0honus0/nexus-terminal/backend/internal/infra/sqlite"
	"github.com/0honus0/nexus-terminal/backend/internal/system/module"
)

type application struct {
	routes   httpserver.Router
	database *sqlite.Database
	life     module.Lifecycle
}

func (a *application) prepare(ctx context.Context, protect func(http.Handler) http.Handler, static http.Handler) (http.Handler, error) {
	handler, err := a.routes.Build(protect, static)
	if err != nil {
		return nil, err
	}
	if err := a.database.Initialize(ctx); err != nil {
		return nil, err
	}
	if err := a.life.Start(ctx); err != nil {
		return nil, err
	}
	return handler, nil
}
