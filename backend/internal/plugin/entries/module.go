// Package entries serves browser entries. It never decides which plugins
// are public or which login methods are available.
package entries

import (
	"errors"
	"net/http"

	"github.com/0honus0/nexus-terminal/backend/internal/infra/httpserver"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/assets"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/registry/api"
	"github.com/0honus0/nexus-terminal/backend/internal/system/module"
)

type Source interface {
	PublicRevision(string) string
	Prelogin() []registryapi.PreloginEntry
}

type Routes struct {
	Entries Source
	Files   *assets.Store
}

func (*Routes) ID() string { return "plugin/entries" }

func (s *Routes) Register(app *module.Context) error {
	if app == nil || app.Public == nil || app.Auth == nil || s.Entries == nil || s.Files == nil {
		return errors.New("entries: missing capabilities")
	}
	authenticated := app.Auth.Authenticated
	app.Public.HandleFunc("GET "+assets.FrontendBase+"prelogin", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		httpserver.JSON(w, map[string]any{"items": s.Entries.Prelogin()})
	})
	app.Public.HandleFunc("GET "+assets.FrontendBase+"{pluginID}/{revision}/{asset...}", func(w http.ResponseWriter, r *http.Request) {
		revision := s.Entries.PublicRevision(r.PathValue("pluginID"))
		if (revision == "" || revision != r.PathValue("revision")) && !authenticated(r) {
			httpserver.Fail(w, 401, "AUTH_REQUIRED")
			return
		}
		if !s.Files.ServeFrontend(w, r) {
			httpserver.Fail(w, 404, "PLUGIN_FRONTEND_NOT_FOUND")
		}
	})
	return nil
}
