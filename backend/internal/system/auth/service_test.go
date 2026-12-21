package auth

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/0honus0/nexus-terminal/backend/internal/infra/sqlite"
	"github.com/0honus0/nexus-terminal/backend/internal/system/auth/login"
	"github.com/0honus0/nexus-terminal/backend/internal/system/module"
)

const credentials = `{"username":"账号","password":"first password"}`

func testDB(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "auth.sqlite")
}

func start(t *testing.T, path string) (*Service, *http.ServeMux) {
	t.Helper()
	db, err := sqlite.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	s := new(Service)
	mux := http.NewServeMux()
	if err := s.Register(&module.Context{Public: mux, DB: db.Scope("auth")}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	if err := db.Initialize(t.Context()); err != nil {
		t.Fatal(err)
	}
	return s, mux
}

func registerLogins(t *testing.T, s *Service, source func() []login.Method) {
	t.Helper()
	remove, err := s.RegisterLogins(source)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(remove)
}

func request(path, body string, cookie *http.Cookie) *http.Request {
	method := http.MethodPost
	if path == "state" {
		method = http.MethodGet
	}
	r := httptest.NewRequest(method, "https://localhost/api/auth/"+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if cookie != nil {
		r.AddCookie(cookie)
	}
	return r
}

func run(mux *http.ServeMux, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, request(path, body, cookie))
	return w
}

func check(t *testing.T, w *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if w.Code != status {
		t.Fatalf("expected %d, received %d: %s", status, w.Code, w.Body)
	}
	if code != "" {
		var problem struct{ Code string }
		if err := json.Unmarshal(w.Body.Bytes(), &problem); err != nil || problem.Code != code {
			t.Fatalf("expected %s: %s", code, w.Body)
		}
	}
}

func cookie(t *testing.T, w *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	cookies := w.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("expected one cookie, got %d", len(cookies))
	}
	c := cookies[0]
	if c.Name != cookieName || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || !c.Secure || c.Path != "/" {
		t.Fatal("unexpected cookie attributes")
	}
	return c
}

func checkDone(t *testing.T, done <-chan struct{}, want bool) {
	t.Helper()
	select {
	case <-done:
		if !want {
			t.Fatal("session revoked early")
		}
	default:
		if want || done == nil {
			t.Fatal("expired session still usable or channel missing")
		}
	}
}

func TestOwnerSessions(t *testing.T) {
	db := testDB(t)
	s, mux := start(t, db)
	initial := run(mux, "state", "", nil)
	check(t, initial, 200, "")
	if !strings.Contains(initial.Body.String(), `"initialized":false`) || !strings.Contains(initial.Body.String(), `"account":null`) {
		t.Fatal(initial.Body)
	}
	check(t, run(mux, "password", credentials, nil), 401, "AUTH_REQUIRED")
	// 同时初始化，只允许胜者取得会话。
	results := make(chan *httptest.ResponseRecorder, 2)
	for range 2 {
		go func() { results <- run(mux, "initialize", credentials, nil) }()
	}
	created, rejected := <-results, <-results
	if rejected.Code == 201 {
		created, rejected = rejected, created
	}
	check(t, created, 201, "")
	check(t, rejected, 409, "AUTH_ALREADY_INITIALIZED")
	if rejected.Header().Get("Set-Cookie") != "" {
		t.Fatal("duplicate initialization set a cookie")
	}
	old := cookie(t, created)
	oldRequest := request("state", "", old)
	done := s.SessionDone(oldRequest)
	checkDone(t, done, false)
	s.Close()
	checkDone(t, done, true)
	s, mux = start(t, db)
	if !s.Authenticated(oldRequest) {
		t.Fatal("restart lost persisted session")
	}
	state := run(mux, "state", "", old)
	check(t, state, 200, "")
	if !strings.Contains(state.Body.String(), `"account":{"id":"owner","username":"账号"}`) {
		t.Fatal(state.Body)
	}
	login := run(mux, "login", credentials, nil)
	check(t, login, 200, "")
	other := cookie(t, login)
	otherRequest := request("state", "", other)
	done, otherDone := s.SessionDone(oldRequest), s.SessionDone(otherRequest)
	if done != s.SessionDone(oldRequest) || done == otherDone {
		t.Fatal("expected one expiry timer per session")
	}
	change := run(mux, "password", `{"currentPassword":"first password","newPassword":"second password"}`, old)
	check(t, change, 204, "")
	current := cookie(t, change)
	if current.Value == old.Value || current.Value == other.Value {
		t.Fatal("password change did not rotate session")
	}
	checkDone(t, done, true)
	checkDone(t, otherDone, true)
	if s.Authenticated(oldRequest) || s.Authenticated(otherRequest) {
		t.Fatal("old session accepted after password change")
	}
	check(t, run(mux, "login", credentials, nil), 401, "AUTH_INVALID_CREDENTIALS")
	r := request("state", "", current)
	done = s.SessionDone(r)
	checkDone(t, done, false)
	logout := run(mux, "logout", "{}", current)
	check(t, logout, 204, "")
	if cookie(t, logout).MaxAge >= 0 || s.Authenticated(r) {
		t.Fatal("logout failed to expire session")
	}
	checkDone(t, done, true)
	checkDone(t, s.SessionDone(r), true)
	check(t, run(mux, "logout", "", nil), 204, "")
}

func TestExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db := testDB(t)
		s, _ := start(t, db)
		r := request("state", "", &http.Cookie{Name: cookieName, Value: strings.Repeat("k", 43)})
		if _, err := s.db.SQL().Exec("INSERT INTO auth_session VALUES (?, ?)", sessionDigest(r), time.Now().Add(lifetime).UnixMilli()); err != nil {
			t.Fatal(err)
		}
		done := s.SessionDone(r)
		checkDone(t, done, false)
		time.Sleep(lifetime)
		synctest.Wait()
		checkDone(t, done, true)
		if s.Authenticated(r) {
			t.Fatal("expired session accepted")
		}
	})
}

func TestRateLimitBeforeDecode(t *testing.T) {
	s, mux := start(t, testDB(t))
	started := time.Now()
	for range passwordAttempts {
		check(t, run(mux, "login", `{"Username":"case","password":"ignored"}`, nil), 400, "HTTP_INVALID_REQUEST")
	}
	limited := run(mux, "initialize", "{", nil)
	check(t, limited, 429, "AUTH_RATE_LIMITED")
	if limited.Header().Get("RateLimit") == "" || limited.Header().Get("Retry-After") == "" {
		t.Fatal("missing rate limit headers")
	}
	check(t, run(mux, "state", "", nil), 200, "")
	check(t, run(mux, "logout", "", nil), 204, "")
	peer := netip.MustParseAddrPort(request("login", "", nil).RemoteAddr).Addr()
	if remaining, _ := s.limiter.attempt(peer, started.Add(2*time.Minute)); remaining != passwordAttempts-1 {
		t.Fatal("rate limit did not reset")
	}
}

func TestRejectBusyAndCancelled(t *testing.T) {
	s, mux := start(t, testDB(t))
	s.queue <- struct{}{}
	s.queue <- struct{}{}
	check(t, run(mux, "login", credentials, nil), 429, "AUTH_BUSY")
	<-s.queue
	<-s.queue
	s.compute <- struct{}{}
	r := request("initialize", credentials, nil)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	mux.ServeHTTP(httptest.NewRecorder(), r.WithContext(ctx))
	if len(s.queue) != 0 {
		t.Fatal("cancelled attempt retained queue slot")
	}
	<-s.compute
}

func TestLateAccountWrites(t *testing.T) {
	db := testDB(t)
	s, _ := start(t, db)
	if _, err := s.db.SQL().Exec("INSERT INTO auth_owner VALUES ('owner','user',x'00',x'00',2)"); err != nil {
		t.Fatal(err)
	}
	// 已核对过的旧版本在改密后不能重新建立会话。
	w := httptest.NewRecorder()
	if err := s.establish(w, request("login", "", nil), owner{version: 1}, false); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("late login: %v", err)
	}
	// 密码核对期间注销，事务必须拒绝之后的密码写入。
	replacement := owner{version: 2, salt: []byte{1}, hash: []byte{1}}
	if err := s.establish(w, request("password", "", nil), replacement, true); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("late password change: %v", err)
	}
	if w.Header().Get("Set-Cookie") != "" {
		t.Fatal("rejected request received a cookie")
	}
	var count int
	if err := s.db.SQL().QueryRow("SELECT count(*) FROM auth_session").Scan(&count); err != nil || count != 0 {
		t.Fatalf("late session count %d: %v", count, err)
	}
}

func TestHandshakeSharesOnlyRequestVerification(t *testing.T) {
	s, mux := start(t, testDB(t))
	cookie := &http.Cookie{Name: cookieName, Value: strings.Repeat("z", 43)}
	r := request("state", "", cookie)
	if _, err := s.db.SQL().Exec("INSERT INTO auth_session VALUES (?, ?)", sessionDigest(r), time.Now().Add(lifetime).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	called := false
	s.RequireSession(http.HandlerFunc(func(_ http.ResponseWriter, verified *http.Request) {
		called = true
		done := s.SessionDone(verified)
		// Remove the row without sending a revocation, to detect any second query.
		if _, err := s.db.SQL().Exec("DELETE FROM auth_session"); err != nil {
			t.Fatal(err)
		}
		if s.SessionID(verified) == "" || s.SessionDone(verified) != done || !s.Authenticated(verified) {
			t.Fatal("lost handshake verification")
		}
		if s.Authenticated(r) {
			t.Fatal("verification escaped the request")
		}
		check(t, run(mux, "logout", "{}", cookie), 204, "")
		checkDone(t, done, true)
		if s.SessionID(verified) != "" || s.Authenticated(verified) {
			t.Fatal("revoked request still authorized")
		}
	})).ServeHTTP(httptest.NewRecorder(), r)
	if !called {
		t.Fatal("valid session rejected")
	}
}
