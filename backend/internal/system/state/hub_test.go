package state

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/0honus0/nexus-terminal/backend/internal/infra/httpserver"
	"github.com/0honus0/nexus-terminal/backend/internal/system/module"
	"github.com/coder/websocket"
	"github.com/google/uuid"
)

type testAuth struct {
	module.Auth
	done func(*http.Request) <-chan struct{}
}

func (a testAuth) SessionDone(r *http.Request) <-chan struct{} { return a.done(r) }

func testHandler(t *testing.T, h *Hub, done func(*http.Request) <-chan struct{}) http.Handler {
	t.Helper()
	routes := new(httpserver.Router)
	if err := h.Register(&module.Context{WS: routes.Group("/api").Sockets(), Auth: testAuth{done: done}}); err != nil {
		t.Fatal(err)
	}
	handler, err := routes.Build(func(next http.Handler) http.Handler { return next }, http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	return httpserver.OriginPolicy{Next: handler}
}

func serve(t *testing.T, h *Hub) (string, chan struct{}) {
	t.Helper()
	session := make(chan struct{})
	mux := testHandler(t, h, func(*http.Request) <-chan struct{} { return session })
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	t.Cleanup(h.Close)
	return ts.URL, session
}

func dial(t *testing.T, base string) *websocket.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, base+"/api/state/ws", &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": {base}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.CloseNow() })
	return c
}

func send(t *testing.T, c *websocket.Conn, action string, key topic) {
	t.Helper()
	data, err := json.Marshal(map[string]any{"type": action, "topic": key})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if err := c.Write(ctx, websocket.MessageText, data); err != nil {
		t.Fatal(err)
	}
}

func next(t *testing.T, c *websocket.Conn) snapshot {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	kind, data, err := c.Read(ctx)
	if err != nil || kind != websocket.MessageText {
		t.Fatalf("read %d: %v", kind, err)
	}
	var m struct {
		snapshot
		Code string `json:"code"`
	}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	switch m.Type {
	case "snapshot":
		if err := uuid.Validate(m.InstanceID); err != nil || len(m.State) == 0 {
			t.Fatalf("bad snapshot: %s", data)
		}
	case "unavailable":
		if m.Code != "STATE_TOPIC_UNAVAILABLE" {
			t.Fatalf("bad error: %s", data)
		}
	default:
		t.Fatalf("unexpected frame: %s", data)
	}
	return m.snapshot
}

func TestSubscriptionLifecycle(t *testing.T) {
	var h Hub
	key := topic{"@nexus-terminal/settings", "preferences"}
	value := map[string]string{"locale": "zh"}
	h.Publish(key.PluginID, key.Name, value)
	value["locale"] = "en"
	base, _ := serve(t, &h)
	c := dial(t, base)
	send(t, c, "subscribe", topic{Name: key.Name})
	if got := next(t, c); got.Type != "unavailable" || got.Topic.PluginID != "" {
		t.Fatal(got)
	}
	send(t, c, "subscribe", key)
	initial := next(t, c)
	if initial.Topic != key || string(initial.State) != `{"locale":"zh"}` || initial.Revision != 0 {
		t.Fatal(initial)
	}
	h.Publish(key.PluginID, key.Name, value)
	h.Publish(key.PluginID, key.Name, value)
	got := next(t, c)
	if got.Revision != 1 || string(got.State) != `{"locale":"en"}` || got.InstanceID != initial.InstanceID {
		t.Fatal(got)
	}

	// resync 充当处理完 unsubscribe 的屏障，且不新增订阅。
	send(t, c, "unsubscribe", key)
	send(t, c, "resync", key)
	if got := next(t, c); got.Revision != 1 {
		t.Fatal(got)
	}
	h.Publish(key.PluginID, key.Name, 2)
	h.Publish(key.PluginID, key.Name, 3)
	send(t, c, "subscribe", key)
	if got := next(t, c); got.Revision != 3 || string(got.State) != "3" {
		t.Fatal(got)
	}
	h.Revoke(key.PluginID, key.Name)
	if got := next(t, c); got.Type != "unavailable" || got.Topic != key {
		t.Fatal(got)
	}
	h.Publish(key.PluginID, key.Name, nil)
	send(t, c, "subscribe", key)
	reset := next(t, c)
	if reset.InstanceID == initial.InstanceID || reset.Revision != 0 || string(reset.State) != "null" {
		t.Fatal(reset)
	}

	c.CloseNow()
	again := dial(t, base)
	send(t, again, "subscribe", key)
	if got := next(t, again); got.InstanceID != reset.InstanceID {
		t.Fatal(got)
	}
}

func TestSessionAndOrigin(t *testing.T) {
	var h Hub
	base, session := serve(t, &h)
	reject := func(headers http.Header, status int) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		c, res, err := websocket.Dial(ctx, base+"/api/state/ws", &websocket.DialOptions{HTTPHeader: headers})
		if c != nil {
			c.CloseNow()
		}
		if err == nil || res == nil || res.StatusCode != status {
			t.Fatalf("expected %d, response=%v err=%v", status, res, err)
		}
	}
	reject(http.Header{"Origin": {"https://example.org"}}, http.StatusForbidden)
	reject(http.Header{"Origin": {"null"}}, http.StatusForbidden)
	reject(http.Header{"Sec-Fetch-Site": {"cross-site"}}, http.StatusForbidden)
	c := dial(t, base)
	close(session)
	expectClose(t, c, 4001)
	reject(nil, http.StatusUnauthorized)
}

func expectClose(t *testing.T, c *websocket.Conn, want websocket.StatusCode) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	_, _, err := c.Read(ctx)
	if websocket.CloseStatus(err) != want {
		t.Fatalf("expected %d, got %v", want, err)
	}
}

func TestRejectedMessages(t *testing.T) {
	var h Hub
	base, _ := serve(t, &h)
	for _, text := range []string{
		`{"type":"write","topic":{"name":"data"}}`,
		`{"type":"subscribe","topic":{"name":"data","pluginId":null}}`,
		`{"type":"subscribe","topic":{"name":"data","pluginId":""}}`,
		`{"type":"subscribe","topic":{"name":"data","extra":true}}`,
		`{"type":"subscribe","topic":{"name":".bad"}}`,
		`{"type":"subscribe","topic":{"name":"ok"},"extra":false}`,
		`{"type":"subscribe","topic":{"Name":"data"}}`,
		`{"type":"subscribe","topic":{"name":"data"}}{}`,
	} {
		if _, _, ok := parseCommand([]byte(text)); ok {
			t.Fatalf("accepted %q", text)
		}
	}
	for _, tc := range []struct {
		kind websocket.MessageType
		text string
		code websocket.StatusCode
	}{
		{websocket.MessageText, `{}`, websocket.StatusPolicyViolation},
		{websocket.MessageBinary, `{"type":"subscribe","topic":{"name":"data"}}`, websocket.StatusPolicyViolation},
		{websocket.MessageText, strings.Repeat("a", commandLimit+1), websocket.StatusMessageTooBig},
	} {
		c := dial(t, base)
		if err := c.Write(t.Context(), tc.kind, []byte(tc.text)); err != nil {
			t.Fatal(err)
		}
		expectClose(t, c, tc.code)
	}
}

func TestConcurrentPublishAndClose(t *testing.T) {
	var h Hub
	base, _ := serve(t, &h)
	key := topic{Name: "plugin.runtime"}
	h.Publish("", key.Name, 0)
	sockets := []*websocket.Conn{dial(t, base), dial(t, base)}
	for _, c := range sockets {
		send(t, c, "subscribe", key)
		next(t, c)
	}
	var wg sync.WaitGroup
	for i := range 24 {
		wg.Go(func() { h.Publish("", key.Name, i+1) })
	}
	wg.Wait()
	for i := range 24 {
		first := next(t, sockets[0])
		second := next(t, sockets[1])
		if first.Revision != uint64(i+1) || second.Revision != first.Revision || string(first.State) != string(second.State) {
			t.Fatalf("out of order: %v %v", first, second)
		}
	}

	start := make(chan struct{})
	for i := range 8 {
		wg.Go(func() {
			<-start
			h.Publish("", key.Name, i+100)
		})
		wg.Go(func() {
			<-start
			h.Close()
		})
	}
	close(start)
	wg.Wait()
	if len(h.clients) != 0 || len(h.topics) != 0 {
		t.Fatal("closed hub retained state")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	c, res, err := websocket.Dial(ctx, base+"/api/state/ws", nil)
	if c != nil {
		c.CloseNow()
	}
	if err == nil || res == nil || res.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("closed hub accepted socket, response=%v err=%v", res, err)
	}
}

func TestBoundedQueue(t *testing.T) {
	c := &client{out: make(chan delivery, 3), slow: make(chan struct{})}
	c.enqueue(delivery{data: make([]byte, maxQueuedBytes)})
	c.enqueue(delivery{data: []byte("overflow")})
	c.enqueue(delivery{data: []byte("late publish")})
	select {
	case <-c.slow:
		if len(c.out) != 1 {
			t.Fatal("queued over limit")
		}
	default:
		t.Fatal("overflow did not close client")
	}
}

func TestCloseCancelsPendingUpgrade(t *testing.T) {
	checking := make(chan struct{})
	released := make(chan struct{})
	var h Hub
	mux := testHandler(t, &h, func(r *http.Request) <-chan struct{} {
		close(checking)
		<-r.Context().Done()
		close(released)
		return make(chan struct{})
	})
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	w := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(ctx, "GET", "/api/state/ws", nil)
	req.Header.Set("Upgrade", "websocket")
	go mux.ServeHTTP(w, req)
	<-checking
	h.Close()
	select {
	case <-released:
	default:
		t.Fatal("returned from close without draining session lookup")
	}
	if ctx.Err() != nil || w.Code != http.StatusServiceUnavailable {
		t.Fatalf("pending upgrade was not canceled by hub: %v, %d", ctx.Err(), w.Code)
	}
}

func TestLargeSnapshotDelivery(t *testing.T) {
	var h Hub
	base, _ := serve(t, &h)
	core := topic{Name: "plugin.runtime"}
	plugin := topic{PluginID: "@test/large", Name: "items"}
	// One payload only exceeds the budget after encoding the envelope.
	// The other grows beyond it through JSON escaping alone.
	value := strings.Repeat("x", maxQueuedBytes-2)
	escaped := strings.Repeat("<", maxQueuedBytes/6+1)
	h.Publish(core.PluginID, core.Name, value)
	h.Publish(plugin.PluginID, plugin.Name, escaped)
	for range 2 {
		c := dial(t, base)
		c.SetReadLimit(2 * maxQueuedBytes)
		send(t, c, "subscribe", core)
		send(t, c, "subscribe", plugin)
		for _, want := range []struct {
			key   topic
			value string
		}{{core, value}, {plugin, escaped}} {
			got := next(t, c)
			var decoded string
			if got.Topic != want.key || json.Unmarshal(got.State, &decoded) != nil || decoded != want.value {
				t.Fatal("missing or corrupt large snapshot", want.key)
			}
		}
		send(t, c, "resync", plugin)
		if got := next(t, c); got.Topic != plugin || got.Revision != 0 {
			t.Fatal("large snapshot did not resync")
		}
		c.CloseNow()
	}
}

func TestQueuedSnapshotOwnership(t *testing.T) {
	key := topic{Name: "sample"}
	c := &client{out: make(chan delivery, 3), slow: make(chan struct{}), subscribed: map[topic]bool{}}
	h := Hub{clients: map[*client]struct{}{c: {}}}
	large := strings.Repeat("x", maxQueuedBytes)
	h.Publish("", key.Name, large)
	h.command(c, "subscribe", key)
	h.Publish("", key.Name, "new")
	old := <-c.out
	if old.data != nil || h.resolve(c, old) != nil {
		t.Fatal("retained a superseded large snapshot")
	}
	var got snapshot
	if json.Unmarshal(h.resolve(c, <-c.out), &got) != nil || got.Revision != 1 || string(got.State) != `"new"` || c.queued.Load() != 0 {
		t.Fatal("lost the replacement or retained its queue budget")
	}
	h.Publish("", key.Name, large)
	h.Revoke("", key.Name)
	h.Publish("", key.Name, large)
	if h.resolve(c, <-c.out) != nil || json.Unmarshal(h.resolve(c, <-c.out), &got) != nil || got.Type != "unavailable" {
		t.Fatal("revoked instance delivered data from a replacement")
	}
	h.command(c, "resync", key)
	h.Publish("", key.Name, "current")
	if json.Unmarshal(h.resolve(c, <-c.out), &got) != nil || string(got.State) != `"current"` || len(c.out) != 0 {
		t.Fatal("one-shot resync lost its response or subscribed the client")
	}
	h.Publish("", key.Name, large)
	for range cap(c.out) + 1 {
		h.command(c, "resync", key)
	}
	select {
	case <-c.slow:
	default:
		t.Fatal("large snapshot references bypassed queue capacity")
	}
}
