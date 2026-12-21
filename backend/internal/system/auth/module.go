// Package auth manages the host's single owner and persistent browser sessions.
package auth

import (
	"errors"
	"sync"

	"github.com/0honus0/nexus-terminal/backend/internal/infra/sqlite"
	"github.com/0honus0/nexus-terminal/backend/internal/system/auth/login"
	"github.com/0honus0/nexus-terminal/backend/internal/system/module"
)

type Service struct {
	db            *sqlite.Scope
	SecureCookies bool
	PublicOrigin  string
	loginMethods  func() []login.Method
	pluginLimiter rateLimiter

	limiter     rateLimiter
	queue       chan struct{}
	compute     chan struct{}
	closed      chan struct{}
	mu          sync.Mutex
	watches     map[string]*watch
	revocations uint64
	probes      sync.WaitGroup
}

// Register declares public authentication routes and the schema together.
// Only the host supplies the public registrar. Password changes also require a session.
func (*Service) ID() string { return "system/auth" }

func (s *Service) Register(app *module.Context) error {
	if app == nil {
		return errors.New("auth: system context required")
	}
	routes, db := app.Public, app.DB

	if routes == nil || db == nil {
		return errors.New("auth: HTTP and database required")
	}
	if s.db != nil || s.stopped() {
		return errors.New("auth: already registered")
	}
	if err := db.Register(initSchema); err != nil {
		return err
	}
	s.db = db
	s.SecureCookies = app.SecureCookies
	s.PublicOrigin = app.PublicOrigin
	s.registerHTTP(routes)
	s.queue = make(chan struct{}, 2)
	s.compute = make(chan struct{}, 1)
	s.closed = make(chan struct{})
	s.watches = make(map[string]*watch)
	return nil
}

func (s *Service) Close() {
	s.mu.Lock()
	if s.closed == nil {
		s.closed = make(chan struct{})
	}
	if !s.stopped() {
		close(s.closed)
		s.loginMethods = nil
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

// RegisterLogins attaches one live source of activated providers. The source
// takes its own snapshot, so changes do not require rebuilding HTTP routes.
func (s *Service) RegisterLogins(source func() []login.Method) (func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case source == nil:
		return nil, errors.New("auth: missing login source")
	case s.stopped():
		return nil, errors.New("auth: service closed")
	case s.loginMethods != nil:
		return nil, errors.New("auth: login source already registered")
	}
	s.loginMethods = source
	return sync.OnceFunc(func() {
		s.mu.Lock()
		s.loginMethods = nil
		s.mu.Unlock()
	}), nil
}
