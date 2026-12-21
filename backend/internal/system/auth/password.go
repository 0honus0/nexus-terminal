package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"errors"
	"net/http"
	"runtime/debug"

	"github.com/0honus0/nexus-terminal/backend/internal/infra/httpserver"
	"golang.org/x/crypto/scrypt"
)

func passwordHash(password string, salt []byte) ([]byte, error) {
	key, err := scrypt.Key([]byte(password), salt, 1<<17, 8, 1, 32)
	// 空闲宿主可能长时间不再触发 GC。在下一次口令计算开始前归还
	// 128 MiB 临时内存，避免连续登录或修改密码时同时驻留两份。
	debug.FreeOSMemory()
	return key, err
}

func (s *Service) passwordHandler(op operation) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { s.password(w, r, op) }
}

func (s *Service) password(w http.ResponseWriter, r *http.Request, op operation) {
	if op == changePassword && !s.Authenticated(r) {
		httpserver.Fail(w, http.StatusUnauthorized, "AUTH_REQUIRED")
		return
	}
	if !s.limiter.allow(w, r) {
		return
	}
	var input map[string]string
	if !httpserver.Decode(w, r, &input) {
		return
	}
	first, second := "username", "password"
	if op == changePassword {
		first, second = "currentPassword", "newPassword"
	}
	if len(input) != 2 || input[first] == "" || input[second] == "" || r.URL.RawQuery != "" {
		httpserver.Fail(w, http.StatusBadRequest, "HTTP_INVALID_REQUEST")
		return
	}

	// 每次 scrypt 占用 128 MiB，只允许一次计算和一个排队请求。
	select {
	case s.queue <- struct{}{}:
		defer func() { <-s.queue }()
	default:
		httpserver.Fail(w, http.StatusTooManyRequests, "AUTH_BUSY")
		return
	}
	ctx := r.Context()
	select {
	case s.compute <- struct{}{}:
		defer func() { <-s.compute }()
	case <-s.closed:
		httpserver.Fail(w, http.StatusServiceUnavailable, "HTTP_ROUTE_CLOSED")
		return
	case <-ctx.Done():
		return
	}

	if s.stopped() {
		httpserver.Fail(w, http.StatusServiceUnavailable, "HTTP_ROUTE_CLOSED")
		return
	}
	s.applyPassword(w, r, op, input)
}

func (s *Service) applyPassword(w http.ResponseWriter, r *http.Request, op operation, input map[string]string) {
	initialize := op == initializeOwner
	change := op == changePassword
	ctx := r.Context()
	o, err := s.loadOwner(ctx)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		httpserver.Fail(w, http.StatusInternalServerError, "HTTP_INTERNAL_ERROR")
		return
	}
	if initialize {
		if err == nil {
			httpserver.Fail(w, http.StatusConflict, "AUTH_ALREADY_INITIALIZED")
			return
		}
		o.name = input["username"]
	} else {
		password := input["password"]
		if change {
			password = input["currentPassword"]
		}
		if err != nil || !o.verify(password) || (!change && o.name != input["username"]) {
			httpserver.Fail(w, http.StatusUnauthorized, "AUTH_INVALID_CREDENTIALS")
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
			httpserver.Fail(w, http.StatusInternalServerError, "HTTP_INTERNAL_ERROR")
			return
		}
	}
	if err := s.establish(w, r, o, change); err != nil {
		sessionFailure(w, op, err)
		return
	}
	switch {
	case initialize:
		httpserver.JSONStatus(w, http.StatusCreated, account{"owner", o.name})
	case change:
		w.WriteHeader(http.StatusNoContent)
	default:
		httpserver.JSON(w, account{"owner", o.name})
	}
}

func (o owner) verify(password string) bool {
	hash, err := passwordHash(password, o.salt)
	return err == nil && subtle.ConstantTimeCompare(hash, o.hash) == 1
}
