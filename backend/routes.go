package backend

import (
	"net/http"
	"strings"

	"github.com/0honus0/nexus-terminal/backend/internal/infra/httpserver"
)

const apiRoot = "/api"
const healthPath = "/healthz"

// The probe remains available to local supervisors behind a public proxy.
func probe(r *http.Request) bool {
	return r.Method == http.MethodGet && r.URL.EscapedPath() == healthPath
}

func registerHostRoutes(public httpserver.Registrar) {
	public.HandleFunc("GET "+healthPath, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	public.HandleFunc(apiRoot+"/", func(w http.ResponseWriter, _ *http.Request) {
		httpserver.Fail(w, http.StatusNotFound, "HTTP_NOT_FOUND")
	})
}

func desktopRoute(path string) bool {
	return path == "/login" || strings.HasPrefix(path, "/login/")
}
