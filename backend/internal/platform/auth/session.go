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

	"github.com/0honus0/nexus-terminal/backend/internal/platform/web"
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

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	switch {
	case change:
		// 校验密码期间可能已经注销。更新时再次检查会话及账号版本。
		err = tx.QueryRowContext(ctx, `
			UPDATE auth_owner SET salt = ?, password_hash = ?, version = version + 1
			WHERE version = ? AND EXISTS (
				SELECT 1 FROM auth_session WHERE digest = ? AND expires > ?
			) RETURNING version`, o.salt, o.hash, o.version, previous, time.Now().UnixMilli()).Scan(&o.version)
	case o.version == 0:
		err = tx.QueryRowContext(ctx, `
			INSERT INTO auth_owner(id, username, salt, password_hash, version) VALUES ('owner', ?, ?, ?, 1)
			ON CONFLICT(id) DO NOTHING RETURNING version`, o.name, o.salt, o.hash).Scan(&o.version)
	}
	if err != nil {
		return err
	}
	if change {
		_, err = tx.ExecContext(ctx, "DELETE FROM auth_session")
	} else {
		_, err = tx.ExecContext(ctx, "DELETE FROM auth_session WHERE digest = ? OR expires <= ?", previous, time.Now().UnixMilli())
	}
	if err != nil {
		return err
	}
	var inserted int
	if err := tx.QueryRowContext(ctx, `
		INSERT INTO auth_session(digest, expires)
		SELECT ?, ? FROM auth_owner WHERE version = ? RETURNING 1`,
		digest[:], cookie.Expires.UnixMilli(), o.version).Scan(&inserted); err != nil {
		return err
	}
	if s.stopped() {
		return context.Canceled
	}
	if err := tx.Commit(); err != nil {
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
		if _, err := s.DB.ExecContext(cleanup, "DELETE FROM auth_session WHERE digest = ?", digest[:]); err != nil {
			return err
		}
		return context.Canceled
	}
	http.SetCookie(w, cookie)
	return nil
}

// A missing row means the owner changed between verification and commit.
// Infrastructure failures must not be reported as expired credentials.
func sessionFailure(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		web.Fail(w, http.StatusServiceUnavailable, "HTTP_ROUTE_CLOSED")
	case !errors.Is(err, sql.ErrNoRows):
		web.Fail(w, http.StatusInternalServerError, "HTTP_INTERNAL_ERROR")
	case r.Pattern == initializeRoute:
		web.Fail(w, http.StatusConflict, "AUTH_ALREADY_INITIALIZED")
	case r.Pattern == pluginRoute:
		web.Fail(w, http.StatusUnauthorized, "AUTH_SESSION_EXPIRED")
	default:
		web.Fail(w, http.StatusUnauthorized, "AUTH_INVALID_CREDENTIALS")
	}
}

func (s *Service) logout(w http.ResponseWriter, r *http.Request) {
	if r.URL.RawQuery != "" {
		web.Fail(w, http.StatusBadRequest, "HTTP_INVALID_REQUEST")
		return
	}
	if r.ContentLength != 0 && !web.Decode(w, r, &struct{}{}) {
		return
	}
	id := sessionDigest(r)
	if id != nil {
		if _, err := s.DB.ExecContext(r.Context(), "DELETE FROM auth_session WHERE digest = ?", id); err != nil {
			web.Fail(w, http.StatusInternalServerError, "HTTP_INTERNAL_ERROR")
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
	var expires int64
	if err := s.DB.QueryRowContext(r.Context(),
		"SELECT expires FROM auth_session WHERE digest = ?", id,
	).Scan(&expires); err != nil {
		return time.Time{}
	}
	return time.UnixMilli(expires)
}

func (s *Service) Authenticated(r *http.Request) bool {
	return s.expiry(r, sessionDigest(r)).After(time.Now())
}

type watch struct {
	done  chan struct{}
	timer *time.Timer
}

// SessionDone shares one expiry timer per session. An invalid session returns
// an already closed channel, including a logout concurrent with WS upgrade.
func (s *Service) SessionDone(r *http.Request) <-chan struct{} {
	id := sessionDigest(r)
	key := string(id)
	s.mu.Lock()
	defer s.mu.Unlock()
	remaining := time.Until(s.expiry(r, id))
	if remaining <= 0 {
		invalid := make(chan struct{})
		close(invalid)
		return invalid
	}
	if current := s.watches[key]; current != nil {
		return current.done
	}
	current := &watch{done: make(chan struct{})}
	s.watches[key] = current
	current.timer = time.AfterFunc(remaining, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.revokeLocked(key)
	})
	return current.done
}

func (s *Service) revokeLocked(key string) {
	if current := s.watches[key]; current != nil {
		current.timer.Stop()
		close(current.done)
		delete(s.watches, key)
	}
}

func (s *Service) revokeAllLocked() {
	for key := range s.watches {
		s.revokeLocked(key)
	}
}
