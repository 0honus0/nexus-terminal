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

	"github.com/0honus0/nexus-terminal/backend/internal/infra/httpserver"
	"github.com/0honus0/nexus-terminal/backend/internal/system/auth/login"
)

func baseURL(m login.Method) string {
	return "/api/auth/plugins/" + base64.RawURLEncoding.EncodeToString([]byte(m.PluginID)) + "/" + m.ID + "/"
}

// ProviderReady probes the configured origin before exposing login assets.
// A request still checks readiness against its own origin at login time.
func (s *Service) ProviderReady(ctx context.Context, provider login.Provider) bool {
	return !s.stopped() && provider.ReadyAt(ctx, s.PublicOrigin)
}

func (s *Service) logins() []login.Method {
	s.mu.Lock()
	source := s.loginMethods
	stopped := s.stopped()
	s.mu.Unlock()
	if source == nil || stopped {
		return nil
	}
	return source()
}

func activeLogin(methods []login.Method, m login.Method) bool {
	for _, current := range methods {
		if current.PluginID == m.PluginID && current.Revision == m.Revision && current.Spec == m.Spec {
			return true
		}
	}
	return false
}

func (s *Service) ready(ctx context.Context, m login.Method, origin string) bool {
	return origin != "" && activeLogin(s.logins(), m) && m.Provider.ReadyAt(ctx, origin) && activeLogin(s.logins(), m)
}

const methodListTimeout = 250 * time.Millisecond

func (s *Service) methods(r *http.Request, initialized bool) []map[string]any {
	list := []map[string]any{
		{"pluginId": nil, "id": "password", "label": "auth.password", "baseURL": "/api/auth/"},
	}
	if !initialized {
		return list
	}
	// Status calls share a plugin slot with provider I/O. Give every method
	// the full display budget, independent of the order of slower providers.
	origin := httpserver.RequestOrigin(r, s.PublicOrigin)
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
		if (step == m.Start || step == m.Finish) && r.PathValue("method") == m.ID && r.PathValue("plugin") == base64.RawURLEncoding.EncodeToString([]byte(m.PluginID)) {
			if !s.pluginLimiter.allow(w, r) {
				return
			}
			origin := httpserver.RequestOrigin(r, s.PublicOrigin)
			if s.ready(r.Context(), m, origin) {
				s.invoke(w, r, m, step, origin)
				return
			}
		}
	}
	httpserver.Fail(w, 404, "HTTP_NOT_FOUND")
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

func challengeCookie(m login.Method, secure bool) *http.Cookie {
	c := &http.Cookie{HttpOnly: true, Secure: secure, Path: baseURL(m), Name: "nexus." + m.ID, MaxAge: 180, SameSite: http.SameSiteStrictMode}
	if m.Redirect {
		c.MaxAge = 300
		c.SameSite = http.SameSiteLaxMode
		c.Path += m.Finish
	}
	return c
}

func (s *Service) invoke(w http.ResponseWriter, r *http.Request, m login.Method, step, origin string) {
	if r.URL.RawQuery != "" {
		httpserver.Fail(w, 400, "HTTP_INVALID_REQUEST")
		return
	}
	var body map[string]any
	if !httpserver.Decode(w, r, &body) {
		return
	}
	ctx := r.Context()
	version, err := s.ownerVersion(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		httpserver.Fail(w, 409, "AUTH_ACCOUNT_UNINITIALIZED")
		return
	}
	if err != nil {
		httpserver.Fail(w, 500, "HTTP_INTERNAL_ERROR")
		return
	}
	finish := step == m.Finish
	c := challengeCookie(m, s.SecureCookies || r.TLS != nil)
	if finish {
		if m.Redirect {
			id, _ := body["challengeId"].(string)
			if !validChallenge(id) {
				httpserver.Fail(w, 401, "AUTH_CHALLENGE_EXPIRED")
				return
			}
			c.Name += "." + id
			delete(body, "challengeId")
		}
		saved, err := r.Cookie(c.Name)
		if err != nil || !validChallenge(saved.Value) {
			httpserver.Fail(w, 401, "AUTH_CHALLENGE_EXPIRED")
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
		httpserver.Fail(w, 400, "HTTP_INVALID_REQUEST")
		return
	}
	data, err := m.Provider.Login(ctx, input)
	if err != nil {
		httpserver.Fail(w, 503, "AUTH_METHOD_UNAVAILABLE")
		return
	}
	var response struct {
		Status        int
		Body          json.RawMessage
		Authenticated bool
		ChallengeID   string `json:"challengeId"`
	}
	if json.Unmarshal(data, &response) != nil {
		httpserver.Fail(w, 502, "PLUGIN_RESPONSE_INVALID")
		return
	}
	if response.Status >= 400 && response.Status < 600 {
		var problem struct{ Code string }
		if json.Unmarshal(response.Body, &problem) == nil && loginProblem.MatchString(problem.Code) {
			httpserver.Fail(w, response.Status, problem.Code)
			return
		}
	}
	if response.Status != 200 || response.Authenticated != finish || len(response.Body) == 0 || response.Body[0] != '{' {
		httpserver.Fail(w, 502, "PLUGIN_RESPONSE_INVALID")
		return
	}
	if !s.ready(ctx, m, origin) {
		httpserver.Fail(w, 503, "AUTH_METHOD_UNAVAILABLE")
		return
	}
	if finish {
		if err := s.establish(w, r, owner{version: version}, false); err != nil {
			sessionFailure(w, loginProvider, err)
			return
		}
		c.MaxAge = -1
		c.Value = ""
		http.SetCookie(w, c)
		httpserver.JSON(w, struct{}{})
		return
	}
	if m.Redirect {
		if !validChallenge(response.ChallengeID) {
			httpserver.Fail(w, 502, "PLUGIN_RESPONSE_INVALID")
			return
		}
		c.Name += "." + response.ChallengeID
	}
	http.SetCookie(w, c)
	httpserver.JSON(w, response.Body)
}
