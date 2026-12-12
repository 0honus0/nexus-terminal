package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// Run the real CLI entry point in a disposable child. No database, port or
// environment setting from a running developer instance is used.
func TestMain(m *testing.M) {
	if os.Getenv("NEXUS_TEST_CHILD") == "1" {
		os.Args = os.Args[:1]
		main()
		return
	}
	os.Exit(m.Run())
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func encode(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	must(t, err)
	return string(raw)
}

type hostProcess struct {
	origin string
	cmd    *exec.Cmd
}

func (h *hostProcess) start(t *testing.T, dir string) {
	t.Helper()
	exe, err := os.Executable()
	must(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, exe)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "NEXUS_TEST_CHILD=1", "GORACE=halt_on_error=1", "HOST=127.0.0.1", "PORT=0", "PUBLIC_ORIGIN=", "DATA_DIRECTORY="+dir)
	cmd.Stderr = os.Stderr
	stdout, err := cmd.StdoutPipe()
	must(t, err)
	must(t, cmd.Start())
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})
	var entry struct{ Msg, Origin string }
	must(t, json.NewDecoder(stdout).Decode(&entry))
	if entry.Msg != "HTTP_LISTENING" || !strings.HasPrefix(entry.Origin, "http://127.0.0.1:") {
		t.Fatalf("unexpected startup event: %+v", entry)
	}
	h.origin, h.cmd = entry.Origin, cmd
}

func (h *hostProcess) crash(t *testing.T) {
	t.Helper()
	must(t, h.cmd.Process.Kill())
	if err := h.cmd.Wait(); err == nil || h.cmd.ProcessState == nil || h.cmd.ProcessState.Success() {
		t.Fatal("expected abrupt shutdown")
	}
}

type device struct {
	host *hostProcess
	http http.Client
}

const fixtureLogin = `{"username":"test-owner","password":"temporary-fixture"}`

func (c *device) connect(t *testing.T, h *hostProcess, first bool) {
	t.Helper()
	jar, err := cookiejar.New(nil)
	must(t, err)
	c.host = h
	c.http = http.Client{Timeout: 12 * time.Second, Jar: jar, Transport: &http.Transport{}}
	t.Cleanup(c.http.CloseIdleConnections)
	if first {
		c.call(t, "POST", "/api/auth/initialize", fixtureLogin, 201, nil)
	} else {
		c.call(t, "POST", "/api/auth/login", fixtureLogin, 200, nil)
	}
}

func (c *device) request(ctx context.Context, method, path, body string, status int, dst any) error {
	req, err := http.NewRequestWithContext(ctx, method, c.host.origin+path, strings.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Origin", c.host.origin)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != status {
		return fmt.Errorf("%s %s: got %d, want %d", method, path, resp.StatusCode, status)
	}
	if dst != nil {
		if text, ok := dst.(*string); ok {
			data, err := io.ReadAll(resp.Body)
			*text = string(data)
			return err
		}
		return json.NewDecoder(resp.Body).Decode(dst)
	}
	_, err = io.Copy(io.Discard, resp.Body)
	return err
}

func (c *device) call(t *testing.T, method, path, body string, status int, dst any) {
	t.Helper()
	must(t, c.request(t.Context(), method, path, body, status, dst))
}

func (c *device) subscribe(t *testing.T, ctx context.Context, id, name string) *websocket.Conn {
	t.Helper()
	origin, err := url.Parse(c.host.origin)
	must(t, err)
	req := http.Request{Header: http.Header{"Origin": {c.host.origin}}}
	for _, cookie := range c.http.Jar.Cookies(origin) {
		req.AddCookie(cookie)
	}
	conn, _, err := websocket.Dial(ctx, "ws://"+origin.Host+"/api/state/ws", &websocket.DialOptions{HTTPHeader: req.Header})
	must(t, err)
	t.Cleanup(func() { conn.CloseNow() })
	must(t, wsjson.Write(ctx, conn, map[string]any{"type": "subscribe", "topic": map[string]string{"pluginId": id, "name": name}}))
	return conn
}

func snapshot[T any](t *testing.T, ctx context.Context, conn *websocket.Conn, name string) T {
	t.Helper()
	var frame struct {
		Type  string
		Topic struct{ Name string }
		State T
	}
	must(t, wsjson.Read(ctx, conn, &frame))
	if frame.Type != "snapshot" || frame.Topic.Name != name {
		t.Fatalf("wanted snapshot of %s, got %s %s", name, frame.Type, frame.Topic.Name)
	}
	return frame.State
}

func TestCommandConfiguration(t *testing.T) {
	original := os.Args
	defer func() { os.Args = original }()
	os.Args = []string{"nexus", "bad-command"}
	t.Setenv("PORT", "")
	if err := run(); err == nil || err.Error() != "ARGUMENT_INVALID" {
		t.Fatalf("invalid argument: %v", err)
	}
	t.Setenv("PORT", "65536")
	if err := run(); err == nil || err.Error() != "HTTP_PORT_INVALID" {
		t.Fatalf("invalid port: %v", err)
	}
	t.Setenv("PORT", "0")
	t.Setenv("HOST", "127.0.0.1")
	t.Setenv("DATA_DIRECTORY", t.TempDir())
	t.Setenv("PUBLIC_ORIGIN", "https://example.test/path")
	os.Args = os.Args[:1]
	if err := run(); err == nil || err.Error() != "PUBLIC_ORIGIN_INVALID" {
		t.Fatalf("invalid origin: %v", err)
	}
}

func TestHealthcheckAndShutdown(t *testing.T) {
	var h hostProcess
	h.start(t, t.TempDir())
	u, err := url.Parse(h.origin)
	must(t, err)
	t.Setenv("PORT", u.Port())
	original := os.Args
	defer func() { os.Args = original }()
	os.Args = []string{"nexus", "healthcheck"}
	must(t, run())

	// Windows does not support sending SIGTERM to a child process.
	if runtime.GOOS != "windows" {
		must(t, h.cmd.Process.Signal(syscall.SIGTERM))
		must(t, h.cmd.Wait())
	}
}
