package host_test

import (
	"context"
	"maps"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

const settingsPath = "/api/plugins/%40nexus-terminal%2Fsettings/preferences"

type preferences struct {
	Revision    int
	Preferences map[string]any
}

func TestConcurrentDevices(t *testing.T) {
	var h hostProcess
	dir := t.TempDir()
	h.start(t, dir)
	var a, b device
	a.connect(t, &h, true)
	b.connect(t, &h, false)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	subscribe := func(c *device) *websocket.Conn { return c.subscribe(t, ctx, "@nexus-terminal/settings", "preferences") }
	read := func(ws *websocket.Conn, rev int) preferences {
		t.Helper()
		p := snapshot[preferences](t, ctx, ws, "preferences")
		if p.Revision != rev {
			t.Fatalf("received revision %d, want %d", p.Revision, rev)
		}
		return p
	}
	left, right := subscribe(&a), subscribe(&b)
	expected := read(left, 0).Preferences
	if !maps.Equal(read(right, 0).Preferences, expected) {
		t.Fatal("initial settings differ")
	}

	// Start all writes at the same barrier. The commit order is deliberately
	// unknown, but every observer must receive the same merge in that order.
	patch := []struct {
		key   string
		value any
	}{
		{"locale", "zh"},
		{"theme", "dark"},
		{"wallpaper", "grid"},
		{"escapeAction", "close"},
		{"motionEffects", false},
		{"windowTitlebarSize", "compact"},
		{"dialogTitlebarSize", "comfortable"},
		{"windowThemeColor", "#123456"},
	}
	start := make(chan struct{})
	var writes sync.WaitGroup
	devices := []*device{&a, &b}
	for i, field := range patch {
		c := devices[i%len(devices)]
		expected[field.key] = field.value
		body := encode(t, map[string]any{field.key: field.value})
		writes.Go(func() {
			select {
			case <-ctx.Done():
				t.Error(ctx.Err())
				return
			case <-start:
			}
			if err := c.request(ctx, "PATCH", settingsPath, body, 200, nil); err != nil {
				t.Error(err)
			}
		})
	}
	close(start)
	writes.Wait()
	if t.Failed() {
		return
	}
	var last preferences
	for rev := 1; rev <= len(patch); rev++ {
		last = read(left, rev)
		if !maps.Equal(last.Preferences, read(right, rev).Preferences) {
			t.Fatalf("divergence at %d", rev)
		}
	}
	if !maps.Equal(last.Preferences, expected) {
		t.Fatal("lost preference write")
	}

	a.call(t, "POST", "/api/auth/logout", "{}", 204, nil)
	_, _, err := left.Read(ctx)
	if websocket.CloseStatus(err) != 4001 {
		t.Fatalf("logout close: %v", err)
	}
	a.call(t, "GET", settingsPath, "", 401, nil)
	b.call(t, "PATCH", settingsPath, `{"theme":"light"}`, 200, nil)
	expected["theme"] = "light"
	if !maps.Equal(read(right, len(patch)+1).Preferences, expected) {
		t.Fatal("second device stopped receiving updates")
	}
	h.crash(t)
	h.start(t, dir)
	reconnect := subscribe(&b)
	if !maps.Equal(read(reconnect, len(patch)+1).Preferences, expected) {
		t.Fatal("committed settings lost on restart")
	}
}
