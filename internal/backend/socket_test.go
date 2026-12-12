package backend

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/0honus0/nexus-terminal/internal/native"
	"github.com/coder/websocket"
	"github.com/google/uuid"
)

const (
	socketTestID   = "@test/socket"
	socketTestPath = "/api/plugins/%40test%2Fsocket"
)

type socketFixture struct {
	service   Service
	base      string
	expire    chan struct{}
	events    chan socketRequest
	polls     chan socketResponse
	blockOpen <-chan struct{}
}

// Use the loader's echo library to exercise the real native boundary. The Go
// callback on the other side plays a deterministic local plugin.
func (f *socketFixture) start(t *testing.T) {
	t.Helper()
	f.startWith(t, f.handle)
}

func (f *socketFixture) startWith(t *testing.T, handler func(string, []byte) ([]byte, error)) {
	t.Helper()
	if !native.Supported() {
		t.Skip("requires the native ABI")
	}
	tmp := t.TempDir()
	library := filepath.Join(tmp, "backend.so")
	cc := os.Getenv("CC")
	if cc == "" {
		cc = "cc"
	}
	build := exec.CommandContext(t.Context(), cc, "-shared", "-fPIC", "-I../../sdk/native", "-DMARKER=\""+library+".closed\"", "-o", library, "../native/testdata/plugin.c")
	if data, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, data)
	}

	f.expire = make(chan struct{})
	f.events = make(chan socketRequest, 16)
	f.polls = make(chan socketResponse, 1)
	f.service.SessionID = func(*http.Request) string { return "owner-session" }
	f.service.SessionDone = func(*http.Request) <-chan struct{} { return f.expire }
	f.service.loader.Directory = tmp
	if err := f.service.loader.Init(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.service.Close)
	lib, err := f.service.loader.Open(t.Context(), library, handler)
	if err != nil {
		t.Fatal(err)
	}
	inst := &Instance{service: &f.service, id: socketTestID, lib: lib, methods: map[string]bool{"ws.handle": true}, slot: make(chan struct{}, 1), done: make(chan struct{}), pauseSignal: make(chan struct{})}
	f.service.active = map[string]*Instance{socketTestID: inst}
	mux := http.NewServeMux()
	f.service.Register(mux)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	f.base = ts.URL
}

func (f *socketFixture) handle(method string, data []byte) ([]byte, error) {
	var req socketRequest
	if method != "ws.handle" || json.Unmarshal(data, &req) != nil {
		return nil, errors.New("unexpected method or payload")
	}
	var out socketResponse
	if req.Event != "poll" {
		select {
		case f.events <- req:
		default:
			return nil, errors.New("unexpected event flood")
		}
	}
	switch req.Event {
	case "open":
		if f.blockOpen != nil {
			select {
			case <-f.blockOpen:
			case <-time.After(3 * time.Second):
				return nil, errors.New("blocked open")
			}
		}
		out.Frames = []socketFrame{{Data: []byte("ready")}}
	case "message":
		out.Frames = []socketFrame{req.socketFrame}
	case "poll":
		select {
		case out = <-f.polls:
		default:
		}
	}
	return json.Marshal(out)
}

func (f *socketFixture) next(t *testing.T, kind string) socketRequest {
	t.Helper()
	select {
	case event := <-f.events:
		if event.Event != kind {
			t.Fatalf("expected %s, got %s", kind, event.Event)
		}
		return event
	case <-time.After(3 * time.Second):
		t.Fatalf("missing %s event", kind)
	}
	return socketRequest{}
}

func (f *socketFixture) connect(t *testing.T, ctx context.Context, path, protocol string) *websocket.Conn {
	t.Helper()
	opts := &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {f.base}}}
	if protocol != "" {
		opts.Subprotocols = []string{protocol}
	}
	c, _, err := websocket.Dial(ctx, f.base+socketTestPath+path, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.CloseNow() })
	if c.Subprotocol() != protocol {
		t.Fatalf("unexpected protocol %q", c.Subprotocol())
	}
	c.SetReadLimit(socketReadLimit)
	return c
}

func expectSocketFrame(t *testing.T, ctx context.Context, c *websocket.Conn, kind websocket.MessageType, data []byte) {
	t.Helper()
	got, b, err := c.Read(ctx)
	if err != nil || got != kind || !bytes.Equal(b, data) {
		t.Fatalf("frame type %d, %d bytes, error %v", got, len(b), err)
	}
}

func expectSocketClose(t *testing.T, ctx context.Context, c *websocket.Conn, code websocket.StatusCode) {
	t.Helper()
	_, _, err := c.Read(ctx)
	if websocket.CloseStatus(err) != code {
		t.Fatalf("expected close %d, got %v", code, err)
	}
}

func TestPluginSocketTransport(t *testing.T) {
	var f socketFixture
	f.start(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	c := f.connect(t, ctx, "/terminal?sessionId=%E4%B8%AD&resume=1", "")
	opened := f.next(t, "open")
	if uuid.Validate(opened.ID) != nil || opened.Path != "/terminal" || opened.Query["sessionId"] != "中" || opened.Query["resume"] != "1" || opened.Session != "owner-session" || opened.Origin != f.base {
		t.Fatal("wrong socket metadata")
	}
	expectSocketFrame(t, ctx, c, websocket.MessageText, []byte("ready"))
	text := []byte(`{"type":"latency","probe":1}`)
	binary := bytes.Repeat([]byte{0, 255}, socketReadLimit/2)
	for _, m := range []struct {
		kind websocket.MessageType
		data []byte
	}{{websocket.MessageText, text}, {websocket.MessageBinary, binary}} {
		if err := c.Write(ctx, m.kind, m.data); err != nil {
			t.Fatal(err)
		}
		expectSocketFrame(t, ctx, c, m.kind, m.data)
		got := f.next(t, "message")
		if got.ID != opened.ID || got.Session != opened.Session || got.Binary != (m.kind == websocket.MessageBinary) || !bytes.Equal(got.Data, m.data) {
			t.Fatal("message changed in transit")
		}
	}
	f.polls <- socketResponse{Frames: []socketFrame{{Data: text}, {Binary: true, Data: []byte{0, 255}}}}
	expectSocketFrame(t, ctx, c, websocket.MessageText, text)
	expectSocketFrame(t, ctx, c, websocket.MessageBinary, []byte{0, 255})
	if err := c.Close(4000, ""); err != nil {
		t.Fatal(err)
	}
	closed := f.next(t, "close")
	if closed.ID != opened.ID || closed.Code != 4000 || closed.Session != opened.Session || closed.Query["resume"] != "1" {
		t.Fatal("client close did not reach original instance")
	}

	desktop := f.connect(t, ctx, "/desktop?ticket=local", "guacamole")
	if e := f.next(t, "open"); e.ID == opened.ID || e.Query["ticket"] != "local" {
		t.Fatal("invalid desktop attach")
	}
	expectSocketFrame(t, ctx, desktop, websocket.MessageText, []byte("ready"))
	f.polls <- socketResponse{Frames: []socketFrame{{Data: text}}, Close: 1000}
	expectSocketFrame(t, ctx, desktop, websocket.MessageText, text)
	expectSocketClose(t, ctx, desktop, 1000)
	if f.next(t, "close").Code != 1000 {
		t.Fatal("missing plugin close code")
	}
}

func TestPluginSocketSessionRevokedDuringOpen(t *testing.T) {
	release := make(chan struct{})
	f := socketFixture{blockOpen: release}
	f.start(t)
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	c := f.connect(t, ctx, "/desktop?ticket=local", "binary")
	f.next(t, "open")
	close(f.expire)
	close(release)
	expectSocketClose(t, ctx, c, socketExpired)
	if f.next(t, "close").Code != socketExpired {
		t.Fatal("missing session expiration")
	}
}

func TestPluginSocketDeactivate(t *testing.T) {
	var f socketFixture
	f.start(t)
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	c := f.connect(t, ctx, "/file-session?sessionId=local", "")
	expectSocketFrame(t, ctx, c, websocket.MessageText, []byte("ready"))
	f.service.Activate(socketTestID, nil)
	expectSocketClose(t, ctx, c, websocket.StatusGoingAway)
}

func TestPluginSocketDenied(t *testing.T) {
	var f socketFixture
	f.start(t)
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	reject := func(path, origin string, status int) {
		t.Helper()
		c, resp, err := websocket.Dial(ctx, f.base+path, &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {origin}}})
		if c != nil {
			c.CloseNow()
		}
		if err == nil || resp == nil || resp.StatusCode != status {
			t.Fatalf("wanted rejection %d, got %v", status, err)
		}
	}
	reject(socketTestPath+"/status", "https://example.invalid", 403)
	reject(socketTestPath+"/status?id=1&id=2", f.base, 400)
	reject("/api/plugins/unknown/status", f.base, 404)
	close(f.expire)
	reject(socketTestPath+"/status", f.base, 401)
	if len(f.events) != 0 {
		t.Fatal("rejected upgrade reached native plugin")
	}
}

func TestPluginSocketFinalMessageBeforeClose(t *testing.T) {
	var f socketFixture
	f.start(t)
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	c := f.connect(t, ctx, "/terminal", "")
	f.next(t, "open")
	expectSocketFrame(t, ctx, c, websocket.MessageText, []byte("ready"))
	if err := c.Write(ctx, websocket.MessageText, []byte("last")); err != nil {
		t.Fatal(err)
	}
	if err := c.Close(1000, ""); err != nil {
		t.Fatal(err)
	}
	if got := f.next(t, "message"); string(got.Data) != "last" {
		t.Fatal("lost final message")
	}
	if got := f.next(t, "close"); got.Code != 1000 {
		t.Fatalf("unexpected close %d", got.Code)
	}
}

// Revoke immediately after the bytes reach the network, before the WebSocket
// writer can return from Flush. The remote client must still see the status.
type revokeOnWrite struct {
	http.ResponseWriter
	conn   net.Conn
	cancel context.CancelFunc
}

func (w *revokeOnWrite) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := http.NewResponseController(w.ResponseWriter).Hijack()
	if err == nil {
		w.conn = conn
		rw.Writer.Reset(w)
	}
	return conn, rw, err
}

func (w *revokeOnWrite) Write(data []byte) (int, error) {
	n, err := w.conn.Write(data)
	w.cancel()
	return n, err
}

func TestPluginSocketRevokeDuringWrite(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		conn, err := websocket.Accept(&revokeOnWrite{ResponseWriter: w, cancel: cancel}, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		p := pluginSocket{conn: conn, inst: &Instance{}}
		err = p.send(ctx, []socketFrame{{Data: []byte("ready")}, {Data: []byte("late")}})
		if !errors.Is(err, errUnavailable) {
			t.Errorf("write after cancellation: %v", err)
		}
		conn.Close(websocket.StatusGoingAway, "")
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	expectSocketFrame(t, ctx, c, websocket.MessageText, []byte("ready"))
	expectSocketClose(t, ctx, c, websocket.StatusGoingAway)
}
