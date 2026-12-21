package settings

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"reflect"
)

// Layouts are read on desktop startup and on write conflicts. They are never
// part of the subscribed settings snapshot.
const (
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

var errLayoutConflict = errors.New("desktop layout changed")

func (s *Service) saveLayout(ctx context.Context, input layoutSnapshot) (layoutSnapshot, error) {
	current, err := s.readLayout(ctx)
	if err != nil {
		return layoutSnapshot{}, err
	}
	if input.Revision != current.Revision {
		return current, errLayoutConflict
	}
	if reflect.DeepEqual(input.Layout, current.Layout) {
		return current, nil
	}
	revision, err := s.storeLayout(ctx, input)
	if errors.Is(err, sql.ErrNoRows) {
		latest, readErr := s.readLayout(ctx)
		if readErr != nil {
			return layoutSnapshot{}, readErr
		}
		return latest, errLayoutConflict
	}
	if err != nil {
		return layoutSnapshot{}, err
	}
	input.Revision = revision
	return input, nil
}

var errTooManyPins = errors.New("too many dock pins")

func applyPins(preferences map[string]any, keys []any, pinned bool) error {
	current, _ := preferences["dockPins"].([]any)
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
	if len(result) > maxDockPins {
		return errTooManyPins
	}
	if len(result) == 0 {
		delete(preferences, "dockPins")
	} else {
		preferences["dockPins"] = result
	}
	return nil
}
