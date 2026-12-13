// Package auth manages the host's single owner and persistent browser sessions.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"errors"
	"net/http"
	"runtime/debug"
	"sync"
	"time"

	"github.com/0honus0/nexus-terminal/internal/platform/web"
	"golang.org/x/crypto/scrypt"
)

const schema = `
CREATE TABLE IF NOT EXISTS auth_owner (
	id TEXT PRIMARY KEY NOT NULL CHECK (id = 'owner'),
	username TEXT NOT NULL,
	salt BLOB NOT NULL,
	password_hash BLOB NOT NULL,
	version INTEGER NOT NULL CHECK (version > 0)
);
CREATE TABLE IF NOT EXISTS auth_session (
	digest BLOB PRIMARY KEY NOT NULL,
	expires INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS auth_session_expires ON auth_session(expires);
`

type Service struct {
	DB            *sql.DB
	SecureCookies bool
	Origin        func(*http.Request) string
	AuthActive    func(id string) bool
	AuthReady     func(ctx context.Context, id, origin string) bool
	AuthLastReady func(id, origin string) bool
	AuthCall      func(ctx context.Context, id string, input []byte) ([]byte, error)
	pluginLimiter rateLimiter

	limiter rateLimiter
	queue   chan struct{}
	compute chan struct{}
	closed  chan struct{}
	mu      sync.Mutex
	watches map[string]*watch
	probes  sync.WaitGroup
}

func (s *Service) Init(ctx context.Context) error {
	if _, err := s.DB.ExecContext(ctx, schema); err != nil {
		return err
	}
	s.queue = make(chan struct{}, 2)
	s.compute = make(chan struct{}, 1)
	s.closed = make(chan struct{})
	s.watches = make(map[string]*watch)
	return nil
}

func (s *Service) Close() {
	s.mu.Lock()
	if s.closed != nil && !s.stopped() {
		close(s.closed)
		s.revokeAllLocked()
	}
	s.mu.Unlock()
	// A native status probe may outlive the HTTP deadline. Do not hold the
	// session lock while waiting for callbacks to finish.
	s.probes.Wait()
}

func (s *Service) stopped() bool {
	select {
	case <-s.closed:
		return true
	default:
		return false
	}
}

const (
	initializeRoute = "POST /api/auth/initialize"
	passwordRoute   = "POST /api/auth/password"
	pluginRoute     = "POST /api/auth/plugins/{plugin}/{method}/{step}"
)

func (s *Service) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/auth/state", s.state)
	mux.HandleFunc(initializeRoute, s.password)
	mux.HandleFunc("POST /api/auth/login", s.password)
	mux.HandleFunc(passwordRoute, s.password)
	mux.HandleFunc("POST /api/auth/logout", s.logout)
	mux.HandleFunc(pluginRoute, s.pluginLogin)
}

type account struct {
	ID       string `json:"id"`
	Username string `json:"username"`
}

func (s *Service) state(w http.ResponseWriter, r *http.Request) {
	if r.URL.RawQuery != "" {
		web.Fail(w, http.StatusBadRequest, "HTTP_INVALID_REQUEST")
		return
	}
	var name string
	var expires int64
	err := s.DB.QueryRowContext(r.Context(), `
		SELECT username, COALESCE(expires, 0)
		FROM auth_owner LEFT JOIN auth_session ON digest = ?`, sessionDigest(r)).Scan(&name, &expires)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		web.Fail(w, http.StatusInternalServerError, "HTTP_INTERNAL_ERROR")
		return
	}
	var current *account
	if expires > time.Now().UnixMilli() {
		current = &account{"owner", name}
	}
	web.JSON(w, map[string]any{
		"initialized": err == nil,
		"account":     current,
		"methods":     s.methods(r, err == nil),
	})
}

type owner struct {
	name       string
	salt, hash []byte
	version    int64
}

func passwordHash(password string, salt []byte) ([]byte, error) {
	key, err := scrypt.Key([]byte(password), salt, 1<<17, 8, 1, 32)
	// 空闲宿主可能长时间不再触发 GC。在下一次口令计算开始前归还
	// 128 MiB 临时内存，避免连续登录或修改密码时同时驻留两份。
	debug.FreeOSMemory()
	return key, err
}

func (s *Service) password(w http.ResponseWriter, r *http.Request) {
	if r.Pattern == passwordRoute && !s.Authenticated(r) {
		web.Fail(w, http.StatusUnauthorized, "AUTH_REQUIRED")
		return
	}
	if !s.limiter.allow(w, r) {
		return
	}
	var input map[string]string
	if !web.Decode(w, r, &input) {
		return
	}
	first, second := "username", "password"
	if r.Pattern == passwordRoute {
		first, second = "currentPassword", "newPassword"
	}
	if len(input) != 2 || input[first] == "" || input[second] == "" || r.URL.RawQuery != "" {
		web.Fail(w, http.StatusBadRequest, "HTTP_INVALID_REQUEST")
		return
	}

	// 每次 scrypt 占用 128 MiB，只允许一次计算和一个排队请求。
	select {
	case s.queue <- struct{}{}:
		defer func() { <-s.queue }()
	default:
		web.Fail(w, http.StatusTooManyRequests, "AUTH_BUSY")
		return
	}
	ctx := r.Context()
	select {
	case s.compute <- struct{}{}:
		defer func() { <-s.compute }()
	case <-s.closed:
		web.Fail(w, http.StatusServiceUnavailable, "HTTP_ROUTE_CLOSED")
		return
	case <-ctx.Done():
		return
	}

	if s.stopped() {
		web.Fail(w, http.StatusServiceUnavailable, "HTTP_ROUTE_CLOSED")
		return
	}
	s.applyPassword(w, r, input)
}

func (s *Service) applyPassword(w http.ResponseWriter, r *http.Request, input map[string]string) {
	initialize := r.Pattern == initializeRoute
	change := r.Pattern == passwordRoute
	ctx := r.Context()
	var o owner
	err := s.DB.QueryRowContext(ctx,
		"SELECT username, salt, password_hash, version FROM auth_owner WHERE id = 'owner'",
	).Scan(&o.name, &o.salt, &o.hash, &o.version)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		web.Fail(w, http.StatusInternalServerError, "HTTP_INTERNAL_ERROR")
		return
	}
	if initialize {
		if err == nil {
			web.Fail(w, http.StatusConflict, "AUTH_ALREADY_INITIALIZED")
			return
		}
		o.name = input["username"]
	} else {
		password := input["password"]
		if change {
			password = input["currentPassword"]
		}
		if err != nil || !o.verify(password) || (!change && o.name != input["username"]) {
			web.Fail(w, http.StatusUnauthorized, "AUTH_INVALID_CREDENTIALS")
			return
		}
	}
	if ctx.Err() != nil {
		return
	}
	if initialize || change {
		next := input["password"]
		if change {
			next = input["newPassword"]
		}
		o.salt = make([]byte, 32)
		rand.Read(o.salt)
		o.hash, err = passwordHash(next, o.salt)
		if err != nil {
			web.Fail(w, http.StatusInternalServerError, "HTTP_INTERNAL_ERROR")
			return
		}
	}
	if err := s.establish(w, r, o, change); err != nil {
		sessionFailure(w, r, err)
		return
	}
	switch {
	case initialize:
		web.JSONStatus(w, http.StatusCreated, account{"owner", o.name})
	case change:
		w.WriteHeader(http.StatusNoContent)
	default:
		web.JSON(w, account{"owner", o.name})
	}
}

func (o owner) verify(password string) bool {
	hash, err := passwordHash(password, o.salt)
	return err == nil && subtle.ConstantTimeCompare(hash, o.hash) == 1
}
