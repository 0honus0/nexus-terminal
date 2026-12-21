// Package httpapi is the scoped HTTP contract for application handlers.
package httpapi

import (
	"context"
	"net/http"
	"net/url"
)

// Request is valid for the duration of a handler. Decode writes the protocol
// error on failure. The handler must return without sending a second response.
type Request interface {
	Context() context.Context
	PathValue(string) string
	Query() url.Values
	Decode(any) bool
	DecodeLimit(any, int64) bool
	JSON(any)
	JSONStatus(int, any)
	Fail(int, string)
	FailWithDetails(int, string, any)
	NoContent()
}

type Handler func(Request)

type Routes interface {
	Group(string) Routes
	GET(string, Handler)
	POST(string, Handler)
	PUT(string, Handler)
	PATCH(string, Handler)
	DELETE(string, Handler)
}

type Sockets interface {
	Register(string, http.HandlerFunc)
}

type Client interface {
	Do(*http.Request) (*http.Response, error)
}
