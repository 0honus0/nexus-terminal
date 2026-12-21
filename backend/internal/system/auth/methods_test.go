package auth

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/0honus0/nexus-terminal/backend/internal/system/auth/login"
)

func fixtureMethods() []login.Method {
	return []login.Method{
		{PluginID: "@example/first", Spec: login.Spec{ID: "redirect", Start: "start", Finish: "finish", Redirect: true}},
		{PluginID: "@example/second", Spec: login.Spec{ID: "inline", Start: "options", Finish: "verify"}},
	}
}

type loginFixture struct {
	active func(string) bool
	probe  func(context.Context, string, string) bool
	last   func(string, string) bool
	call   func(context.Context, string, []byte) ([]byte, error)
}

type loginHook struct {
	*loginFixture
	id string
}

func (h loginHook) ReadyAt(ctx context.Context, origin string) bool {
	return h.probe(ctx, h.id, origin)
}

func (h loginHook) LastReady(origin string) bool { return h.last != nil && h.last(h.id, origin) }

func (h loginHook) Login(ctx context.Context, v []byte) ([]byte, error) { return h.call(ctx, h.id, v) }

func (f *loginFixture) methods() []login.Method {
	var result []login.Method
	for _, m := range fixtureMethods() {
		if f.active(m.PluginID) {
			m.Provider = loginHook{f, m.PluginID}
			result = append(result, m)
		}
	}
	return result
}

func TestPluginLogin(t *testing.T) {
	for _, method := range fixtureMethods() {
		t.Run(method.ID, func(t *testing.T) {
			db := testDB(t)
			s, mux := start(t, db)
			if _, err := s.db.SQL().Exec("INSERT INTO auth_owner VALUES ('owner','user',x'00',x'00',1)"); err != nil {
				t.Fatal(err)
			}
			active, ready := true, false
			var fixture loginFixture
			registerLogins(t, s, fixture.methods)
			fixture.active = func(id string) bool { return active && id == method.PluginID }
			fixture.probe = func(context.Context, string, string) bool { return ready }

			wrongStep := true
			var challenge string
			state := "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
			fixture.call = func(_ context.Context, id string, data []byte) ([]byte, error) {
				var req struct {
					Session, Origin, Path, Method string
					Body                          map[string]json.RawMessage
				}
				if err := json.Unmarshal(data, &req); err != nil || req.Method != "POST" || req.Origin != "https://localhost" ||
					req.Session == "" || id != method.PluginID {
					t.Fatalf("invalid plugin call: %v", err)
				}
				switch req.Path {
				case "/auth/" + method.Start:
					challenge = req.Session
					if wrongStep {
						return []byte(`{"status":200,"authenticated":true,"body":{}}`), nil
					}
					if method.Redirect {
						return []byte(`{"status":200,"challengeId":"` + state + `","body":{"opaque":true}}`), nil
					}
					return []byte(`{"status":200,"body":{"options":{}}}`), nil
				case "/auth/" + method.Finish:
					if method.Redirect && (req.Body["challengeId"] != nil || string(req.Body["opaque"]) != `"any provider data"`) {
						t.Fatal("provider input must contain only the protocol payload")
					}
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
			path := strings.TrimPrefix(baseURL(method), "/api/auth/")
			if strings.Contains(run(mux, "state", "", nil).Body.String(), method.ID) {
				t.Fatal("advertised unconfigured login")
			}
			check(t, run(mux, path+method.Start, "{}", nil), 404, "HTTP_NOT_FOUND")
			ready = true
			if !strings.Contains(run(mux, "state", "", nil).Body.String(), baseURL(method)) {
				t.Fatal("missing configured login")
			}
			check(t, run(mux, path+"binding", "{}", nil), 404, "HTTP_NOT_FOUND")
			check(t, run(mux, path+method.Start, "{}", nil), 502, "PLUGIN_RESPONSE_INVALID")
			wrongStep = false
			started := run(mux, path+method.Start, "{}", nil)
			check(t, started, 200, "")
			c := started.Result().Cookies()[0]
			if !c.HttpOnly || !c.Secure || c.MaxAge < 180 || !strings.HasPrefix(c.Path, baseURL(method)) || c.Value == challenge {
				t.Fatal("invalid challenge cookie")
			}
			query := `{}`
			if method.Redirect {
				check(t, run(mux, path+method.Finish, query, c), 401, "AUTH_CHALLENGE_EXPIRED")
				// A second redirect in the same browser may complete first.
				firstID, firstChallenge := state, challenge
				state = "B" + state[1:]
				second := run(mux, path+method.Start, "{}", c)
				check(t, second, 200, "")
				req := request(path+method.Finish, `{"challengeId":"`+state+`","opaque":"any provider data"}`, c)
				req.AddCookie(second.Result().Cookies()[0])
				done := httptest.NewRecorder()
				mux.ServeHTTP(done, req)
				check(t, done, 200, "")
				state, challenge = firstID, firstChallenge
				query = `{"challengeId":"` + state + `","opaque":"any provider data"}`
			}
			check(t, run(mux, path+method.Finish, query, nil), 401, "AUTH_CHALLENGE_EXPIRED")
			wrongStep = true
			blocked := run(mux, path+method.Finish, query, c)
			check(t, blocked, 503, "AUTH_METHOD_UNAVAILABLE")
			if blocked.Header().Get("Set-Cookie") != "" {
				t.Fatal("disabled plugin established a session")
			}
			wrongStep = false
			active = true
			result := run(mux, path+method.Finish, query, c)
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
		slow, fast := fixtureMethods()[0], fixtureMethods()[1]
		s := new(Service)
		fixture := loginFixture{
			active: func(id string) bool { return id == slow.PluginID || id == fast.PluginID },

			call: func(context.Context, string, []byte) ([]byte, error) { panic("unexpected login") },
			probe: func(ctx context.Context, id, origin string) bool {
				if id == slow.PluginID {
					probe = ctx
					<-release
				}
				return origin == "https://localhost"
			},
		}
		registerLogins(t, s, fixture.methods)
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
		if len(list) != 2 || list[0]["id"] != "password" || list[1]["id"] != fast.ID {
			t.Fatal(list)
		}
	})
}

func TestBusyLoginKeepsOnlyConfirmedMethods(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		provider := fixtureMethods()[0]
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
			s := new(Service)
			fixture := loginFixture{

				active: func(id string) bool { return id == provider.PluginID && tc.active },
				probe: func(ctx context.Context, _, _ string) bool {
					if tc.busy {
						<-ctx.Done()
					}
					return false
				},
				last: func(id, current string) bool { return id == provider.PluginID && current == origin },
				call: func(context.Context, string, []byte) ([]byte, error) { panic("unexpected login") },
			}
			registerLogins(t, s, fixture.methods)
			r := request("state", "", nil)
			r.Host = tc.host
			list := s.methods(r, true)
			if (len(list) == 2 && list[1]["id"] == provider.ID) != tc.visible || list[0]["id"] != "password" {
				t.Fatalf("%+v: %v", tc, list)
			}
			ctx, cancel := context.WithTimeout(t.Context(), methodListTimeout)
			provider.Provider = loginHook{&fixture, provider.PluginID}
			ready := s.ready(ctx, provider, origin)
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
	if _, err := s.db.SQL().Exec("INSERT INTO auth_owner VALUES ('owner','user',x'00',x'00',1)"); err != nil {
		t.Fatal(err)
	}
	ids := []string{"password"}
	methods := fixtureMethods()
	for _, m := range methods {
		ids = append(ids, m.ID)
	}
	second := methods[0]
	var fixture loginFixture
	registerLogins(t, s, fixture.methods)
	fixture.active = func(string) bool { return true }

	fixture.probe = func(_ context.Context, id, origin string) bool {
		return origin == "https://localhost" || (id == second.PluginID && origin == "https://second.example")
	}
	fixture.call = func(context.Context, string, []byte) ([]byte, error) {
		t.Fatal("unavailable method dispatched")
		return nil, nil
	}
	for _, tc := range []struct{ host, want string }{
		{"localhost", strings.Join(ids, ",")},
		{"second.example", "password," + second.ID},
		{"localhost:8443", "password"},
		{"localhost", strings.Join(ids, ",")},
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
	for _, m := range fixtureMethods() {
		r := request(strings.TrimPrefix(baseURL(m), "/api/auth/")+m.Start, "{}", nil)
		r.Host = "localhost:8443"
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		check(t, w, 404, "HTTP_NOT_FOUND")
	}
}

func TestSessionFailureClassification(t *testing.T) {
	for _, tc := range []struct {
		op     operation
		err    error
		status int
		code   string
	}{
		{loginProvider, sql.ErrNoRows, 401, "AUTH_SESSION_EXPIRED"},
		{loginProvider, context.Canceled, 503, "HTTP_ROUTE_CLOSED"},
		{loginProvider, context.DeadlineExceeded, 503, "HTTP_ROUTE_CLOSED"},
		{loginProvider, errors.New("database write failed"), 500, "HTTP_INTERNAL_ERROR"},
		{initializeOwner, sql.ErrNoRows, 409, "AUTH_ALREADY_INITIALIZED"},
		{changePassword, sql.ErrNoRows, 401, "AUTH_INVALID_CREDENTIALS"},
	} {
		w := httptest.NewRecorder()
		sessionFailure(w, tc.op, tc.err)
		check(t, w, tc.status, tc.code)
	}
}

func TestCloseDrainsTimedOutMethodProbe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _ := start(t, testDB(t))
		release := make(chan struct{})
		entered := make(chan struct{})
		var fixture loginFixture
		registerLogins(t, s, fixture.methods)
		fixture.active = func(id string) bool { return id == fixtureMethods()[0].PluginID }

		fixture.call = func(context.Context, string, []byte) ([]byte, error) { panic("unexpected login") }
		fixture.probe = func(ctx context.Context, id, origin string) bool {
			close(entered)
			<-release
			return true
		}
		list := s.methods(request("state", "", nil), true)
		<-entered
		stopped := make(chan struct{})
		go func() { s.Close(); close(stopped) }()
		synctest.Wait()
		select {
		case <-stopped:
			t.Error("service closed before its timed-out probe returned")
		default:
		}
		close(release)
		<-stopped
		if len(list) != 1 || len(s.methods(request("state", "", nil), true)) != 1 {
			t.Fatal("timed-out probe returned a stale login method")
		}
	})
}

func TestMethodDisabledWhileWaitingForOtherProbe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _ := start(t, testDB(t))
		release := make(chan struct{})
		active := true
		var fixture loginFixture
		registerLogins(t, s, fixture.methods)
		fixture.active = func(string) bool { return active }

		fixture.call = func(context.Context, string, []byte) ([]byte, error) { panic("unexpected login") }
		fixture.probe = func(_ context.Context, id, origin string) bool {
			if id == fixtureMethods()[1].PluginID {
				<-release
				return false
			}
			return true
		}
		result := make(chan []map[string]any, 1)
		go func() { result <- s.methods(request("state", "", nil), true) }()
		synctest.Wait()
		active = false
		close(release)
		if methods := <-result; len(methods) != 1 || methods[0]["id"] != "password" {
			t.Fatalf("advertised a disabled method: %v", methods)
		}
	})
}

func TestLoginRegistrationLifetime(t *testing.T) {
	s, _ := start(t, testDB(t))
	source := func() []login.Method { return []login.Method{{PluginID: "example"}} }
	remove, err := s.RegisterLogins(source)
	if err != nil || len(s.logins()) != 1 {
		t.Fatal("login source not attached", err)
	}
	if _, err := s.RegisterLogins(source); err == nil {
		t.Fatal("duplicate login source")
	}
	remove()
	if len(s.logins()) != 0 {
		t.Fatal("detached source still visible")
	}
	next, err := s.RegisterLogins(source)
	if err != nil {
		t.Fatal(err)
	}
	remove()
	if len(s.logins()) != 1 {
		t.Fatal("old unsubscribe removed a replacement")
	}
	s.Close()
	next()
	if _, err := s.RegisterLogins(source); err == nil || len(s.logins()) != 0 {
		t.Fatal("closed service accepted login source")
	}
}
