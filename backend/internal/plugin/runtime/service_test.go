package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/0honus0/nexus-terminal/backend/internal/infra/httpserver"
	"github.com/0honus0/nexus-terminal/backend/internal/infra/sqlite"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/store"
	"github.com/0honus0/nexus-terminal/backend/internal/system/module"
	"github.com/google/uuid"
)

func testStorage(t *testing.T) *store.Service {
	t.Helper()
	db, err := sqlite.Open(t.Context(), filepath.Join(t.TempDir(), "data.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	records := new(store.Service)
	if err := records.Register(&module.Context{DB: db.Scope("store")}); err != nil {
		t.Fatal(err)
	}
	if err := db.Initialize(t.Context()); err != nil {
		t.Fatal(err)
	}
	return records
}

func TestScopedCallbacks(t *testing.T) {
	s := Service{Storage: testStorage(t), Directory: t.TempDir()}
	if err := s.Init(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	first := Instance{service: &s, id: "one"}
	second := Instance{service: &s, id: "two", request: t.Context()}
	const query = `{"key":"example"}`
	if _, err := first.callback("storage.set", []byte(`{"key":"example","value":1}`)); err == nil {
		t.Fatal("staged plugin wrote data")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	first.request = ctx
	for _, bad := range []string{`{}`, `{"key":"bad key","value":1}`, query, strings.Repeat(" ", 1<<20) + query} {
		if _, err := first.callback("storage.set", []byte(bad)); err == nil {
			t.Fatal("invalid write accepted")
		}
	}
	for _, value := range []string{"1", `{"color":"blue"}`, `"` + strings.Repeat("<", 900000) + `"`} {
		if _, err := first.callback("storage.set", []byte(`{"key":"example","value":`+value+"}")); err != nil {
			t.Fatal(err)
		}
		result, err := first.callback("storage.get", []byte(query))
		if err != nil || string(result) != `{"value":`+value+"}" {
			t.Fatalf("round trip failed: %v", err)
		}
	}
	result, err := second.callback("storage.get", []byte(query))
	if err != nil || string(result) != `{"value":null}` {
		t.Fatal("shared storage across plugins")
	}
	data, err := first.callback("host.uuid", []byte("{}"))
	var id struct{ ID string }
	if err != nil || json.Unmarshal(data, &id) != nil || uuid.Validate(id.ID) != nil {
		t.Fatal("invalid UUID")
	}
	cancel()
	if _, err := first.callback("storage.get", []byte(query)); err == nil {
		t.Fatal("stale callback accepted")
	}
}

func TestAuthOriginHints(t *testing.T) {
	s := Service{Storage: testStorage(t), Directory: t.TempDir()}
	if err := s.Init(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	const id, origin = "login", "https://example.test"
	inst := &Instance{service: &s, id: id, methods: map[string]bool{"login.status": true}, request: t.Context(), slot: make(chan struct{}, 1)}
	s.active[id] = inst
	defer delete(s.active, id)
	inst.recordAuth("", true)
	if inst.LastReady(origin) || inst.LastReady("") {
		t.Fatal("global status confirmed an individual origin")
	}
	inst.recordAuth(origin, true)
	if !inst.LastReady(origin) || inst.LastReady(origin+":8443") {
		t.Fatal("origin mismatch")
	}
	resume := s.Pause(id)
	if inst.LastReady(origin) {
		t.Fatal("paused provider visible")
	}
	resume()
	inst.recordAuth(origin, false)
	if inst.LastReady(origin) {
		t.Fatal("negative status kept a previous hint")
	}
	for _, method := range []string{"storage.set", "storage.delete"} {
		inst.recordAuth(origin, true)
		if _, err := inst.callback(method, []byte(`{"key":"config","value":1}`)); err != nil {
			t.Fatal(err)
		}
		if inst.LastReady(origin) {
			t.Fatal("stale hint after", method)
		}
	}
	inst.recordAuth(origin, true)
	for i := range maxAuthOrigins * 2 {
		inst.recordAuth(fmt.Sprintf("https://site%d.test", i), true)
	}
	if len(inst.authOrigins) > maxAuthOrigins {
		t.Fatal("unbounded origin cache")
	}
	s.active[id] = &Instance{methods: map[string]bool{"login.status": true}}
	if inst.LastReady(origin) {
		t.Fatal("replacement inherited old hints")
	}
}

type testSessions struct{ done <-chan struct{} }

func (a testSessions) SessionDone(*http.Request) <-chan struct{} { return a.done }
func (testSessions) SessionID(*http.Request) string              { return "owner-session" }
func (testSessions) Username(context.Context) (string, error)    { return "owner", nil }

func testHandler(t *testing.T, s *Service) http.Handler {
	t.Helper()
	routes := new(httpserver.Router)
	s.registerHTTP(routes.Group("/api/plugins"))
	handler, err := routes.Build(func(next http.Handler) http.Handler { return next }, http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	return httpserver.OriginPolicy{Next: handler}
}

func TestRouting(t *testing.T) {
	s := Service{}
	mux := testHandler(t, &s)
	const base = "/api/plugins/%40test%2Fbackend/path"
	for _, tc := range []struct {
		method, path, body string
		status             int
	}{
		{"GET", base, "", 404},
		{"GET", base + "?v=1&v=2", "", 400},
		{"POST", base, "[]", 400},
		{"TRACE", base, "", 405},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		r.Header.Set("Content-Type", "application/json")
		mux.ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Fatalf("%s %s = %d", tc.method, tc.path, w.Code)
		}
	}
	for _, tc := range []struct {
		raw    string
		status int
	}{
		{`{"status":201,"body":{"id":1}}`, 201},
		{`{"status":204}`, 204},
		{`{"status":409,"body":{"code":"ITEM_CONFLICT"}}`, 409},
		{`{"status":409,"body":{"code":"unsafe details"}}`, 502},
		{`{"status":301,"body":{}}`, 502},
		{`{"status":200}`, 502},
		{`invalid`, 502},
	} {
		w := httptest.NewRecorder()
		respond(t.Context(), w, nil, "GET", []byte(tc.raw))
		if w.Code != tc.status || strings.Contains(w.Body.String(), "unsafe details") {
			t.Fatal(tc.raw, w.Code, w.Body)
		}
	}
}

func TestCancelledQueueAndPause(t *testing.T) {
	inst := &Instance{id: "test", slot: make(chan struct{}, 1)}
	s := Service{active: map[string]*Instance{inst.id: inst}}
	inst.slot <- struct{}{}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.handleHTTP(ctx, inst, nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	<-inst.slot
	resume := s.Pause(inst.id)
	if _, err := s.handleHTTP(t.Context(), inst, nil); !errors.Is(err, errUnavailable) {
		t.Fatal(err)
	}
	resume()
	if inst.paused {
		t.Fatal("rollback did not resume the instance")
	}
}
