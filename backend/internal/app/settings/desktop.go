package settings

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"reflect"

	"github.com/0honus0/nexus-terminal/backend/internal/platform/web"
)

// Layouts are read on desktop startup and on write conflicts. They are never
// part of the subscribed settings snapshot.
const (
	layoutPath  = settingsPath + "/layout"
	maxDockPins = 1024
	desktopRows = 6
	wideColumns = 12
)

type layoutSnapshot struct {
	Revision int64          `json:"revision"`
	Layout   map[string]any `json:"layout"`
}

func keyString(value any) bool {
	s, ok := value.(string)
	return ok && s != "" && stringLength(s) <= 2048
}

func uniqueKeys(value any) bool {
	items, ok := value.([]any)
	if !ok {
		return false
	}
	seen := make(map[any]bool)
	for _, key := range items {
		if !keyString(key) || seen[key] {
			return false
		}
		seen[key] = true
	}
	return true
}

func validProfile(profile map[string]any, columns int) bool {
	pages, ok := profile["pages"].([]any)
	if len(profile) != 3 || !ok || len(pages) == 0 || !keyString(profile["current"]) || !uniqueKeys(profile["hidden"]) {
		return false
	}
	keys, ids := make(map[any]bool), make(map[any]bool)
	for _, key := range profile["hidden"].([]any) {
		keys[key] = true
	}
	for _, raw := range pages {
		page, _ := raw.(map[string]any)
		tiles, ok := page["tiles"].([]any)
		id := page["id"]
		if len(page) != 2 || !ok || !keyString(id) || ids[id] {
			return false
		}
		ids[id] = true
		var grid [desktopRows][wideColumns]bool
		for _, raw := range tiles {
			tile, _ := raw.(map[string]any)
			key := tile["key"]
			if len(tile) != 5 || !keyString(key) || keys[key] {
				return false
			}
			keys[key] = true
			x, y, w, h := coordinate(tile["x"]), coordinate(tile["y"]), coordinate(tile["w"]), coordinate(tile["h"])
			if x < 0 || y < 0 || w < 1 || h < 1 || x+w > columns || y+h > len(grid) {
				return false
			}
			for row := y; row < y+h; row++ {
				for col := x; col < x+w; col++ {
					if grid[row][col] {
						return false
					}
					grid[row][col] = true
				}
			}
		}
	}
	return ids[profile["current"]]
}

func coordinate(value any) int {
	n, ok := value.(float64)
	if !ok || n < 0 || n > wideColumns || n != math.Trunc(n) {
		return -1
	}
	return int(n)
}

func validLayout(layout map[string]any) bool {
	if len(layout) != 3 {
		return false
	}
	for profile, columns := range map[string]int{"compact": 4, "medium": 6, "wide": wideColumns} {
		data, _ := layout[profile].(map[string]any)
		if !validProfile(data, columns) {
			return false
		}
	}
	return true
}

func (s *Service) readLayout(ctx context.Context) (layoutSnapshot, error) {
	var saved layoutSnapshot
	var raw string
	err := s.DB.QueryRowContext(ctx, "SELECT revision,value FROM desktop_layout WHERE id='owner'").Scan(&saved.Revision, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return saved, nil
	}
	if err != nil {
		return saved, err
	}
	if json.Unmarshal([]byte(raw), &saved.Layout) != nil || !validLayout(saved.Layout) {
		return layoutSnapshot{}, errInvalid
	}
	return saved, nil
}

func (s *Service) layout(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Revision *int64         `json:"revision"`
		Layout   map[string]any `json:"layout"`
	}
	if r.Method == http.MethodPut {
		if !web.Decode(w, r, &input) {
			return
		}
		if input.Revision == nil || *input.Revision < 0 || !validLayout(input.Layout) {
			web.Fail(w, 400, "HTTP_INVALID_REQUEST")
			return
		}
	}
	current, err := s.readLayout(r.Context())
	if err != nil {
		web.Fail(w, 500, "HTTP_INTERNAL_ERROR")
		return
	}
	if input.Revision != nil {
		if *input.Revision != current.Revision {
			web.JSONStatus(w, 409, current)
			return
		}
		if !reflect.DeepEqual(input.Layout, current.Layout) {
			raw, err := json.Marshal(input.Layout)
			if err != nil {
				web.Fail(w, 400, "HTTP_INVALID_REQUEST")
				return
			}
			var rev int64
			err = s.DB.QueryRowContext(r.Context(), `INSERT INTO desktop_layout(id,revision,value) VALUES('owner',1,?)
			ON CONFLICT(id) DO UPDATE SET revision=revision+1,value=excluded.value WHERE revision=? RETURNING revision`,
				string(raw), current.Revision).Scan(&rev)
			if errors.Is(err, sql.ErrNoRows) {
				if latest, e := s.readLayout(r.Context()); e == nil {
					web.JSONStatus(w, 409, latest)
					return
				}
			}
			if err != nil {
				web.Fail(w, 500, "HTTP_INTERNAL_ERROR")
				return
			}
			current = layoutSnapshot{rev, input.Layout}
		}
	}
	web.JSON(w, current)
}

// Change only the specified entries so concurrent pins never replace a peer's list.
func (s *Service) pins(w http.ResponseWriter, r *http.Request) {
	var change map[string]any
	if !web.Decode(w, r, &change) {
		return
	}
	_, ok := change["pinned"].(bool)
	if len(change) != 2 || !ok || !validField("dockPins", change["keys"]) || len(change["keys"].([]any)) == 0 {
		web.Fail(w, 400, "HTTP_INVALID_REQUEST")
		return
	}
	saved, err := s.update(r.Context(), changePins, change)
	if errors.Is(err, errTooManyPins) {
		web.Fail(w, 400, "HTTP_INVALID_REQUEST")
		return
	}
	if err != nil {
		web.Fail(w, 500, "HTTP_INTERNAL_ERROR")
		return
	}
	web.JSON(w, saved)
}

var errTooManyPins = errors.New("too many dock pins")

func changedPins(current, keys []any, pinned bool) []any {
	requested := make(map[any]bool)
	for _, key := range keys {
		requested[key] = true
	}
	result := make([]any, 0, len(current))
	for _, key := range current {
		if pinned || !requested[key] {
			result = append(result, key)
		}
		delete(requested, key)
	}
	if pinned {
		for _, key := range keys {
			if requested[key] {
				result = append(result, key)
			}
		}
	}
	return result
}
