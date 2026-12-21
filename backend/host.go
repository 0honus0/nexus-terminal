// Package backend serves the desktop and its built-in services on a caller-owned address.
package backend

//go:generate node ../scripts/link-builtins.mjs

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"path/filepath"

	"github.com/0honus0/nexus-terminal/backend/internal/infra/httpserver"
	"github.com/0honus0/nexus-terminal/backend/internal/infra/sqlite"
)

// Host owns the SQLite database and the modules for the duration of Serve.
// Use a dedicated empty directory for each new installation.
type Host struct {
	Directory    string
	StaticFiles  fs.FS
	PublicOrigin string
}

// Serve takes ownership of listener even on startup failure. Cancellation drains
// HTTP handlers and closes subscriptions before releasing persistent resources.
func (h Host) Serve(ctx context.Context, listener net.Listener) (err error) {
	defer listener.Close()
	config, err := h.configure()
	if err != nil {
		return err
	}
	database, err := sqlite.Open(ctx, filepath.Join(config.Directory, "host.sqlite"))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, database.Close()) }()

	app := application{database: database}
	defer app.life.Close()
	handler, err := app.start(ctx, config)
	if err != nil {
		return err
	}
	address := "http://" + listener.Addr().String()
	if h.PublicOrigin != "" {
		address = h.PublicOrigin
	}
	slog.Info("HTTP_LISTENING", "origin", address)
	return httpserver.Serve(ctx, listener, httpserver.OriginPolicy{Next: handler, Public: config.origin, ProtectedPrefix: apiRoot + "/", Exempt: probe})
}
