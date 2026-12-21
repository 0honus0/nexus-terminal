// Package backend serves the desktop and its built-in services on a caller-owned address.
package backend

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/0honus0/nexus-terminal/backend/internal/app/backup"
	"github.com/0honus0/nexus-terminal/backend/internal/app/marketplace"
	"github.com/0honus0/nexus-terminal/backend/internal/app/settings"
	"github.com/0honus0/nexus-terminal/backend/internal/platform/auth"
	"github.com/0honus0/nexus-terminal/backend/internal/platform/state"
	"github.com/0honus0/nexus-terminal/backend/internal/platform/storage"
	"github.com/0honus0/nexus-terminal/backend/internal/platform/web"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/assets"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/runtime"
	_ "modernc.org/sqlite"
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
	origin, err := url.Parse(h.PublicOrigin)
	if err != nil || h.PublicOrigin != "" && (origin.Scheme != "http" && origin.Scheme != "https" || origin.Hostname() == "" || h.PublicOrigin != origin.Scheme+"://"+origin.Host) {
		return errors.New("PUBLIC_ORIGIN_INVALID")
	}
	if h.Directory == "" {
		return errors.New("DATA_DIRECTORY_REQUIRED")
	}
	dir, err := filepath.Abs(h.Directory)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	// Protect the Node deployment from accidentally sharing a package directory.
	if _, e := os.Stat(filepath.Join(dir, "nexus.sqlite")); !errors.Is(e, os.ErrNotExist) {
		return errors.New("DATA_DIRECTORY_IN_USE")
	}
	file := filepath.Join(dir, "host.sqlite")
	dbFile, err := os.OpenFile(file, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	if err = dbFile.Close(); err != nil {
		return err
	}
	dsn := url.URL{Scheme: "file", Path: filepath.ToSlash(file), RawQuery: "_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_txlock=immediate"}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	db.SetMaxOpenConns(1)
	if _, err = db.ExecContext(ctx, "PRAGMA journal_mode=WAL"); err != nil {
		return err
	}

	accounts := &auth.Service{DB: db, SecureCookies: origin.Scheme == "https"}
	hub := &state.Hub{SessionDone: accounts.SessionDone}
	prefs := &settings.Service{DB: db, Publish: hub.Publish}
	records := &storage.Service{DB: db, KeyPath: filepath.Join(dir, "backend.key")}
	files := &assets.Store{Directory: filepath.Join(dir, "packages")}
	backends := &runtime.Service{Storage: records, Directory: filepath.Join(dir, ".shadow"), Publish: hub.Publish,
		SessionDone: accounts.SessionDone, SessionID: accounts.SessionID,
		Username: accounts.Username, PublicOrigin: h.PublicOrigin, Revoke: hub.Revoke}
	plugins := &marketplace.Service{DB: db, Publish: hub.Publish, Builtins: []string{marketplace.PluginID, settings.PluginID, backup.PluginID}, Assets: files, Backends: backends}
	backups := &backup.Service{DB: db, Settings: prefs, Publish: hub.Publish, Market: plugins, Storage: records}
	accounts.LoginMethods = plugins.LoginMethods
	accounts.Origin = func(r *http.Request) string { return web.RequestOrigin(r, h.PublicOrigin) }
	plugins.AuthReady = func(ctx context.Context, provider auth.LoginProvider) bool {
		return provider.ReadyAt(ctx, h.PublicOrigin)
	}
	backends.RefreshAuth = plugins.RefreshAuth
	backends.CleanupChanged = plugins.PublishCleanup
	if err = accounts.Init(ctx); err != nil {
		return fmt.Errorf("auth: %w", err)
	}
	defer accounts.Close()
	defer hub.Close()
	if err = prefs.Init(ctx); err != nil {
		return fmt.Errorf("settings: %w", err)
	}
	for _, m := range []interface {
		Init(context.Context) error
		Close()
	}{files, backends, plugins} {
		if err = m.Init(ctx); err != nil {
			return fmt.Errorf("%T: %w", m, err)
		}
		defer m.Close()
	}
	defer backups.Close()
	if err = ctx.Err(); err != nil {
		return err
	}
	protected := http.NewServeMux()
	hub.Register(protected)
	prefs.Register(protected)
	backups.Register(protected)

	plugins.Register(protected)
	backends.Register(protected)

	public := http.NewServeMux()
	accounts.Register(public)
	plugins.RegisterPublic(public, accounts.Authenticated)
	public.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		if _, pattern := protected.Handler(r); pattern == "" {
			web.Fail(w, 404, "HTTP_NOT_FOUND")
			return
		}
		if !accounts.Authenticated(r) {
			web.Fail(w, 401, "AUTH_REQUIRED")
			return
		}
		protected.ServeHTTP(w, r)
	})
	public.Handle("/", web.StaticHandler{Files: h.StaticFiles})
	requests, stop := context.WithCancel(ctx)
	defer stop()
	srv := &http.Server{
		Handler:           web.OriginPolicy{Next: public, Public: origin},
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 90 * time.Second, IdleTimeout: 90 * time.Second,
		MaxHeaderBytes: 64 << 10,
		BaseContext:    func(net.Listener) context.Context { return requests },
	}
	ready := make(chan error, 1)
	go func() { ready <- srv.Serve(listener) }()
	address := "http://" + listener.Addr().String()
	if h.PublicOrigin != "" {
		address = h.PublicOrigin
	}
	slog.Info("HTTP_LISTENING", "origin", address)
	select {
	case err = <-ready:
		ready = nil
	case <-ctx.Done():
	}
	// A listener failure leaves accepted connections alive. Signal the
	// handlers and drain them before closing any of their dependencies.
	stop()
	shutdown, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if e := srv.Shutdown(shutdown); e != nil {
		err = errors.Join(err, e, srv.Close())
	}
	if ready != nil {
		if e := <-ready; !errors.Is(e, http.ErrServerClosed) {
			err = errors.Join(err, e)
		}
	}
	return err
}
