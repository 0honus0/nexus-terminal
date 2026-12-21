package integration_test

import (
	"context"
	"maps"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

const (
	settingsRoot = "/api/plugins/%40nexus-terminal%2Fsettings"
	settingsPath = settingsRoot + "/preferences"
)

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
	// Simulate independent pages on each of two devices. Session logout
	// must retire all of one device's sockets while leaving the others live.
	var left, right [8]*websocket.Conn
	for i := range left {
		left[i], right[i] = subscribe(&a), subscribe(&b)
	}
	observers := append(left[:], right[:]...)
	readAll := func(rev int) preferences {
		t.Helper()
		p := read(observers[0], rev)
		for _, ws := range observers[1:] {
			if !maps.Equal(read(ws, rev).Preferences, p.Preferences) {
				t.Fatalf("divergence at %d", rev)
			}
		}
		return p
	}
	expected := readAll(0).Preferences

	// Layout writes use an independent revision and do not publish preferences.
	profile := map[string]any{
		"pages":   []any{map[string]any{"id": "home", "tiles": []any{}}},
		"hidden":  []string{},
		"current": "home",
	}
	input := map[string]any{
		"revision": 0,
		"layout":   map[string]any{"compact": profile, "medium": profile, "wide": profile},
	}
	a.call(t, "PUT", settingsRoot+"/layout", encode(t, input), 200, nil)
	var layout struct{ Revision int }
	b.call(t, "GET", settingsRoot+"/layout", "", 200, &layout)
	if layout.Revision != 1 {
		t.Fatalf("layout revision %d, want 1", layout.Revision)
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
		{"desktopStyle", "glass"},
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
		last = readAll(rev)
	}
	if !maps.Equal(last.Preferences, expected) {
		t.Fatal("lost preference write")
	}

	a.call(t, "POST", "/api/auth/logout", "{}", 204, nil)
	for _, ws := range left {
		_, _, err := ws.Read(ctx)
		if websocket.CloseStatus(err) != 4001 {
			t.Fatalf("logout close: %v", err)
		}
	}
	a.call(t, "GET", settingsPath, "", 401, nil)
	a.call(t, "GET", settingsRoot+"/layout", "", 401, nil)
	a.call(t, "PUT", settingsRoot+"/layout", "{}", 401, nil)
	a.call(t, "PATCH", settingsRoot+"/pins", "{}", 401, nil)
	b.call(t, "PATCH", settingsPath, `{"theme":"light"}`, 200, nil)
	expected["theme"] = "light"
	for _, ws := range right {
		if !maps.Equal(read(ws, len(patch)+1).Preferences, expected) {
			t.Fatal("second device stopped receiving updates")
		}
	}
	h.crash(t)
	h.start(t, dir)
	reconnect := subscribe(&b)
	if !maps.Equal(read(reconnect, len(patch)+1).Preferences, expected) {
		t.Fatal("committed settings lost on restart")
	}
}
