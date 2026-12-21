package httpserver

import (
	"context"
	"net/http"
	"net/url"

	"github.com/0honus0/nexus-terminal/backend/internal/infra/httpserver/api"
)

// Routes adapts an already protected group. The plugin cannot leave its prefix
// or access the public router, even when it creates a nested group.
func Routes(group *Group) httpapi.Routes {
	return routes{group}
}

type routes struct{ group *Group }

func (r routes) Group(path string) httpapi.Routes       { return Routes(r.group.Group(path)) }
func (r routes) GET(path string, fn httpapi.Handler)    { r.group.GET(path, Handle(fn)) }
func (r routes) POST(path string, fn httpapi.Handler)   { r.group.POST(path, Handle(fn)) }
func (r routes) PUT(path string, fn httpapi.Handler)    { r.group.PUT(path, Handle(fn)) }
func (r routes) PATCH(path string, fn httpapi.Handler)  { r.group.PATCH(path, Handle(fn)) }
func (r routes) DELETE(path string, fn httpapi.Handler) { r.group.DELETE(path, Handle(fn)) }

func Handle(fn httpapi.Handler) http.HandlerFunc {
	if fn == nil {
		return nil
	}
	return func(w http.ResponseWriter, r *http.Request) {
		fn(exchange{w, r})
	}
}

type exchange struct {
	w http.ResponseWriter
	r *http.Request
}

func (c exchange) Context() context.Context    { return c.r.Context() }
func (c exchange) PathValue(key string) string { return c.r.PathValue(key) }
func (c exchange) Query() url.Values           { return c.r.URL.Query() }
func (c exchange) Decode(dst any) bool         { return Decode(c.w, c.r, dst) }
func (c exchange) DecodeLimit(dst any, limit int64) bool {
	return DecodeLimit(c.w, c.r, dst, limit)
}
func (c exchange) JSON(value any)                   { JSON(c.w, value) }
func (c exchange) JSONStatus(status int, value any) { JSONStatus(c.w, status, value) }
func (c exchange) Fail(status int, code string)     { Fail(c.w, status, code) }
func (c exchange) FailWithDetails(status int, code string, details any) {
	FailWithDetails(c.w, status, code, details)
}
func (c exchange) NoContent() { c.w.WriteHeader(http.StatusNoContent) }
