package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"time"

	"github.com/0honus0/nexus-terminal/backend/internal/platform/web"
)

// SessionID gives protected plugins an opaque identifier, never the cookie value.
func (s *Service) SessionID(r *http.Request) string {
	id := sessionDigest(r)
	if !s.expiry(r, id).After(time.Now()) {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(id)
}

func (s *Service) Username(ctx context.Context) (string, error) {
	var username string
	err := s.DB.QueryRowContext(ctx, "SELECT username FROM auth_owner WHERE id = 'owner'").Scan(&username)
	return username, err
}

func baseURL(m Login) string {
	return "/api/auth/plugins/" + base64.RawURLEncoding.EncodeToString([]byte(m.PluginID)) + "/" + m.ID + "/"
}

// LoginSpec is the public declaration. The registry binds identity and
// callbacks to the activated instance, never to caller-supplied metadata.
type LoginSpec struct {
	ID       string `json:"id"`
	Start    string `json:"start"`
	Finish   string `json:"finish"`
	Redirect bool   `json:"redirect"`
}

var loginSegment = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`)

func (m LoginSpec) Valid() bool {
	return m.ID != "password" && m.Start != m.Finish && loginSegment.MatchString(m.ID) && loginSegment.MatchString(m.Start) && loginSegment.MatchString(m.Finish)
}

type LoginProvider interface {
	ReadyAt(context.Context, string) bool
	LastReady(string) bool
	Login(context.Context, []byte) ([]byte, error)
}

type Login struct {
	LoginSpec
	PluginID, Revision string
	Provider           LoginProvider
}

func (s *Service) logins() []Login {
	if s.LoginMethods == nil || s.stopped() {
		return nil
	}
	return s.LoginMethods()
}

func activeLogin(methods []Login, m Login) bool {
	for _, current := range methods {
		if current.PluginID == m.PluginID && current.Revision == m.Revision && current.LoginSpec == m.LoginSpec {
			return true
		}
	}
	return false
}

func (s *Service) ready(ctx context.Context, m Login, origin string) bool {
	return origin != "" && activeLogin(s.logins(), m) && m.Provider.ReadyAt(ctx, origin) && activeLogin(s.logins(), m)
}

const methodListTimeout = 250 * time.Millisecond

func (s *Service) methods(r *http.Request, initialized bool) []map[string]any {
	list := []map[string]any{
		{"pluginId": nil, "id": "password", "label": "auth.password", "baseURL": "/api/auth/"},
	}
	if !initialized || s.Origin == nil || s.LoginMethods == nil {
		return list
	}
	// Status calls share a plugin slot with provider I/O. Give every method
	// the full display budget, independent of the order of slower providers.
	origin := s.Origin(r)
	if origin == "" {
		return list
	}
	ctx, cancel := context.WithTimeout(r.Context(), methodListTimeout)
	defer cancel()
	type result struct {
		index int
		ready bool
	}
	methods := s.logins()
	results := make(chan result, len(methods))
	// Admit the whole batch before Close can start waiting on the probes.
	s.mu.Lock()
	if s.stopped() || ctx.Err() != nil {
		s.mu.Unlock()
		return list
	}
	s.probes.Add(len(methods))
	s.mu.Unlock()
	for index, method := range methods {
		go func() {
			defer s.probes.Done()
			ready := method.Provider.ReadyAt(ctx, origin)
			if ctx.Err() == nil {
				results <- result{index, ready}
			}
		}()
	}
	available, completed := make([]bool, len(methods)), make([]bool, len(methods))
probes:
	for range methods {
		select {
		case result := <-results:
			available[result.index] = result.ready
			completed[result.index] = true
		case <-ctx.Done():
			break probes
		case <-s.closed:
			return list
		}
	}
	// Another login can own the slot through a network round trip. Keep
	// in-flight callbacks discoverable, but never use this hint for login.
	if s.stopped() || r.Context().Err() != nil {
		return list
	}
	current := s.logins()
	for i, m := range methods {
		// A different provider may have consumed the rest of the budget.
		// Recheck that even a successful method is still enabled.
		if !activeLogin(current, m) {
			continue
		}
		if !completed[i] {
			available[i] = m.Provider.LastReady(origin)
		}
		if available[i] {
			list = append(list, map[string]any{"pluginId": m.PluginID, "id": m.ID, "label": m.ID, "baseURL": baseURL(m)})
		}
	}
	return list
}

var loginProblem = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,127}$`)

func (s *Service) pluginLogin(w http.ResponseWriter, r *http.Request) {
	step := r.PathValue("step")
	for _, m := range s.logins() {
		if (step == m.Start || step == m.Finish) && r.URL.Path == baseURL(m)+step {
			if !s.pluginLimiter.allow(w, r) {
				return
			}
			if s.Origin == nil {
				break
			}
			origin := s.Origin(r)
			if s.ready(r.Context(), m, origin) {
				s.invoke(w, r, m, step, origin)
				return
			}
		}
	}
	web.Fail(w, 404, "HTTP_NOT_FOUND")
}

// A redirect provider correlates parallel starts with an opaque ID. The
// host only scopes a random browser secret. Protocol parameters stay private.
func validChallenge(id string) bool {
	if len(id) != base64.RawURLEncoding.EncodedLen(32) {
		return false
	}
	data, err := base64.RawURLEncoding.Strict().DecodeString(id)
	return err == nil && len(data) == 32
}

func challengeCookie(m Login, secure bool) *http.Cookie {
	c := &http.Cookie{HttpOnly: true, Secure: secure, Path: baseURL(m), Name: "nexus." + m.ID, MaxAge: 180, SameSite: http.SameSiteStrictMode}
	if m.Redirect {
		c.MaxAge = 300
		c.SameSite = http.SameSiteLaxMode
		c.Path += m.Finish
	}
	return c
}

func (s *Service) invoke(w http.ResponseWriter, r *http.Request, m Login, step, origin string) {
	if r.URL.RawQuery != "" {
		web.Fail(w, 400, "HTTP_INVALID_REQUEST")
		return
	}
	var body map[string]any
	if !web.Decode(w, r, &body) {
		return
	}
	ctx := r.Context()
	var o owner
	err := s.DB.QueryRowContext(ctx, "SELECT version FROM auth_owner WHERE id='owner'").Scan(&o.version)
	if errors.Is(err, sql.ErrNoRows) {
		web.Fail(w, 409, "AUTH_ACCOUNT_UNINITIALIZED")
		return
	}
	if err != nil {
		web.Fail(w, 500, "HTTP_INTERNAL_ERROR")
		return
	}
	finish := step == m.Finish
	c := challengeCookie(m, s.SecureCookies || r.TLS != nil)
	if finish {
		if m.Redirect {
			id, _ := body["challengeId"].(string)
			if !validChallenge(id) {
				web.Fail(w, 401, "AUTH_CHALLENGE_EXPIRED")
				return
			}
			c.Name += "." + id
			delete(body, "challengeId")
		}
		saved, err := r.Cookie(c.Name)
		if err != nil || !validChallenge(saved.Value) {
			web.Fail(w, 401, "AUTH_CHALLENGE_EXPIRED")
			return
		}
		c.Value = saved.Value
	} else {
		var token [32]byte
		rand.Read(token[:])
		c.Value = base64.RawURLEncoding.EncodeToString(token[:])
	}
	digest := sha256.Sum256([]byte(c.Value))
	input, err := json.Marshal(map[string]any{
		"method": "POST", "path": "/auth/" + step, "origin": origin, "query": map[string]string{},
		"session": base64.RawURLEncoding.EncodeToString(digest[:]), "body": body,
	})
	if err != nil {
		web.Fail(w, 400, "HTTP_INVALID_REQUEST")
		return
	}
	data, err := m.Provider.Login(ctx, input)
	if err != nil {
		web.Fail(w, 503, "AUTH_METHOD_UNAVAILABLE")
		return
	}
	var response struct {
		Status        int
		Body          json.RawMessage
		Authenticated bool
		ChallengeID   string `json:"challengeId"`
	}
	if json.Unmarshal(data, &response) != nil {
		web.Fail(w, 502, "PLUGIN_RESPONSE_INVALID")
		return
	}
	if response.Status >= 400 && response.Status < 600 {
		var problem struct{ Code string }
		if json.Unmarshal(response.Body, &problem) == nil && loginProblem.MatchString(problem.Code) {
			web.Fail(w, response.Status, problem.Code)
			return
		}
	}
	if response.Status != 200 || response.Authenticated != finish || len(response.Body) == 0 || response.Body[0] != '{' {
		web.Fail(w, 502, "PLUGIN_RESPONSE_INVALID")
		return
	}
	if !s.ready(ctx, m, origin) {
		web.Fail(w, 503, "AUTH_METHOD_UNAVAILABLE")
		return
	}
	if finish {
		if err := s.establish(w, r, o, false); err != nil {
			sessionFailure(w, r, err)
			return
		}
		c.MaxAge = -1
		c.Value = ""
		http.SetCookie(w, c)
		web.JSON(w, struct{}{})
		return
	}
	if m.Redirect {
		if !validChallenge(response.ChallengeID) {
			web.Fail(w, 502, "PLUGIN_RESPONSE_INVALID")
			return
		}
		c.Name += "." + response.ChallengeID
	}
	http.SetCookie(w, c)
	web.JSON(w, response.Body)
}
