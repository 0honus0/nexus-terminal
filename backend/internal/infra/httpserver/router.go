package httpserver

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// Registrar accepts standard net/http patterns, including wildcard routes.
// A module can declare its handlers without owning the underlying ServeMux.
type Registrar interface {
	HandleFunc(pattern string, handler func(http.ResponseWriter, *http.Request))
}

type route struct {
	pattern string
	handler http.HandlerFunc
	public  bool
	socket  bool
}

// Router collects declarations during startup. Build seals the list and
// checks public and protected routes together within each protocol.
type Router struct {
	routes []route
	sealed bool
	err    error
}

func (r *Router) HandleFunc(pattern string, handler func(http.ResponseWriter, *http.Request)) {
	r.add(route{pattern: pattern, handler: handler})
}

func (r *Router) add(entry route) {
	if r.sealed {
		panic("httpserver: registration after Build")
	}
	r.routes = append(r.routes, entry)
}

type publicRoutes struct{ router *Router }

func (p publicRoutes) HandleFunc(pattern string, handler func(http.ResponseWriter, *http.Request)) {
	p.router.add(route{pattern: pattern, handler: handler, public: true})
}

// Public is available to the host only. Ordinary module groups are protected.
func (r *Router) Public() Registrar { return publicRoutes{r} }

// Group registers paths below a prefix selected by the host.
type Group struct {
	prefix string
	router *Router
}

func (r *Router) Group(prefix string) *Group {
	return &Group{prefix: strings.TrimSuffix(prefix, "/"), router: r}
}

func (g *Group) path(relative string) string {
	if g.router.err == nil && relative != "" && !strings.HasPrefix(relative, "/") {
		g.router.err = fmt.Errorf("httpserver: expected a slash before %q under %q", relative, g.prefix)
	}
	return g.prefix + relative
}

func (g *Group) Group(relative string) *Group {
	return g.router.Group(g.path(relative))
}

func (g *Group) handle(method, path string, handler http.HandlerFunc) {
	g.router.HandleFunc(method+" "+g.path(path), handler)
}

// Any registers the HTTP side of a dispatcher that handles multiple methods.
func (g *Group) Any(path string, handler http.HandlerFunc) {
	g.router.HandleFunc(g.path(path), handler)
}

// SocketGroup uses the same prefix and access policy as its HTTP group.
// Upgrade requests have a separate ServeMux so they never reach HTTP handlers.
type SocketGroup struct{ group *Group }

func (g *Group) Sockets() *SocketGroup { return &SocketGroup{group: g} }

func (s *SocketGroup) Register(path string, handler http.HandlerFunc) {
	g := s.group
	g.router.add(route{pattern: "GET " + g.path(path), handler: handler, socket: true})
}

func (g *Group) GET(path string, handler http.HandlerFunc) {
	g.handle(http.MethodGet, path, handler)
}

func (g *Group) POST(path string, handler http.HandlerFunc) {
	g.handle(http.MethodPost, path, handler)
}

func (g *Group) PUT(path string, handler http.HandlerFunc) {
	g.handle(http.MethodPut, path, handler)
}

func (g *Group) PATCH(path string, handler http.HandlerFunc) {
	g.handle(http.MethodPatch, path, handler)
}

func (g *Group) DELETE(path string, handler http.HandlerFunc) {
	g.handle(http.MethodDelete, path, handler)
}

// Build returns a complete handler or an error before any request is served.
// The host supplies the access policy and the non-API fallback.
func (r *Router) Build(protect func(http.Handler) http.Handler, fallback http.Handler) (http.Handler, error) {
	if r.sealed {
		return nil, errors.New("httpserver: router already built")
	}
	r.sealed = true
	if r.err != nil {
		return nil, r.err
	}
	if protect == nil || fallback == nil {
		return nil, errors.New("httpserver: missing access policy or fallback")
	}
	mux := http.NewServeMux()
	sockets := http.NewServeMux()
	notFound := func(w http.ResponseWriter, _ *http.Request) { Fail(w, http.StatusNotFound, "HTTP_NOT_FOUND") }
	sockets.HandleFunc("/", notFound)
	mux.Handle("/", fallback)
	for _, entry := range r.routes {
		if entry.handler == nil {
			return nil, fmt.Errorf("httpserver: nil handler for %q", entry.pattern)
		}
		var handler http.Handler = entry.handler
		if !entry.public {
			handler = protect(handler)
		}
		target := mux
		if entry.socket {
			target = sockets
		}
		if err := install(target, entry.pattern, handler); err != nil {
			return nil, err
		}
	}
	r.routes = nil
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			sockets.ServeHTTP(w, r)
			return
		}
		mux.ServeHTTP(w, r)
	}), nil
}

// ServeMux reports invalid and overlapping patterns by panicking. Limit the
// conversion to the registration call, never to middleware or request handling.
func install(mux *http.ServeMux, pattern string, handler http.Handler) (err error) {
	defer func() {
		if cause := recover(); cause != nil {
			err = fmt.Errorf("httpserver: register %q: %v", pattern, cause)
		}
	}()
	mux.Handle(pattern, handler)
	return nil
}
