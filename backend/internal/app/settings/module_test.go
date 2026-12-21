package settings

import (
	"path/filepath"
	"testing"

	"github.com/0honus0/nexus-terminal/backend/internal/hostapi"
)

func TestMissingCapabilities(t *testing.T) {
	for _, app := range []*hostapi.AppContext{nil, {}} {
		if err := new(Service).Register(app); err == nil {
			t.Fatal("registered without HTTP or a database")
		}
	}
}

func TestStandaloneInstancesAndUnsubscribe(t *testing.T) {
	first, mux := openSettings(t, filepath.Join(t.TempDir(), "first.sqlite"), nil)
	_, other := openSettings(t, filepath.Join(t.TempDir(), "second.sqlite"), nil)
	call(t, mux, "PATCH", settingsPath, map[string]any{"theme": "dark"}, 200, nil)
	var current snapshot
	call(t, other, "GET", settingsPath, nil, 200, &current)
	if current.Revision != 0 || current.Preferences["theme"] != "system" {
		t.Fatalf("another host received the write: %+v", current)
	}
	calls := 0
	unsubscribe, err := first.Subscribe(t.Context(), func(_ string, value any) {
		calls++
		if value.(snapshot).Revision != 1 {
			t.Error("subscriber did not receive the committed revision")
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	unsubscribe()
	unsubscribe()
	call(t, mux, "PATCH", settingsPath, map[string]any{"theme": "light"}, 200, nil)
	if calls != 1 {
		t.Fatalf("received %d snapshots", calls)
	}
}
