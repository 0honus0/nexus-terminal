package backend_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/0honus0/nexus-terminal/backend"
	"github.com/0honus0/nexus-terminal/backend/internal/platform/version"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func TestVersion(t *testing.T) {
	pkg, err := os.ReadFile("../package.json")
	var info struct{ Version string }
	if err != nil || json.Unmarshal(pkg, &info) != nil || info.Version != version.Host {
		t.Fatal("synchronize backend/internal/platform/version.Host with package.json")
	}
}

func listen(t *testing.T) net.Listener {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestSeparateData(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "nexus.sqlite"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	host := backend.Host{Directory: dir}
	if err := host.Serve(t.Context(), listen(t)); err == nil || err.Error() != "DATA_DIRECTORY_IN_USE" {
		t.Fatalf("unexpected start result %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "host.sqlite")); !os.IsNotExist(err) {
		t.Fatal("new database in old installation")
	}
}

func TestDesktopSession(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	jar, _ := cookiejar.New(nil)
	client := http.Client{Jar: jar, Timeout: 12 * time.Second}
	defer client.CloseIdleConnections()
	host := backend.Host{Directory: filepath.Join(t.TempDir(), "new #1"), StaticFiles: fstest.MapFS{"index.html": {Data: []byte("desktop")}}}
	const settings = "/api/plugins/%40nexus-terminal%2Fsettings/preferences"
	for i := 0; i < 2; i++ {
		run, stop := context.WithCancel(ctx)
		defer stop()
		l := listen(t)
		origin := "http://" + l.Addr().String()
		exit := make(chan error, 1)
		go func() { exit <- host.Serve(run, l) }()
		request := func(method, path, body string, status int) string {
			t.Helper()
			req, err := http.NewRequestWithContext(ctx, method, origin+path, strings.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Origin", origin)
			req.Header.Set("Content-Type", "application/json")
			res, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			data, err := io.ReadAll(res.Body)
			if err != nil || res.StatusCode != status {
				t.Fatalf("%s %s: %d %s %v", method, path, res.StatusCode, data, err)
			}
			return string(data)
		}
		if request("GET", "/login", "", 200) != "desktop" {
			t.Fatal("missing shell")
		}
		request("GET", "/api/marketplace/frontends/prelogin", "", 200)
		request("GET", "/api/missing", "", 404)
		if i == 0 {
			request("GET", settings, "", 401)
			request("GET", "/api/plugins/%40nexus-terminal%2Fmarketplace/manager/plugins", "", 401)
			request("POST", "/api/auth/initialize", `{"username":"owner","password":"host-fixture"}`, 201)
		}
		u, _ := url.Parse(origin)
		header := http.Header{"Origin": {origin}, "Cookie": {jar.Cookies(u)[0].String()}}
		conn, _, err := websocket.Dial(ctx, "ws://"+u.Host+"/api/state/ws", &websocket.DialOptions{HTTPHeader: header})
		if err != nil {
			t.Fatal(err)
		}
		defer conn.CloseNow()
		err = wsjson.Write(ctx, conn, map[string]any{"type": "subscribe", "topic": map[string]string{"pluginId": "@nexus-terminal/settings", "name": "preferences"}})
		if err != nil {
			t.Fatal(err)
		}
		read := func(rev int) {
			t.Helper()
			var msg struct {
				Type  string
				State struct {
					Revision    int
					Preferences struct{ Locale string }
				}
			}
			if err := wsjson.Read(ctx, conn, &msg); err != nil || msg.Type != "snapshot" || msg.State.Revision != rev || rev == 1 && msg.State.Preferences.Locale != "zh" {
				t.Fatalf("%+v: %v", msg, err)
			}
		}
		read(i)
		if i == 0 {
			request("PATCH", settings, `{"locale":"zh"}`, 200)
			read(1)
		} else {
			request("POST", "/api/auth/logout", "{}", 204)
			_, _, err := conn.Read(ctx)
			if websocket.CloseStatus(err) != 4001 {
				t.Fatalf("logout: %v", err)
			}
			request("GET", settings, "", 401)
		}
		stop()
		select {
		case err := <-exit:
			if err != nil {
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
}

type blockedFrontend struct {
	opened chan struct{}
	allow  chan struct{}
}

func (f blockedFrontend) Open(name string) (fs.File, error) {
	close(f.opened)
	<-f.allow
	return fstest.MapFS{"index.html": {Data: []byte("drained")}}.Open(name)
}

func TestListenerFailureDrainsHandlers(t *testing.T) {
	l := listen(t)
	f := blockedFrontend{make(chan struct{}), make(chan struct{})}
	defer func() {
		select {
		case <-f.allow:
		default:
			close(f.allow)
		}
	}()
	h := backend.Host{Directory: t.TempDir(), StaticFiles: f}
	exit := make(chan error, 1)
	go func() { exit <- h.Serve(t.Context(), l) }()
	// Shutdown closes idle connections as it waits for active handlers.
	// Observe that handoff before allowing the blocked request to return.
	request := func(path string) (net.Conn, *bufio.Reader) {
		t.Helper()
		c, err := net.DialTimeout("tcp", l.Addr().String(), 3*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		if err = c.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
			t.Fatal(err)
		}
		if _, err = io.WriteString(c, "GET "+path+" HTTP/1.1\r\nHost: "+l.Addr().String()+"\r\n\r\n"); err != nil {
			t.Fatal(err)
		}
		return c, bufio.NewReader(c)
	}
	_, idle := request("/healthz")
	res, err := http.ReadResponse(idle, nil)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	_, active := request("/")
	select {
	case <-f.opened:
	case <-time.After(4 * time.Second):
		t.Fatal("request did not enter handler")
	}
	if err = l.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = idle.ReadByte(); !errors.Is(err, io.EOF) {
		t.Fatalf("idle connection not closed: %v", err)
	}
	select {
	case err := <-exit:
		t.Fatalf("returned before handler completed: %v", err)
	default:
	}
	close(f.allow)
	res, err = http.ReadResponse(active, nil)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(res.Body)
	res.Body.Close()
	if err != nil || string(body) != "drained" {
		t.Fatalf("active response %q: %v", body, err)
	}
	if err = <-exit; !errors.Is(err, net.ErrClosed) {
		t.Fatalf("lost listener error: %v", err)
	}
}
