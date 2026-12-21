package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"net/http"
	"time"

	"github.com/0honus0/nexus-terminal/backend/internal/infra/httpserver"
)

const (
	cookieName = "nexus.sid"
	lifetime   = 7 * 24 * time.Hour
)

func sessionDigest(r *http.Request) []byte {
	cookie, err := r.Cookie(cookieName)
	if err != nil || len(cookie.Value) != base64.RawURLEncoding.EncodedLen(32) {
		return nil
	}
	hash := sha256.Sum256([]byte(cookie.Value))
	return hash[:]
}

func (s *Service) cookie(r *http.Request) *http.Cookie {
	return &http.Cookie{
		Name:     cookieName,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   s.SecureCookies || r.TLS != nil,
	}
}

// 只存随机令牌的摘要。账号写入、旧会话撤销和新会话交付使用同一事务。
func (s *Service) establish(w http.ResponseWriter, r *http.Request, o owner, change bool) error {
	ctx := r.Context()
	previous := sessionDigest(r)
	var token [32]byte
	rand.Read(token[:])
	cookie := s.cookie(r)
	cookie.Value = base64.RawURLEncoding.EncodeToString(token[:])
	digest := sha256.Sum256([]byte(cookie.Value))
	cookie.MaxAge = int(lifetime.Seconds())
	cookie.Expires = time.Now().Add(lifetime)

	if err := s.commitSession(ctx, o, change, previous, digest[:], cookie.Expires.UnixMilli()); err != nil {
		return err
	}
	s.mu.Lock()
	if change {
		s.revokeAllLocked()
	} else {
		s.revokeLocked(string(previous))
	}
	s.mu.Unlock()
	// 提交后才发现请求取消时，回收未能交付给客户端的会话。
	if s.stopped() || ctx.Err() != nil {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if err := s.deleteSession(cleanup, digest[:]); err != nil {
			return err
		}
		return context.Canceled
	}
	http.SetCookie(w, cookie)
	return nil
}

// A missing row means the owner changed between verification and commit.
// Infrastructure failures must not be reported as expired credentials.
func sessionFailure(w http.ResponseWriter, op operation, err error) {
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		httpserver.Fail(w, http.StatusServiceUnavailable, "HTTP_ROUTE_CLOSED")
	case !errors.Is(err, sql.ErrNoRows):
		httpserver.Fail(w, http.StatusInternalServerError, "HTTP_INTERNAL_ERROR")
	case op == initializeOwner:
		httpserver.Fail(w, http.StatusConflict, "AUTH_ALREADY_INITIALIZED")
	case op == loginProvider:
		httpserver.Fail(w, http.StatusUnauthorized, "AUTH_SESSION_EXPIRED")
	default:
		httpserver.Fail(w, http.StatusUnauthorized, "AUTH_INVALID_CREDENTIALS")
	}
}

func (s *Service) logout(w http.ResponseWriter, r *http.Request) {
	if r.URL.RawQuery != "" {
		httpserver.Fail(w, http.StatusBadRequest, "HTTP_INVALID_REQUEST")
		return
	}
	if r.ContentLength != 0 && !httpserver.Decode(w, r, &struct{}{}) {
		return
	}
	id := sessionDigest(r)
	if id != nil {
		if err := s.deleteSession(r.Context(), id); err != nil {
			httpserver.Fail(w, http.StatusInternalServerError, "HTTP_INTERNAL_ERROR")
			return
		}
		s.mu.Lock()
		s.revokeLocked(string(id))
		s.mu.Unlock()
	}
	cookie := s.cookie(r)
	cookie.MaxAge = -1
	http.SetCookie(w, cookie)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) expiry(r *http.Request, id []byte) time.Time {
	if id == nil || s.stopped() {
		return time.Time{}
	}
	expires, err := s.sessionExpiry(r.Context(), id)
	if err != nil {
		return time.Time{}
	}
	return time.UnixMilli(expires)
}

// The verified identity is private to this request. A new HTTP request must
// consult SQLite even if another request already watches the same session.
type sessionKey struct{}
type verifiedSession struct {
	owner   *Service
	digest  string
	expires time.Time
	done    <-chan struct{}
}

func (s *Service) RequireSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		session := s.verify(r)
		if session == nil {
			httpserver.Fail(w, http.StatusUnauthorized, "AUTH_REQUIRED")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), sessionKey{}, session)))
	})
}

func (s *Service) verify(r *http.Request) *verifiedSession {
	id := sessionDigest(r)
	if id == nil || s.stopped() || r.Context().Err() != nil {
		return nil
	}
	key := string(id)
	if cached, _ := r.Context().Value(sessionKey{}).(*verifiedSession); cached != nil && cached.owner == s && cached.digest == key {
		select {
		case <-cached.done:
			return nil
		default:
		}
		if !cached.expires.After(time.Now()) {
			return nil
		}
		return cached
	}

	// Never serialize the database read with all login probes. If a logout
	// crossed the read, retry before installing a watch it could have missed.
	for {
		s.mu.Lock()
		before := s.revocations
		s.mu.Unlock()
		expires := s.expiry(r, id)
		s.mu.Lock()
		if s.stopped() || r.Context().Err() != nil || !expires.After(time.Now()) {
			s.mu.Unlock()
			return nil
		}
		if before != s.revocations {
			s.mu.Unlock()
			continue
		}
		current := s.watches[key]
		if current == nil {
			current = &watch{done: make(chan struct{})}
			s.watches[key] = current
			current.timer = time.AfterFunc(time.Until(expires), func() {
				s.mu.Lock()
				defer s.mu.Unlock()
				if s.watches[key] == current {
					s.revokeLocked(key)
				}
			})
		}
		s.mu.Unlock()
		return &verifiedSession{owner: s, digest: key, expires: expires, done: current.done}
	}
}

func (s *Service) Authenticated(r *http.Request) bool {
	return s.verify(r) != nil
}

type watch struct {
	done  chan struct{}
	timer *time.Timer
}

func (s *Service) SessionDone(r *http.Request) <-chan struct{} {
	if session := s.verify(r); session != nil {
		return session.done
	}
	invalid := make(chan struct{})
	close(invalid)
	return invalid
}

func (s *Service) revokeLocked(key string) {
	s.revocations++
	if current := s.watches[key]; current != nil {
		current.timer.Stop()
		close(current.done)
		delete(s.watches, key)
	}
}

func (s *Service) revokeAllLocked() {
	s.revocations++
	for key := range s.watches {
		s.revokeLocked(key)
	}
}

// SessionID gives protected plugins an opaque identifier, never the cookie value.
func (s *Service) SessionID(r *http.Request) string {
	if session := s.verify(r); session != nil {
		return base64.RawURLEncoding.EncodeToString([]byte(session.digest))
	}
	return ""
}
