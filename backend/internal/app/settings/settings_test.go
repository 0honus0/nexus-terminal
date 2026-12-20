package settings

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	_ "modernc.org/sqlite"
)

func host(t *testing.T, publish func(string, string, any)) (*Service, *http.ServeMux) {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	s := &Service{DB: db, Publish: publish}
	if err := s.Init(t.Context()); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	s.Register(mux)
	return s, mux
}

func call(t *testing.T, mux *http.ServeMux, method, path string, body any, status int, dst any) {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != status {
		t.Fatalf("%s %s returned %d, expected %d: %s", method, path, w.Code, status, w.Body.String())
	}
	if dst != nil {
		if err := json.Unmarshal(w.Body.Bytes(), dst); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSettingsMergeAndPublish(t *testing.T) {
	var revisions []int64
	s, mux := host(t, func(id, name string, value any) {
		if id == PluginID && name == "preferences" {
			revisions = append(revisions, value.(snapshot).Revision)
		}
	})
	var initial snapshot
	call(t, mux, "GET", settingsPath, nil, 200, &initial)
	if initial.Revision != 0 || !maps.Equal(initial.Preferences, defaults) {
		t.Fatalf("unexpected defaults: %+v", initial)
	}
	call(t, mux, "POST", settingsPath, map[string]any{"locale": "zh"}, 200, nil)
	start := make(chan struct{})
	var group sync.WaitGroup
	for _, patch := range []map[string]any{{"theme": "dark"}, {"motionEffects": false}, {"animationSpeed": 0.5, "windowThemeColor": "#AC12b3"}} {
		group.Go(func() {
			<-start
			if _, err := s.update(t.Context(), patchSettings, patch); err != nil {
				t.Error(err)
			}
		})
	}
	close(start)
	group.Wait()
	call(t, mux, "POST", settingsPath, map[string]any{"locale": "en"}, 200, nil)
	call(t, mux, "PATCH", settingsPath, map[string]any{"theme": "dark"}, 200, nil)
	call(t, mux, "PATCH", settingsPath, map[string]any{"windowThemeColor": nil}, 200, nil)
	expected := maps.Clone(defaults)
	maps.Copy(expected, map[string]any{"locale": "zh", "theme": "dark", "motionEffects": false, "animationSpeed": 0.5})
	var final snapshot
	call(t, mux, "GET", settingsPath, nil, 200, &final)
	if final.Revision != 5 || !maps.Equal(final.Preferences, expected) || !slices.Equal(revisions, []int64{0, 1, 2, 3, 4, 5}) {
		t.Fatalf("settings=%+v revisions=%v", final, revisions)
	}
	restarted := Service{DB: s.DB, Publish: func(string, string, any) {}}
	if err := restarted.Init(t.Context()); err != nil {
		t.Fatal(err)
	}
	stored, err := restarted.read(t.Context())
	if err != nil || stored.Revision != 5 || !maps.Equal(stored.Preferences, expected) {
		t.Fatalf("after restart: %+v %v", stored, err)
	}
}

func TestSettingsRequireCompleteSnapshot(t *testing.T) {
	for key := range defaults {
		incomplete := maps.Clone(defaults)
		delete(incomplete, key)
		if validSettings(incomplete, false) || !validSettings(incomplete, true) {
			t.Fatalf("incorrect snapshot or patch validation without %s", key)
		}
	}
}

func TestSettingsValidation(t *testing.T) {
	_, mux := host(t, func(string, string, any) {})
	for k, v := range map[string]any{
		"desktopStyle": "unknown", "locale": "de", "motionEffects": nil, "theme": "red", "themeId": strings.Repeat("😀", 257),
		"windowThemeColor": "#abca", "dialogTitlebarSize": nil, "animationSpeed": 2.01,
		"escapeAction": []any{}, "wallpaper": map[string]any{}, "unknown": true,
	} {
		call(t, mux, "PATCH", settingsPath, map[string]any{k: v}, 400, nil)
	}
	for _, input := range []map[string]any{{}, {"theme": "dark"}, {"locale": "en", "theme": "light"}} {
		call(t, mux, "POST", settingsPath, input, 400, nil)
	}
	call(t, mux, "POST", settingsPath, map[string]any{"locale": "en"}, 200, nil)
	var saved snapshot
	call(t, mux, "GET", settingsPath, nil, 200, &saved)
	if saved.Revision != 1 || !maps.Equal(saved.Preferences, defaults) {
		t.Fatalf("invalid input changed settings: %+v", saved)
	}
}
