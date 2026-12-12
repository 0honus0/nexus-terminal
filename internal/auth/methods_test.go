package auth

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestPluginLogin(t *testing.T) {
	for _, method := range methods {
		t.Run(method.name, func(t *testing.T) {
			db := testDB(t)
			s, mux := start(t, db)
			if _, err := db.Exec("INSERT INTO auth_owner VALUES ('owner','user',x'00',x'00',1)"); err != nil {
				t.Fatal(err)
			}
			active, ready := true, false
			s.AuthActive = func(id string) bool { return active && id == method.pluginID() }
			s.AuthReady = func(context.Context, string, string) bool { return ready }
			s.Origin = func(*http.Request) string { return "https://localhost" }
			wrongStep := true
			var challenge string
			const state = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
			s.AuthCall = func(_ context.Context, id string, data []byte) ([]byte, error) {
				var req struct{ Session, Origin, Path, Method string }
				if err := json.Unmarshal(data, &req); err != nil || req.Method != "POST" || req.Origin != "https://localhost" ||
					req.Session == "" || id != method.pluginID() {
					t.Fatalf("invalid plugin call: %v", err)
				}
				switch req.Path {
				case "/auth/" + method.start:
					challenge = req.Session
					if wrongStep {
						return []byte(`{"status":200,"authenticated":true,"body":{}}`), nil
					}
					if method.name == "oidc" {
						return []byte(`{"status":200,"body":{"authorizationUrl":"https://issuer.test/auth?state=` + state + `"}}`), nil
					}
					return []byte(`{"status":200,"body":{"options":{}}}`), nil
				case "/auth/" + method.finish:
					if challenge != req.Session {
						t.Fatal("lost browser challenge")
					}
					if wrongStep {
						active = false
					}
					return []byte(`{"status":200,"authenticated":true,"body":{}}`), nil
				}
				return nil, errors.New("unexpected path")
			}
			path := strings.TrimPrefix(method.baseURL(), "/api/auth/")
			if strings.Contains(run(mux, "state", "", nil).Body.String(), method.name) {
				t.Fatal("advertised unconfigured login")
			}
			check(t, run(mux, path+method.start, "{}", nil), 404, "HTTP_NOT_FOUND")
			ready = true
			if !strings.Contains(run(mux, "state", "", nil).Body.String(), method.baseURL()) {
				t.Fatal("missing configured login")
			}
			check(t, run(mux, path+"binding", "{}", nil), 404, "HTTP_NOT_FOUND")
			check(t, run(mux, path+method.start, "{}", nil), 502, "PLUGIN_RESPONSE_INVALID")
			wrongStep = false
			started := run(mux, path+method.start, "{}", nil)
			check(t, started, 200, "")
			c := started.Result().Cookies()[0]
			if !c.HttpOnly || !c.Secure || c.MaxAge < 180 || !strings.HasPrefix(c.Path, method.baseURL()) || c.Value == challenge {
				t.Fatal("invalid challenge cookie")
			}
			query := `{"query":"?state=` + state + `"}`
			if method.name == "passkey" {
				check(t, run(mux, path+method.finish, query, nil), 400, "PASSKEY_CHALLENGE_EXPIRED")
			} else {
				check(t, run(mux, path+method.finish, query, nil), 401, "OIDC_LOGIN_FAILED")
			}
			wrongStep = true
			blocked := run(mux, path+method.finish, query, c)
			check(t, blocked, 503, "AUTH_METHOD_UNAVAILABLE")
			if blocked.Header().Get("Set-Cookie") != "" {
				t.Fatal("disabled plugin established a session")
			}
			wrongStep = false
			active = true
			result := run(mux, path+method.finish, query, c)
			check(t, result, 200, "")
			cookies := result.Result().Cookies()
			if len(cookies) != 2 || cookies[1].MaxAge >= 0 || cookies[0].Name != cookieName {
				t.Fatal("session or challenge cleanup missing")
			}
			session := s.SessionID(request("state", "", cookies[0]))
			if session == "" || session == cookies[0].Value {
				t.Fatal("invalid protected plugin identity")
			}
		})
	}
}

func TestSlowProviderDoesNotBlockMethodList(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Model a native callback that cannot observe cancellation until
		// its current operation returns. The response must not wait for it.
		release := make(chan struct{})
		var probe context.Context
		s := &Service{
			AuthActive: func(string) bool { return true },
			Origin:     func(r *http.Request) string { return "https://" + r.Host },
			AuthCall:   func(context.Context, string, []byte) ([]byte, error) { panic("unexpected login") },
			AuthReady: func(ctx context.Context, id, origin string) bool {
				if id == "@nexus-terminal/oidc" {
					probe = ctx
					<-release
				}
				return origin == "https://localhost"
			},
		}
		started := time.Now()
		list := s.methods(request("state", "", nil), true)
		synctest.Wait()
		close(release)
		if elapsed := time.Since(started); elapsed != methodListTimeout || elapsed >= time.Second {
			t.Fatalf("provider held method list for %v", elapsed)
		}
		if probe == nil || !errors.Is(probe.Err(), context.DeadlineExceeded) {
			t.Fatal("slow provider was not cancelled")
		}
		if len(list) != 2 || list[0]["id"] != "password" || list[1]["id"] != "passkey" {
			t.Fatal(list)
		}
	})
}

func TestBusyLoginKeepsOnlyConfirmedMethods(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const oidc = "@nexus-terminal/oidc"
		const origin = "https://localhost"
		for _, tc := range []struct {
			host                  string
			busy, active, visible bool
		}{
			{"localhost", true, true, true},
			{"localhost:8443", true, true, false},
			{"localhost", false, true, false},
			{"localhost", true, false, false},
		} {
			s := &Service{
				Origin:     func(r *http.Request) string { return "https://" + r.Host },
				AuthActive: func(id string) bool { return id == oidc && tc.active },
				AuthReady: func(ctx context.Context, _, _ string) bool {
					if tc.busy {
						<-ctx.Done()
					}
					return false
				},
				AuthLastReady: func(id, current string) bool { return id == oidc && current == origin },
				AuthCall:      func(context.Context, string, []byte) ([]byte, error) { panic("unexpected login") },
			}
			r := request("state", "", nil)
			r.Host = tc.host
			list := s.methods(r, true)
			if (len(list) == 2 && list[1]["id"] == "oidc") != tc.visible || list[0]["id"] != "password" {
				t.Fatalf("%+v: %v", tc, list)
			}
			ctx, cancel := context.WithTimeout(t.Context(), methodListTimeout)
			ready := s.ready(ctx, oidc, origin)
			cancel()
			if ready {
				t.Fatal("display hint authorized login")
			}
		}
	})
}

func TestLoginMethodsUseEachRequestsOrigin(t *testing.T) {
	db := testDB(t)
	s, mux := start(t, db)
	if _, err := db.Exec("INSERT INTO auth_owner VALUES ('owner','user',x'00',x'00',1)"); err != nil {
		t.Fatal(err)
	}
	s.AuthActive = func(string) bool { return true }
	s.Origin = func(r *http.Request) string { return "https://" + r.Host }
	s.AuthReady = func(_ context.Context, id, origin string) bool {
		return origin == "https://localhost" || (id == "@nexus-terminal/passkey" && origin == "https://second.example")
	}
	s.AuthCall = func(context.Context, string, []byte) ([]byte, error) {
		t.Fatal("unavailable method dispatched")
		return nil, nil
	}
	for _, tc := range []struct{ host, want string }{
		{"localhost", "password,oidc,passkey"},
		{"second.example", "password,passkey"},
		{"localhost:8443", "password"},
		{"localhost", "password,oidc,passkey"},
	} {
		r := request("state", "", nil)
		r.Host = tc.host
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		check(t, w, 200, "")
		var response struct{ Methods []struct{ ID string } }
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, method := range response.Methods {
			got = append(got, method.ID)
		}
		if strings.Join(got, ",") != tc.want {
			t.Fatalf("%s returned %v", tc.host, got)
		}
	}
	for _, m := range methods {
		r := request(strings.TrimPrefix(m.baseURL(), "/api/auth/")+m.start, "{}", nil)
		r.Host = "localhost:8443"
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		check(t, w, 404, "HTTP_NOT_FOUND")
	}
}

func TestSessionFailureClassification(t *testing.T) {
	for _, tc := range []struct {
		route  string
		err    error
		status int
		code   string
	}{
		{pluginRoute, sql.ErrNoRows, 401, "AUTH_SESSION_EXPIRED"},
		{pluginRoute, context.Canceled, 503, "HTTP_ROUTE_CLOSED"},
		{pluginRoute, context.DeadlineExceeded, 503, "HTTP_ROUTE_CLOSED"},
		{pluginRoute, errors.New("database write failed"), 500, "HTTP_INTERNAL_ERROR"},
		{initializeRoute, sql.ErrNoRows, 409, "AUTH_ALREADY_INITIALIZED"},
		{passwordRoute, sql.ErrNoRows, 401, "AUTH_INVALID_CREDENTIALS"},
	} {
		w := httptest.NewRecorder()
		sessionFailure(w, &http.Request{Pattern: tc.route}, tc.err)
		check(t, w, tc.status, tc.code)
	}
}
