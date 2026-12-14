// Package backend connects the marketplace to trusted plugin implementations.
// A plugin can serve requests only after registration and the install commit.
package backend

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/0honus0/nexus-terminal/internal/plugin/catalog"
	"github.com/0honus0/nexus-terminal/internal/plugin/native"
)

var errInvalid = errors.New("invalid plugin backend operation")

type Service struct {
	DB        *sql.DB
	Directory string
	Publish   func(pluginID, name string, value any)

	SessionDone    func(*http.Request) <-chan struct{}
	SessionID      func(*http.Request) string
	Username       func(context.Context) (string, error)
	PublicOrigin   string
	Revoke         func(string, string)
	RefreshAuth    func(context.Context)
	CleanupChanged func()
	KeyPath        string
	keyMu          sync.Mutex
	key            []byte

	sockets sync.WaitGroup
	loader  native.Loader
	mu      sync.Mutex
	active  map[string]*Instance
}

type Instance struct {
	service     *Service
	id          string
	lib         *native.Library
	methods     map[string]bool
	dependsOn   map[string]string
	authMethods bool
	topics      map[string]bool
	done        chan struct{}
	pauseSignal chan struct{}
	once        sync.Once
	registered  bool
	activated   bool
	// A single call at a time owns the plugin's read-modify-write sequence.
	// A waiting request can still be cancelled before entering native code.
	slot chan struct{}
	// Service.mu protects admission, confirmed origins, the in-flight tick and pending closes.
	authOrigins map[string]bool
	paused      bool
	tickCancel  context.CancelFunc
	pending     []closeEvent
	callbackMu  sync.Mutex
	request     context.Context
}

func (s *Service) Init(ctx context.Context) error {
	if _, err := s.DB.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS backend_storage (
		plugin_id TEXT NOT NULL,
		key TEXT NOT NULL,
		value BLOB NOT NULL,
		PRIMARY KEY(plugin_id,key)
	) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS backend_references (
        consumer_id TEXT NOT NULL,
        provider_id TEXT NOT NULL,
        value BLOB NOT NULL,
        PRIMARY KEY(consumer_id,provider_id)
    ) WITHOUT ROWID`); err != nil {
		return err
	}
	s.active = make(map[string]*Instance)
	s.loader.Directory = s.Directory
	if err := s.loader.Init(ctx); err != nil {
		return err
	}
	s.publishCleanup()
	return nil
}

func (s *Service) Close() {
	s.mu.Lock()
	active := s.active
	s.active = nil
	// A provider can be waiting inside a consumer's tick. Signal all
	// consumers before draining any one instance, regardless of map order.
	for _, inst := range active {
		inst.cancelTick()
	}
	s.mu.Unlock()
	for _, inst := range active {
		inst.Close()
	}
	s.sockets.Wait()
	s.loader.Close()
}

func (s *Service) Pending() bool { return s.loader.Pending() }

func (s *Service) publishCleanup() {
	if s.CleanupChanged != nil {
		s.CleanupChanged()
	}
}

func (s *Service) Prepare(ctx context.Context, source native.Source, m catalog.Manifest) (*Instance, error) {
	if !m.Native() || !m.Supported() || m.Validate() != nil {
		return nil, errInvalid
	}
	inst := &Instance{service: s, id: m.Name, slot: make(chan struct{}, 1),
		methods: make(map[string]bool), dependsOn: m.Nexus.DependsOn, authMethods: m.Nexus.AuthMethods,
		done: make(chan struct{}), pauseSignal: make(chan struct{}), topics: make(map[string]bool)}
	pending := s.loader.Pending()
	lib, err := s.loader.Open(ctx, source, inst.callback)
	if err != nil {
		s.publishCleanup()
		return nil, err
	}
	inst.lib = lib
	data, err := lib.Call(ctx, "plugin.register", []byte("{}"))
	if ctx.Err() != nil {
		inst.Close()
		return nil, ctx.Err()
	}
	var registration struct {
		SchemaVersion int      `json:"schemaVersion"`
		PluginID      string   `json:"pluginId"`
		Version       string   `json:"version"`
		Methods       []string `json:"methods"`
	}
	if err != nil || json.Unmarshal(data, &registration) != nil || registration.SchemaVersion != 1 ||
		registration.PluginID != m.Name || registration.Version != m.Version ||
		len(registration.Methods) == 0 {
		inst.Close()
		return nil, errInvalid
	}
	for _, method := range registration.Methods {
		switch method {
		case "http.handle", "http.resume", "request.resume", "rpc.handle", "ws.handle", "stream.handle", "plugin.tick", "plugin.stop":
			if !inst.methods[method] {
				inst.methods[method] = true
				continue
			}
		}
		inst.Close()
		return nil, errInvalid
	}
	if inst.methods["http.resume"] && !inst.methods["http.handle"] ||
		inst.methods["request.resume"] && (inst.authMethods || !inst.methods["plugin.stop"] || (!inst.methods["http.handle"] && !inst.methods["rpc.handle"])) ||
		!inst.methods["http.handle"] && !inst.methods["rpc.handle"] && !inst.methods["ws.handle"] ||
		inst.authMethods && !(inst.methods["http.handle"] && inst.methods["rpc.handle"]) {
		inst.Close()
		return nil, errInvalid
	}
	inst.registered = true
	// Reusing the last idle image clears the restart hint.
	if pending && !s.loader.Pending() {
		s.publishCleanup()
	}
	return inst, nil
}

func (inst *Instance) Close() {
	inst.once.Do(func() {
		inst.service.mu.Lock()
		close(inst.done)
		inst.cancelTick()
		// plugin.stop owns all remaining resources after retirement.
		inst.pending = nil
		inst.service.mu.Unlock()
		inst.slot <- struct{}{}
		defer func() { <-inst.slot }()
		reusable := inst.registered
		if inst.activated && inst.methods["plugin.stop"] {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			data, err := inst.dispatch(context.WithValue(ctx, stopKey{}, true), "plugin.stop", []byte("{}"))
			reusable = inst.reportLifecycle("PLUGIN_STOP_FAILED", data, err) && ctx.Err() == nil
			cancel()
		}
		if inst.service.Revoke != nil {
			for name := range inst.topics {
				inst.service.Revoke(inst.id, name)
			}
		}
		if reusable {
			inst.lib.Close()
		} else {
			inst.lib.Discard()
		}
		inst.service.publishCleanup()
	})
}

// The marketplace serializes changes. Hold the new instance's slot while
// draining its predecessor, so both versions never write the same state.
func (s *Service) Activate(id string, inst *Instance) {
	if inst != nil {
		inst.slot <- struct{}{}
		defer s.release(inst)
	}
	s.mu.Lock()
	old := s.active[id]
	if inst == nil {
		delete(s.active, id)
	} else {
		s.active[id] = inst
	}
	s.mu.Unlock()
	if old != nil && old != inst {
		old.Close()
	}
	if inst != nil && old != inst {
		inst.activated = true
		if inst.methods["plugin.tick"] {
			go inst.tick()
		}
	}
}

// Pause prevents writes racing with deletion of a plugin's SQLite rows.
// Drain before opening the transaction, since requests may also need the DB.
func (s *Service) Pause(id string) func() {
	s.mu.Lock()
	inst := s.active[id]
	if inst == nil {
		s.mu.Unlock()
		return func() {}
	}
	if !inst.paused && inst.pauseSignal != nil {
		close(inst.pauseSignal)
	}
	inst.paused = true
	inst.cancelTick()
	s.mu.Unlock()
	inst.slot <- struct{}{}
	<-inst.slot
	return func() {
		s.mu.Lock()
		inst.paused = false
		inst.pauseSignal = make(chan struct{})
		drain := s.claimPending(inst)
		s.mu.Unlock()
		if drain {
			s.release(inst)
		}
	}
}

var errUnavailable = errors.New("HTTP_NOT_FOUND")

type stopKey struct{}
type callKey struct{ id string }

func (s *Service) instance(id string) *Instance {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.active[id]
}

func (s *Service) acquire(ctx context.Context, inst *Instance, method string) error {
	if inst == nil || ctx.Value(callKey{inst.id}) != nil {
		return errUnavailable
	}
	select {
	case inst.slot <- struct{}{}:
	case <-inst.done:
		return errUnavailable
	case <-ctx.Done():
		return ctx.Err()
	}
	s.mu.Lock()
	ok := s.active[inst.id] == inst && (!inst.paused || ctx.Value(stopKey{}) != nil) && inst.methods[method]
	s.mu.Unlock()
	if !ok {
		s.release(inst)
		return errUnavailable
	}
	return nil
}

func (s *Service) invoke(ctx context.Context, inst *Instance, method string, input []byte) ([]byte, error) {
	if inst != nil && inst.methods["request.resume"] && (method == "http.handle" || method == "rpc.handle") && ctx.Value(stopKey{}) == nil {
		return s.resumable(ctx, inst, method, input)
	}
	if err := s.acquire(ctx, inst, method); err != nil {
		return nil, err
	}
	defer s.release(inst)
	return inst.dispatch(ctx, method, input)
}

func (inst *Instance) dispatch(ctx context.Context, method string, input []byte) ([]byte, error) {
	ctx = context.WithValue(ctx, callKey{inst.id}, true)
	inst.callbackMu.Lock()
	inst.request = ctx
	inst.callbackMu.Unlock()
	defer func() { inst.callbackMu.Lock(); inst.request = nil; inst.callbackMu.Unlock() }()
	return inst.lib.Call(ctx, method, input)
}

// AuthReady reports marketplace configuration. Without a fixed public
// origin this registry is shared by all sites; login requests use AuthReadyAt.
func (s *Service) AuthReady(ctx context.Context, id string) bool {
	return s.AuthReadyAt(ctx, id, s.PublicOrigin)
}

func (s *Service) AuthReadyAt(ctx context.Context, id, origin string) bool {
	inst := s.instance(id)
	if inst == nil || !inst.authMethods {
		return false
	}
	input, err := json.Marshal(map[string]any{"method": "auth.status", "input": map[string]string{"origin": origin}})
	if err != nil {
		return false
	}
	// Record the result before releasing the slot, so a later configuration
	// write cannot be overtaken by an earlier status response.
	if s.acquire(ctx, inst, "rpc.handle") != nil {
		return false
	}
	defer s.release(inst)
	raw, err := inst.dispatch(ctx, "rpc.handle", input)
	var response struct {
		Status int
		Body   struct{ Ready bool }
	}
	if ctx.Err() != nil {
		return false
	}
	ready := err == nil && json.Unmarshal(raw, &response) == nil && response.Status == 200 && response.Body.Ready
	inst.recordAuth(origin, ready)
	return ready
}

const maxAuthOrigins = 32

// An empty origin describes the provider as a whole, never a wildcard.
func (inst *Instance) recordAuth(origin string, ready bool) {
	inst.service.mu.Lock()
	defer inst.service.mu.Unlock()
	switch {
	case origin == "":
		if !ready {
			inst.authOrigins = nil
		}
	case !ready:
		delete(inst.authOrigins, origin)
	case len(origin) <= 1024 && len(inst.authOrigins) < maxAuthOrigins:
		if inst.authOrigins == nil {
			inst.authOrigins = make(map[string]bool)
		}
		inst.authOrigins[origin] = true
	}
}

// AuthLastReady is only for rendering the login method list on timeout.
func (s *Service) AuthLastReady(id, origin string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	inst := s.active[id]
	return inst != nil && inst.authMethods && !inst.paused && inst.authOrigins[origin]
}

func (s *Service) AuthCall(ctx context.Context, id string, input []byte) ([]byte, error) {
	inst := s.instance(id)
	if inst == nil || !inst.authMethods {
		return nil, errUnavailable
	}
	data, err := s.invoke(ctx, inst, "http.handle", input)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return data, err
}
