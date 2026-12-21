package auth

import (
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/0honus0/nexus-terminal/backend/internal/infra/httpserver"
)

type operation uint8

const (
	initializeOwner operation = iota
	loginPassword
	changePassword
	loginProvider
)

func (s *Service) registerHTTP(routes httpserver.Registrar) {
	routes.HandleFunc("GET /api/auth/state", s.state)
	routes.HandleFunc("POST /api/auth/initialize", s.passwordHandler(initializeOwner))
	routes.HandleFunc("POST /api/auth/login", s.passwordHandler(loginPassword))
	routes.HandleFunc("POST /api/auth/password", s.passwordHandler(changePassword))
	routes.HandleFunc("POST /api/auth/logout", s.logout)
	routes.HandleFunc("POST /api/auth/plugins/{plugin}/{method}/{step}", s.pluginLogin)
}

type account struct {
	ID       string `json:"id"`
	Username string `json:"username"`
}

func (s *Service) state(w http.ResponseWriter, r *http.Request) {
	if r.URL.RawQuery != "" {
		httpserver.Fail(w, http.StatusBadRequest, "HTTP_INVALID_REQUEST")
		return
	}
	name, expires, err := s.accountState(r.Context(), sessionDigest(r))
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		httpserver.Fail(w, http.StatusInternalServerError, "HTTP_INTERNAL_ERROR")
		return
	}
	var current *account
	if expires > time.Now().UnixMilli() {
		current = &account{"owner", name}
	}
	httpserver.JSON(w, map[string]any{
		"initialized": err == nil,
		"account":     current,
		"methods":     s.methods(r, err == nil),
	})
}
