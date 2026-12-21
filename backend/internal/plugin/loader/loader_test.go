package loader

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"testing/synctest"

	"github.com/0honus0/nexus-terminal/backend/internal/hostapi"
	"github.com/0honus0/nexus-terminal/backend/internal/infra/httpserver"
	"github.com/0honus0/nexus-terminal/backend/internal/infra/httpserver/api"
	"github.com/0honus0/nexus-terminal/backend/internal/infra/sqlite"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/builtin"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/registry/api"
	"github.com/0honus0/nexus-terminal/backend/internal/system/auth"
	"github.com/0honus0/nexus-terminal/backend/internal/system/module"
	"github.com/uptrace/bun"
)

type emptyInstallations struct{ registryapi.Installations }

func (emptyInstallations) Load(context.Context) ([]registryapi.Installation, error) { return nil, nil }
func (emptyInstallations) PublishRevision(string)                                   {}

type sample struct {
	register func(*hostapi.AppContext) error
	start    func(context.Context) error
	close    func()
}

func (s sample) Register(ctx *hostapi.AppContext) error { return s.register(ctx) }

func (s sample) Init(ctx context.Context) error {
	if s.start != nil {
		return s.start(ctx)
	}
	return nil
}

func (s sample) Close() {
	if s.close != nil {
		s.close()
	}
}

type testAuth struct{ auth.Service }

func (*testAuth) Authenticated(r *http.Request) bool { return r.Header.Get("Authorization") != "" }
func (a *testHost) Publish(owner string, topic string, value any) {
	if owner != "" {
		a.events = append(a.events, owner+"/"+topic)
	}
	if topic == "plugin.runtime" {
		for _, state := range value.([]registryapi.RuntimeInfo) {
			a.runtimes = append(a.runtimes, state.ID)
		}
	}
}
func (a *testHost) Revoke(owner, topic string) { a.events = append(a.events, "-"+owner+"/"+topic) }

type testHost struct {
	routes    httpserver.Router
	factories []builtin.Factory
	runtimes  []string
	events    []string
	life      module.Lifecycle
}

func (a *testHost) declare(id string, register func(*hostapi.AppContext) error) {
	a.factories = append(a.factories, builtin.Factory{ID: id, New: func() builtin.Plugin { return sample{register: register} }})
}

func (a *testHost) start(t *testing.T) (http.Handler, error) {
	t.Helper()
	dir := t.TempDir()
	db, err := sqlite.Open(t.Context(), filepath.Join(dir, "test.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		a.life.Close()
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})

	group := a.routes.Group("/api")
	host := &module.Registrar{
		Database: db, Life: &a.life, Context: module.Context{
			Directory: dir, Public: a.routes.Public(), HTTP: group, WS: group.Sockets(), Auth: new(testAuth), State: a,
		},
	}
	if err := register(t.Context(), host, a.factories); err != nil {
		return nil, err
	}
	handler, err := a.routes.Build(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !host.Auth.Authenticated(r) {
				w.WriteHeader(401)
				return
			}
			next.ServeHTTP(w, r)
		})
	}, http.NotFoundHandler())
	if err != nil {
		return nil, err
	}
	if err := db.Initialize(t.Context()); err != nil {
		return nil, err
	}
	return handler, a.life.Start(t.Context())
}

func TestConflictingRoutesPreventInitialization(t *testing.T) {
	app := new(testHost)
	app.declare("@sample/example", func(ctx *hostapi.AppContext) error {
		ctx.HTTP.GET("/data", func(c httpapi.Request) { c.Fail(404, "NOT_FOUND") })
		return ctx.Host.DB.Register(func(context.Context, bun.Tx) error {
			t.Fatal("database changed before route validation")
			return nil
		})
	})
	app.routes.Public().HandleFunc("GET /api/plugins/%40sample%2Fexample/data", http.NotFound)
	if _, err := app.start(t); err == nil {
		t.Fatal("accepted overlapping public and protected routes")
	}
}

func TestModuleIDsValidatedBeforeRegistration(t *testing.T) {
	for _, id := range []string{"", "bad/id", "@sample/first"} {
		app := new(testHost)
		register := func(*hostapi.AppContext) error {
			t.Fatalf("registered before validating %q", id)
			return nil
		}
		app.declare("@sample/first", register)
		app.declare(id, register)
		if _, err := app.start(t); err == nil {
			t.Errorf("accepted ID %q", id)
		}
	}
}

func TestModuleScopeAndDispatch(t *testing.T) {
	app := new(testHost)
	ids := []string{"@sample/one", "@sample/two"}
	var initialized []string
	for _, id := range ids {
		app.declare(id, func(app *hostapi.AppContext) error {
			if id == ids[0] {
				if err := app.Host.Plugins.RegisterInstallations(emptyInstallations{}); err != nil {
					return err
				}
			}
			app.HTTP.GET("/preferences", func(c httpapi.Request) {
				c.JSON(app.ID)
			})
			app.WS.Register("/preferences", func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("X-Module", app.ID)
				w.WriteHeader(http.StatusSwitchingProtocols)
			})
			return app.Host.DB.Register(func(context.Context, bun.Tx) error {
				initialized = append(initialized, app.ID)
				return nil
			})
		})
	}
	handler, err := app.start(t)
	if err != nil {
		t.Fatal(err)
	}
	upgrade := httptest.NewRequest("GET", "/api/plugins/%40sample%2Ftwo/preferences", nil)
	upgrade.Header.Set("Upgrade", "websocket")
	upgrade.Header.Set("Authorization", "test")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, upgrade)
	if response.Code != 101 || response.Header().Get("X-Module") != ids[1] {
		t.Fatalf("wrong WS scope: %v", response)
	}
	if !slices.Equal(initialized, ids) || !slices.Equal(app.runtimes, ids) {
		t.Fatalf("initialized %v, builtins %v, want %v", initialized, app.runtimes, ids)
	}
	for _, tc := range []struct {
		path          string
		authenticated bool
		code          int
		owner         string
	}{
		{"%40sample%2Fone/preferences", false, 401, ""},
		{"%40sample%2Fone/preferences", true, 200, ids[0]},
		{"@sample%2ftwo/preferences", true, 200, ids[1]},
		{"%40sample%2Fexternal/preferences", true, 404, ""},
	} {
		req := httptest.NewRequest("GET", "/api/plugins/"+tc.path, nil)
		if tc.authenticated {
			req.Header.Set("Authorization", "test")
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != tc.code || tc.owner != "" && w.Body.String() != strconv.Quote(tc.owner) {
			t.Errorf("request %+v: got %d %q", tc, w.Code, w.Body.String())
		}
	}
}

func TestFailedActivationUnwindsLinkedPluginsBeforePublishing(t *testing.T) {
	app := new(testHost)
	var events []string
	failure := errors.New("start failed")
	for _, id := range []string{"one", "two", "broken", "late"} {
		app.factories = append(app.factories, builtin.Factory{ID: id, New: func() builtin.Plugin {
			return sample{
				register: func(c *hostapi.AppContext) error {
					if id == "one" {
						return c.Host.Plugins.RegisterInstallations(emptyInstallations{})
					}
					return nil
				},
				start: func(context.Context) error {
					events = append(events, "start "+id)
					if id == "broken" {
						return failure
					}
					return nil
				},
				close: func() { events = append(events, "close "+id) },
			}
		}})
	}
	if _, err := app.start(t); !errors.Is(err, failure) {
		t.Fatalf("start: %v", err)
	}
	app.life.Close()
	if len(app.runtimes) > 0 || !slices.Equal(events, []string{"start one", "start two", "start broken", "close two", "close one"}) {
		t.Fatalf("events=%v runtime=%v", events, app.runtimes)
	}
}

func TestShutdownDrainsAcceptedRestoreWaitingForMutation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		app := &testHost{factories: builtin.Linked()}
		var plugins registryapi.Registry
		app.declare("observer", func(ctx *hostapi.AppContext) error {
			plugins = ctx.Host.Plugins
			return nil
		})
		handler, err := app.start(t)
		if err != nil {
			t.Fatal(err)
		}
		request := func(path string, body any, code int, result any) {
			t.Helper()
			method := http.MethodPost
			if body == nil {
				method = http.MethodGet
			}
			data, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			r := httptest.NewRequest(method, "/api/plugins/%40nexus-terminal%2Fbackup/"+path, bytes.NewReader(data))
			r.Header.Set("Authorization", "test")
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != code {
				t.Fatalf("%s: status %d, want %d", path, w.Code, code)
			}
			if result != nil {
				if err := json.NewDecoder(w.Body).Decode(result); err != nil {
					t.Fatal(err)
				}
			}
		}
		body := map[string]any{"password": "example"}
		var file json.RawMessage
		request("export", body, http.StatusOK, &file)
		body["file"] = file
		var plan struct{ Token, JobID string }
		request("preview", body, http.StatusOK, &plan)
		body["token"] = plan.Token

		closed := make(chan struct{})
		err = plugins.WithPluginData(t.Context(), plugins.Inventory().Revision, nil, func() error {
			request("restore", body, http.StatusAccepted, nil)
			go func() {
				app.life.Close()
				close(closed)
			}()
			synctest.Wait()
			request("restore", body, http.StatusServiceUnavailable, nil)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		<-closed
		var status struct{ Job struct{ ID, State string } }
		request("status", nil, http.StatusOK, &status)
		if status.Job.ID != plan.JobID || status.Job.State != "succeeded" {
			t.Fatalf("accepted job %s after shutdown: %+v", plan.JobID, status.Job)
		}
	})
}

func TestLinkedInstanceCapabilities(t *testing.T) {
	app := new(testHost)
	var contexts []*hostapi.AppContext
	for _, id := range []string{"@sample/one", "@sample/two"} {
		app.declare(id, func(c *hostapi.AppContext) error {
			contexts = append(contexts, c)
			if len(contexts) == 1 {
				return c.Host.Plugins.RegisterInstallations(emptyInstallations{})
			}
			return nil
		})
	}
	if _, err := app.start(t); err != nil {
		t.Fatal(err)
	}
	one, two := contexts[0], contexts[1]
	for _, c := range contexts {
		if c.RPC == nil || c.Log == nil || c.Host.Client == nil || !c.Host.Plugins.Inventory().Owners[c.ID].HasStorage {
			t.Fatal("missing capability", c.ID)
		}
		for _, service := range []any{c.Host.Runtime, c.Host.Plugins, c.Host.Snapshot} {
			if _, ok := service.(interface{ Close() }); ok {
				t.Fatal("host lifecycle exposed")
			}
		}
	}
	ctx := t.Context()
	secret := "private"
	if err := one.Storage.Commit(ctx, "same", json.RawMessage("1"), "same", &secret); err != nil {
		t.Fatal(err)
	}
	if got, err := two.Storage.Get(ctx, "same"); err != nil || got != nil {
		t.Fatal("storage leak", err)
	}
	if got, err := two.Storage.Secret(ctx, "same"); err != nil || got != nil {
		t.Fatal("secret leak", err)
	}
	if got, err := one.Storage.Secret(ctx, "same"); err != nil || got == nil || *got != secret {
		t.Fatal("secret not saved", err)
	}
	if _, err := one.RPC.Call(ctx, two.ID, "auth.account", nil); err == nil {
		t.Fatal("private callback dispatched as RPC")
	}
	one.State.Publish("ready", true)
	app.life.Close()
	one.State.Publish("late", false)
	if !slices.Equal(app.events, []string{one.ID + "/ready", "-" + one.ID + "/ready"}) {
		t.Fatal(app.events)
	}
}
