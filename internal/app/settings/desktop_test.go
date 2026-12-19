package settings

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"slices"
	"sync"
	"testing"
)

func TestLayoutRevisionIsIndependent(t *testing.T) {
	var updates int
	s, mux := host(t, func(string, string, any) { updates++ })
	var initial layoutSnapshot
	call(t, mux, "GET", layoutPath, nil, 200, &initial)
	if initial.Layout != nil || initial.Revision != 0 {
		t.Fatal(initial)
	}
	var codes [2]int
	var snapshots [2]layoutSnapshot
	var group sync.WaitGroup
	start := make(chan struct{})
	for i, id := range []string{"a", "b"} {
		profile := map[string]any{"pages": []any{map[string]any{"id": id, "tiles": []any{}}}, "hidden": []string{}, "current": id}
		raw, err := json.Marshal(layoutSnapshot{Layout: map[string]any{"compact": profile, "medium": profile, "wide": profile}})
		if err != nil {
			t.Fatal(err)
		}
		group.Go(func() {
			req := httptest.NewRequest("PUT", layoutPath, bytes.NewReader(raw))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			<-start
			mux.ServeHTTP(w, req)
			codes[i] = w.Code
			if err := json.Unmarshal(w.Body.Bytes(), &snapshots[i]); err != nil {
				t.Error(err)
			}
		})
	}
	close(start)
	group.Wait()
	slices.Sort(codes[:])
	if codes != [2]int{200, 409} || snapshots[0].Revision != 1 || !reflect.DeepEqual(snapshots[0], snapshots[1]) {
		t.Fatalf("responses %v %+v", codes, snapshots)
	}
	call(t, mux, "PUT", layoutPath, snapshots[0], 200, nil)
	stored, err := s.readLayout(t.Context())
	if err != nil || !reflect.DeepEqual(stored, snapshots[0]) || updates != 1 {
		t.Fatalf("saved %+v, updates %d, err %v", stored, updates, err)
	}
	var prefs snapshot
	call(t, mux, "GET", settingsPath, nil, 200, &prefs)
	if prefs.Revision != 0 {
		t.Fatal(prefs)
	}
}

func TestInvalidDesktopLayout(t *testing.T) {
	_, mux := host(t, func(string, string, any) {})
	for _, scenario := range []string{"empty", "missing", "unknown", "page", "current", "hidden", "overlap", "duplicate", "fraction", "overflow", "type", "size", "key"} {
		t.Run(scenario, func(t *testing.T) {
			tile := map[string]any{"key": "a", "x": 0, "y": 0, "w": 1, "h": 1}
			page := map[string]any{"id": "home", "tiles": []any{tile}}
			profile := map[string]any{"pages": []any{page}, "hidden": []string{}, "current": "home"}
			layout := map[string]any{"compact": profile, "medium": profile, "wide": profile}
			switch scenario {
			case "empty":
				profile["pages"] = []any{}
			case "missing":
				delete(layout, "compact")
			case "unknown":
				layout["unknown"] = profile
			case "page":
				profile["pages"] = []any{page, map[string]any{"id": "home", "tiles": []any{}}}
			case "current":
				profile["current"] = "other"
			case "hidden":
				profile["hidden"] = []string{"a"}
			case "overlap":
				page["tiles"] = []any{tile, map[string]any{"key": "b", "x": 0, "y": 0, "w": 1, "h": 1}}
			case "duplicate":
				page["tiles"] = []any{tile, map[string]any{"key": "a", "x": 1, "y": 0, "w": 1, "h": 1}}
			case "fraction":
				tile["x"] = 0.1
			case "overflow":
				tile["x"] = 4
			case "type":
				tile["x"] = "0"
			case "size":
				tile["h"] = 0
			case "key":
				tile["key"] = []any{}
			}
			call(t, mux, "PUT", layoutPath, layoutSnapshot{Layout: layout}, 400, nil)
		})
	}
}

func TestDockPinChanges(t *testing.T) {
	const path = settingsPath + "/pins"
	var updates []int64
	service, mux := host(t, func(_, _ string, v any) { updates = append(updates, v.(snapshot).Revision) })
	for _, keys := range []any{nil, []string{}, []string{"a", "a"}, []string{""}, []any{1}} {
		call(t, mux, "PATCH", path, map[string]any{"keys": keys, "pinned": true}, 400, nil)
	}
	call(t, mux, "PATCH", settingsPath, map[string]any{"dockPins": []string{"a"}}, 400, nil)
	var group sync.WaitGroup
	for _, key := range []string{"a", "b"} {
		group.Go(func() {
			if _, err := service.update(t.Context(), changePins, map[string]any{"keys": []any{key}, "pinned": true}); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	var response snapshot
	call(t, mux, "PATCH", path, map[string]any{"keys": []string{"a", "b"}, "pinned": true}, 200, &response)
	if response.Revision != 2 || len(response.Preferences["dockPins"].([]any)) != 2 {
		t.Fatal(response)
	}
	call(t, mux, "PATCH", settingsPath, map[string]any{"desktopStyle": "glass"}, 200, nil)
	call(t, mux, "PATCH", path, map[string]any{"keys": []string{"a"}, "pinned": false}, 200, nil)
	call(t, mux, "GET", settingsPath, nil, 200, &response)
	if !reflect.DeepEqual(response.Preferences["dockPins"], []any{"b"}) || response.Preferences["desktopStyle"] != "glass" || !slices.Equal(updates, []int64{0, 1, 2, 3, 4}) {
		t.Fatalf("%+v %v", response, updates)
	}
	var empty snapshot
	call(t, mux, "PATCH", path, map[string]any{"keys": []string{"b"}, "pinned": false}, 200, &empty)
	if _, ok := empty.Preferences["dockPins"]; ok {
		t.Fatal(empty)
	}
}
