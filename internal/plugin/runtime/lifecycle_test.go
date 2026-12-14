package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestLifecycleIssue(t *testing.T) {
	for _, tc := range []struct{ data, want string }{
		{`{}`, ""},
		{`{"status":200,"body":{}}`, ""},
		{`{"status":500,"body":{"code":"HTTP_INTERNAL_ERROR"}}`, "HTTP_INTERNAL_ERROR"},
		{`{"status":500,"body":{"code":"private details"}}`, "PLUGIN_RESPONSE_INVALID"},
		{`{"status":500}`, "PLUGIN_RESPONSE_INVALID"},
		{`null`, "PLUGIN_RESPONSE_INVALID"},
		{`invalid`, "PLUGIN_RESPONSE_INVALID"},
	} {
		if got := lifecycleIssue([]byte(tc.data), nil); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.data, got, tc.want)
		}
	}
	if got := lifecycleIssue(nil, errors.New("details")); got != "NATIVE_CALL_FAILED" {
		t.Fatal(got)
	}
}

// Block inside the *downstream* plugin. Pause/retirement must cancel the
// nested RPC before waiting for the upstream instance's slot.
func TestTickCancellationReachesRPC(t *testing.T) {
	for _, operation := range []string{"pause", "retire", "shutdown"} {
		t.Run(operation, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			var caller, provider socketFixture
			var tick, remote *Instance
			entered := make(chan struct{})
			observed := make(chan string, 1)
			provider.startWith(t, func(method string, _ []byte) ([]byte, error) {
				if method != "rpc.handle" {
					return nil, errInvalid
				}
				remote.callbackMu.Lock()
				request := remote.request
				remote.callbackMu.Unlock()
				close(entered)
				select {
				case <-request.Done():
				case <-ctx.Done():
					return nil, ctx.Err()
				}
				data, err := remote.callback("request.cancelled", nil)
				observed <- string(data)
				return []byte(`{"status":200,"body":{}}`), err
			})
			fresh := make(chan string, 1)
			caller.startWith(t, func(method string, _ []byte) ([]byte, error) {
				if method != "plugin.tick" {
					return nil, errInvalid
				}
				select {
				case <-entered:
					value, err := tick.callback("request.cancelled", nil)
					fresh <- string(value)
					return []byte("{}"), err
				default:
					_, err := tick.callback("plugin.call", []byte(`{"pluginId":"@test/provider","method":"sample","input":{}}`))
					return []byte("{}"), err
				}
			})
			tick = caller.service.instance(socketTestID)
			tick.methods["plugin.tick"] = true
			tick.dependsOn = map[string]string{"@test/provider": "*"}
			remote = provider.service.instance(socketTestID)
			provider.service.active = nil
			remote.id = "@test/provider"
			remote.service = &caller.service
			remote.methods["rpc.handle"] = true
			caller.service.active[remote.id] = remote

			completed := make(chan struct{})
			go func() { tick.tickOnce(); close(completed) }()
			select {
			case <-entered:
			case <-ctx.Done():
				t.Fatal("nested RPC not entered")
			}
			switch operation {
			case "pause":
				resume := caller.service.Pause(tick.id)
				resume()
			case "retire":
				caller.service.Activate(tick.id, nil)
			case "shutdown":
				caller.service.Close()
			}
			select {
			case got := <-observed:
				if got != `{"cancelled":true}` {
					t.Fatal(got)
				}
			case <-ctx.Done():
				t.Fatal("tick did not cancel nested RPC")
			}
			<-completed
			if operation == "pause" {
				tick.tickOnce()
				select {
				case got := <-fresh:
					if got != `{"cancelled":false}` {
						t.Fatal(got)
					}
				case <-ctx.Done():
					t.Fatal("tick did not resume")
				}
			}
		})
	}
}

func TestCloseEventsWhileBusy(t *testing.T) {
	var f socketFixture
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	entered, release := make(chan struct{}), make(chan struct{})
	var events []string
	f.startWith(t, func(method string, input []byte) ([]byte, error) {
		if method == "http.handle" {
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return []byte("{}"), nil
		}
		var event struct{ ID, Event string }
		if json.Unmarshal(input, &event) != nil {
			return nil, errInvalid
		}
		events = append(events, method+"/"+event.Event+"/"+event.ID)
		return []byte("{}"), nil
	})
	inst := f.service.instance(socketTestID)
	inst.methods["http.handle"] = true
	inst.methods["stream.handle"] = true
	finished := make(chan error, 1)
	go func() { _, err := f.service.handleHTTP(ctx, inst, []byte("{}")); finished <- err }()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("busy request not admitted")
	}
	inst.queueClose("ws.handle", socketRequest{ID: "one", Event: "close"})
	inst.queueClose("stream.handle", map[string]string{"id": "two", "event": "close"})
	if len(events) != 0 {
		t.Fatal("concurrent plugin access")
	}
	close(release)
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[0] != "ws.handle/close/one" || events[1] != "stream.handle/close/two" {
		t.Fatalf("lost close events: %v", events)
	}
}

func TestSocketCloseAfterPauseRollback(t *testing.T) {
	var f socketFixture
	f.start(t)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	socket := f.connect(t, ctx, "/file-session?sessionId=fixture", "")
	opened := f.next(t, "open")
	expectSocketFrame(t, ctx, socket, websocket.MessageText, []byte("ready"))
	resume := f.service.Pause(socketTestID)
	expectSocketClose(t, ctx, socket, websocket.StatusGoingAway)
	f.service.sockets.Wait()
	if len(f.events) != 0 {
		t.Fatal("plugin called while paused")
	}
	resume()
	closed := f.next(t, "close")
	if closed.ID != opened.ID || closed.Code != websocket.StatusGoingAway {
		t.Fatal(closed)
	}
	if len(f.events) != 0 {
		t.Fatal("duplicate socket close")
	}
}

func TestNativeLifecycleLogs(t *testing.T) {
	var f socketFixture
	f.startWith(t, func(method string, _ []byte) ([]byte, error) {
		switch method {
		case "plugin.tick":
			return []byte(`{"status":500,"body":{"code":"TICK_FAILED","more":"do-not-log"}}`), nil
		case "plugin.stop":
			return []byte(`{"status":503,"body":{"code":"STOP_FAILED","more":"do-not-log"}}`), nil
		}
		return nil, errInvalid
	})
	var log bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&log, nil)))
	defer slog.SetDefault(prev)
	inst := f.service.instance(socketTestID)
	inst.activated = true
	inst.methods["plugin.tick"] = true
	inst.methods["plugin.stop"] = true
	inst.tickOnce()
	f.service.Activate(inst.id, nil)
	if bytes.Contains(log.Bytes(), []byte("do-not-log")) {
		t.Fatal("logged raw plugin response")
	}
	d := json.NewDecoder(&log)
	for _, code := range []string{"TICK_FAILED", "STOP_FAILED"} {
		var entry struct{ Msg, PluginID, Code string }
		if err := d.Decode(&entry); err != nil || entry.Msg != "PLUGIN_"+code || entry.PluginID != socketTestID || entry.Code != code {
			t.Fatalf("unexpected log %+v: %v", entry, err)
		}
	}
}

func TestTransportCloseFailureLogs(t *testing.T) {
	cases := []struct{ method, response, code string }{
		{"ws.handle", `{}`, ""},
		{"ws.handle", `{"close":1000}`, ""},
		{"ws.handle", `{"close":1008}`, ""},
		{"ws.handle", `{"close":1011}`, "PLUGIN_SOCKET_INTERNAL_ERROR"},
		{"stream.handle", `{"done":true}`, ""},
		{"stream.handle", `{"done":true,"error":"STREAM_FAILED"}`, "STREAM_FAILED"},
		{"stream.handle", `{"error":"private details"}`, "PLUGIN_RESPONSE_INVALID"},
		{"stream.handle", `null`, "PLUGIN_RESPONSE_INVALID"},
	}
	var f socketFixture
	calls := 0
	f.startWith(t, func(method string, _ []byte) ([]byte, error) {
		tc := cases[calls]
		calls++
		if method != tc.method {
			return nil, errInvalid
		}
		return []byte(tc.response), nil
	})
	inst := f.service.instance(socketTestID)
	inst.methods["stream.handle"] = true
	var log bytes.Buffer
	previous := slog.Default()
	defer slog.SetDefault(previous)
	slog.SetDefault(slog.New(slog.NewJSONHandler(&log, nil)))
	for i, tc := range cases {
		log.Reset()
		inst.queueClose(tc.method, map[string]string{"event": "close", "id": "private details"})
		if calls != i+1 || bytes.Contains(log.Bytes(), []byte("private details")) {
			t.Fatal("close delivery or redaction failed", i)
		}
		if tc.code == "" {
			if log.Len() != 0 {
				t.Fatal("successful close reported as failed", i)
			}
			continue
		}
		var entry struct{ Msg, Method, Code, PluginID string }
		if json.Unmarshal(log.Bytes(), &entry) != nil || entry.Msg != "PLUGIN_CLOSE_FAILED" || entry.Method != tc.method || entry.Code != tc.code || entry.PluginID != inst.id {
			t.Fatal("missing close failure", i, entry)
		}
	}
}
