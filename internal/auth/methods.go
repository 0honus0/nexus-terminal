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
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/0honus0/nexus-terminal/internal/web"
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

type loginMethod struct {
	name, start, finish string
}

func (m loginMethod) pluginID() string {
	return "@nexus-terminal/" + m.name
}

func (m loginMethod) baseURL() string {
	return "/api/auth/plugins/" + base64.RawURLEncoding.EncodeToString([]byte(m.pluginID())) + "/" + m.name + "/"
}

// Only these exact operations are public. Registration, binding and configuration
// always go through the host's protected plugin mux.
var methods = [...]loginMethod{
	{"oidc", "start", "finish"},
	{"passkey", "options", "verify"},
}

func (s *Service) ready(ctx context.Context, id, origin string) bool {
	return !s.stopped() && origin != "" && s.AuthActive != nil && s.AuthReady != nil && s.AuthCall != nil &&
		s.AuthActive(id) && s.AuthReady(ctx, id, origin)
}

const methodListTimeout = 250 * time.Millisecond

func (s *Service) methods(r *http.Request, initialized bool) []map[string]any {
	list := []map[string]any{
		{"pluginId": nil, "id": "password", "label": "auth.password", "baseURL": "/api/auth/"},
	}
	if !initialized || s.Origin == nil || s.AuthActive == nil || s.AuthReady == nil || s.AuthCall == nil {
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
	results := make(chan result, len(methods))
	for index, method := range methods {
		go func() {
			ready := s.ready(ctx, method.pluginID(), origin)
			if ctx.Err() == nil {
				results <- result{index, ready}
			}
		}()
	}
	var available, completed [len(methods)]bool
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
	for i, m := range methods {
		if !completed[i] && s.AuthLastReady != nil {
			available[i] = s.AuthActive(m.pluginID()) && s.AuthLastReady(m.pluginID(), origin)
		}
		if available[i] {
			list = append(list, map[string]any{"pluginId": m.pluginID(), "id": m.name, "label": m.name, "baseURL": m.baseURL()})
		}
	}
	return list
}

var loginProblem = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,127}$`)

func (s *Service) pluginLogin(w http.ResponseWriter, r *http.Request) {
	step := r.PathValue("step")
	for _, m := range methods {
		if (step == m.start || step == m.finish) && r.URL.Path == m.baseURL()+step {
			if !s.pluginLimiter.allow(w, r) {
				return
			}
			if s.Origin == nil {
				break
			}
			origin := s.Origin(r)
			if s.ready(r.Context(), m.pluginID(), origin) {
				s.invoke(w, r, m, step, origin)
				return
			}
		}
	}
	web.Fail(w, 404, "HTTP_NOT_FOUND")
}

func singleState(values url.Values) string {
	value := values.Get("state")
	decoded, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil || len(decoded) != 32 || len(values["state"]) != 1 {
		return ""
	}
	return value
}

func (m loginMethod) challengeCookie(secure bool) *http.Cookie {
	c := &http.Cookie{HttpOnly: true, Secure: secure, Path: m.baseURL(), Name: "nexus." + m.name, MaxAge: 180, SameSite: http.SameSiteStrictMode}
	if m.name == "oidc" {
		c.MaxAge = 300
		c.SameSite = http.SameSiteLaxMode
		c.Path += m.finish
	}
	return c
}

func (s *Service) invoke(w http.ResponseWriter, r *http.Request, m loginMethod, step, origin string) {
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
	finish := step == m.finish
	c := m.challengeCookie(s.SecureCookies || r.TLS != nil)
	if finish {
		if m.name == "oidc" {
			query, _ := body["query"].(string)
			values, err := url.ParseQuery(strings.TrimPrefix(query, "?"))
			state := singleState(values)
			if err != nil || state == "" {
				web.Fail(w, 401, "OIDC_LOGIN_FAILED")
				return
			}
			c.Name += "." + state
		}
		saved, err := r.Cookie(c.Name)
		if err != nil || len(saved.Value) != base64.RawURLEncoding.EncodedLen(32) {
			if m.name == "passkey" {
				web.Fail(w, 400, "PASSKEY_CHALLENGE_EXPIRED")
			} else {
				web.Fail(w, 401, "OIDC_LOGIN_FAILED")
			}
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
	data, err := s.AuthCall(ctx, m.pluginID(), input)
	if err != nil {
		web.Fail(w, 503, "AUTH_METHOD_UNAVAILABLE")
		return
	}
	var response struct {
		Status        int
		Body          json.RawMessage
		Authenticated bool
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
	if !s.ready(ctx, m.pluginID(), origin) {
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
	if m.name == "oidc" {
		var auth struct{ AuthorizationURL string }
		if json.Unmarshal(response.Body, &auth) != nil {
			web.Fail(w, 502, "PLUGIN_RESPONSE_INVALID")
			return
		}
		target, err := url.Parse(auth.AuthorizationURL)
		if err != nil || target.Scheme != "https" || target.Hostname() == "" || singleState(target.Query()) == "" {
			web.Fail(w, 502, "PLUGIN_RESPONSE_INVALID")
			return
		}
		c.Name += "." + singleState(target.Query())
	}
	http.SetCookie(w, c)
	web.JSON(w, response.Body)
}
