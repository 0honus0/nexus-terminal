// Package nexus connects a Go backend to the Nexus native ABI.
package nexus

import (
	"bytes"
	"encoding/json"
	"io"
	"sync"
)

// Storage and Host calls are scoped to one plugin invocation.
type Storage interface {
	Get(key string) (any, error)
	Set(key string, value any) error
}

type Request struct {
	Method  string            `json:"method"`
	Path    string            `json:"path"`
	Query   map[string]string `json:"query"`
	Body    map[string]any    `json:"body"`
	Origin  string            `json:"origin,omitempty"`
	Session string            `json:"session,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Data    []byte            `json:"data,omitempty"`
	Upload  string            `json:"upload,omitempty"`
}

type Response struct {
	Status        int               `json:"status"`
	Body          any               `json:"body"`
	Data          []byte            `json:"data,omitzero"`
	Headers       map[string]string `json:"headers,omitempty"`
	Stream        string            `json:"stream,omitempty"`
	ChallengeID   string            `json:"challengeId,omitempty"`
	Authenticated bool              `json:"authenticated,omitempty"`
}

func Problem(status int, code string) Response {
	return Response{Status: status, Body: map[string]string{"code": code}}
}

type SocketRequest struct {
	ID      string            `json:"id"`
	Event   string            `json:"event"`
	Path    string            `json:"path"`
	Session string            `json:"session"`
	Origin  string            `json:"origin"`
	Query   map[string]string `json:"query"`
	Data    []byte            `json:"data,omitempty"`
	Binary  bool              `json:"binary,omitempty"`
	Code    int               `json:"code,omitempty"`
}

type Frame struct {
	Data   []byte `json:"data"`
	Binary bool   `json:"binary,omitempty"`
}

type SocketResponse struct {
	Frames      []Frame `json:"frames,omitempty"`
	Close       int     `json:"close,omitempty"`
	PollAfterMS int64   `json:"pollAfterMs,omitempty"`
}

type StreamRequest struct {
	ID    string `json:"id"`
	Event string `json:"event"`
}

type StreamResponse struct {
	Data  []byte `json:"data,omitempty"`
	Done  bool   `json:"done,omitempty"`
	Error string `json:"error,omitempty"`
}

type Handler func(Storage, Request) Response
type RPCHandler func(Storage, string, map[string]any) Response

type backend struct {
	mu             sync.Mutex
	name, version  string
	handle         Handler
	login          Handler
	ready          func(Storage, string) bool
	rpc            RPCHandler
	socket         func(Storage, SocketRequest) SocketResponse
	stream         func(Storage, StreamRequest) StreamResponse
	onTick, onStop func(Storage)
	shutdown       func()
}

var instance backend

// Registration is completed inside the plugin's init, before the first call.
// Pass nil for a provider without public routes.
func RegisterHTTP(manifest []byte, handle Handler) {
	var pkg struct{ Name, Version string }
	if json.Unmarshal(manifest, &pkg) != nil || pkg.Name == "" || pkg.Version == "" {
		return
	}
	instance.name, instance.version, instance.handle = pkg.Name, pkg.Version, handle
}

// RegisterLogin supplies the two isolated hooks for a manifest login declaration.
func RegisterLogin(ready func(Storage, string) bool, handle Handler) {
	instance.ready, instance.login = ready, handle
}

func RegisterRPC(fn RPCHandler) { instance.rpc = fn }

func RegisterWS(fn func(Storage, SocketRequest) SocketResponse) { instance.socket = fn }

func RegisterStream(fn func(Storage, StreamRequest) StreamResponse) { instance.stream = fn }

func RegisterTick(fn func(Storage)) { instance.onTick = fn }

func OnStop(fn func(Storage)) { instance.onStop = fn }

func OnShutdown(fn func()) { instance.shutdown = fn }

func (b *backend) registration() any {
	methods := []string{}
	for _, entry := range []struct {
		name    string
		enabled bool
	}{
		{"login.status", b.ready != nil}, {"login.handle", b.login != nil},
		{"http.handle", b.handle != nil}, {"rpc.handle", b.rpc != nil}, {"ws.handle", b.socket != nil}, {"stream.handle", b.stream != nil},
		{"plugin.tick", b.onTick != nil}, {"plugin.stop", b.onStop != nil},
	} {
		if entry.enabled {
			methods = append(methods, entry.name)
		}
	}
	return map[string]any{"schemaVersion": 1, "pluginId": b.name, "version": b.version, "methods": methods}
}

func (b *backend) dispatch(method string, input []byte) []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	host := &storage{}
	defer host.close()
	decode := func(target any) bool {
		dec := json.NewDecoder(bytes.NewReader(input))
		dec.DisallowUnknownFields()
		return dec.Decode(target) == nil && dec.Decode(new(any)) == io.EOF
	}
	var result any
	switch {
	case method == "plugin.register":
		result = b.registration()
	case method == "login.status" && b.ready != nil:
		var req struct {
			Origin *string `json:"origin"`
		}
		if !decode(&req) || req.Origin == nil {
			return nil
		}
		result = Response{Status: 200, Body: map[string]bool{"ready": b.ready(host, *req.Origin)}}
	case method == "login.handle" && b.login != nil, method == "http.handle" && b.handle != nil:
		var req Request
		if !decode(&req) || req.Method == "" || req.Path == "" {
			result = Problem(400, "HTTP_INVALID_REQUEST")
		} else {
			handle := b.handle
			if method == "login.handle" {
				handle = b.login
			}
			result = handle(host, req)
		}
	case method == "rpc.handle" && b.rpc != nil:
		var req struct {
			Method string         `json:"method"`
			Input  map[string]any `json:"input"`
		}
		if !decode(&req) || req.Method == "" {
			return nil
		}
		if req.Input == nil {
			req.Input = map[string]any{}
		}
		result = b.rpc(host, req.Method, req.Input)
	case method == "ws.handle" && b.socket != nil:
		var req SocketRequest
		if !decode(&req) || req.ID == "" {
			return nil
		}
		result = b.socket(host, req)
	case method == "stream.handle" && b.stream != nil:
		var req StreamRequest
		if !decode(&req) || req.ID == "" {
			return nil
		}
		result = b.stream(host, req)
	case method == "plugin.tick" && b.onTick != nil:
		b.onTick(host)
		result = struct{}{}
	case method == "plugin.stop" && b.onStop != nil:
		b.onStop(host)
		result = struct{}{}
	default:
		return nil
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return nil
	}
	return raw
}
