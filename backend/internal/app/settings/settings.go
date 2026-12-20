// Package settings owns desktop preferences, revisions and publication order.
package settings

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"reflect"
	"regexp"
	"sync"
	"unicode/utf16"

	"github.com/0honus0/nexus-terminal/backend/internal/platform/web"
)

const (
	PluginID     = "@nexus-terminal/settings"
	settingsPath = "/api/plugins/%40nexus-terminal%2Fsettings/preferences"
)

type Service struct {
	DB      *sql.DB
	Publish func(pluginID, name string, value any)

	// Serialize writes and publication so a late caller cannot publish an older revision.
	write sync.Mutex
}

type snapshot struct {
	Preferences map[string]any `json:"preferences"`
	Revision    int64          `json:"revision"`
}

var defaults = map[string]any{
	"locale": "en", "theme": "system", "themeId": "", "wallpaper": "silk",
	"motionEffects": true, "animationSpeed": 1.2, "escapeAction": "minimize",
	"windowTitlebarSize": "standard", "dialogTitlebarSize": "standard",
	"windowThemeColor": nil,
}

var errInvalid = errors.New("SETTINGS_DATA_INVALID")

var colorPattern = regexp.MustCompile(`^#[A-Fa-f0-9]{6}$`)

// Zod checks JavaScript string lengths in UTF-16 code units.
func stringLength(s string) int {
	var n int
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

func validField(key string, value any) bool {
	switch key {
	case "locale":
		return value == "en" || value == "zh"
	case "theme":
		return value == "system" || value == "light" || value == "dark"
	case "themeId":
		s, ok := value.(string)
		return ok && stringLength(s) <= 512
	case "dockPins":
		return uniqueKeys(value) && len(value.([]any)) <= maxDockPins
	case "desktopStyle":
		return value == "pastel" || value == "glass" || value == "ceramic" || value == "cream"
	case "wallpaper":
		return value == "silk" || value == "grid" || value == "dunes" || value == "minimal"
	case "motionEffects":
		_, ok := value.(bool)
		return ok
	case "animationSpeed":
		speed, ok := value.(float64)
		return ok && speed >= 0.5 && speed <= 2
	case "escapeAction":
		return value == "minimize" || value == "close"
	case "windowTitlebarSize", "dialogTitlebarSize":
		return value == "compact" || value == "standard" || value == "comfortable"
	case "windowThemeColor":
		s, ok := value.(string)
		return value == nil || (ok && colorPattern.MatchString(s))
	}
	return false
}

func validSettings(values map[string]any, partial bool) bool {
	if values == nil {
		return false
	}
	for key, value := range values {
		if !validField(key, value) || partial && key == "dockPins" {
			return false
		}
	}
	if !partial {
		for key := range defaults {
			if _, ok := values[key]; !ok {
				return false
			}
		}
	}
	return true
}

func (s *Service) Init(ctx context.Context) error {
	if _, err := s.DB.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS preferences (
		id TEXT PRIMARY KEY NOT NULL CHECK(id='owner'),
		revision INTEGER NOT NULL CHECK(revision>=0),
		value TEXT NOT NULL
	);
	CREATE TABLE IF NOT EXISTS desktop_layout (
		id TEXT PRIMARY KEY NOT NULL CHECK(id='owner'),
		revision INTEGER NOT NULL CHECK(revision>0),
		value TEXT NOT NULL
	)`); err != nil {
		return err
	}
	raw, err := json.Marshal(defaults)
	if err != nil {
		return err
	}
	if _, err := s.DB.ExecContext(ctx, `INSERT INTO preferences(id, revision, value)
		VALUES('owner', 0, ?) ON CONFLICT(id) DO NOTHING`, string(raw)); err != nil {
		return err
	}
	current, err := s.read(ctx)
	if err != nil {
		return err
	}
	s.Publish(PluginID, "preferences", current)
	return nil
}

func (s *Service) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET "+layoutPath, s.layout)
	mux.HandleFunc("PUT "+layoutPath, s.layout)
	mux.HandleFunc("PATCH "+settingsPath+"/pins", s.pins)
	mux.HandleFunc("GET "+settingsPath, s.settings)
	mux.HandleFunc("POST "+settingsPath, s.settings)
	mux.HandleFunc("PATCH "+settingsPath, s.settings)
}

func (s *Service) read(ctx context.Context) (snapshot, error) {
	var current snapshot
	var raw []byte
	err := s.DB.QueryRowContext(ctx, `SELECT revision, value FROM preferences WHERE id='owner'`).Scan(&current.Revision, &raw)
	if err != nil {
		return snapshot{}, err
	}
	current.Preferences, err = parse(raw)
	return current, err
}

// parse checks a complete stored value. Partial updates are HTTP-only.
func parse(raw []byte) (map[string]any, error) {
	var values map[string]any
	if json.Unmarshal(raw, &values) != nil || !validSettings(values, false) {
		return nil, errInvalid
	}
	return values, nil
}

type change int

const (
	initializeLocale change = iota
	patchSettings
	changePins
)

func (s *Service) update(ctx context.Context, mode change, values map[string]any) (snapshot, error) {
	s.write.Lock()
	defer s.write.Unlock()
	for {
		current, err := s.read(ctx)
		if err != nil {
			return snapshot{}, err
		}
		next := maps.Clone(current.Preferences)
		if mode == changePins {
			currentPins, _ := current.Preferences["dockPins"].([]any)
			pins := changedPins(currentPins, values["keys"].([]any), values["pinned"].(bool))
			if len(pins) > maxDockPins {
				return snapshot{}, errTooManyPins
			}
			if len(pins) == 0 {
				delete(next, "dockPins")
			} else {
				next["dockPins"] = pins
			}
		} else {
			maps.Copy(next, values)
		}
		if len(values) == 0 || current.Revision != 0 && (mode == initializeLocale || reflect.DeepEqual(next, current.Preferences)) {
			return current, nil
		}
		raw, err := json.Marshal(next)
		if err != nil {
			return snapshot{}, err
		}
		result, err := s.DB.ExecContext(ctx, `UPDATE preferences SET value=?, revision=revision+1
			WHERE id='owner' AND revision=?`, string(raw), current.Revision)
		if err != nil {
			return snapshot{}, err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return snapshot{}, err
		}
		if n == 0 {
			continue
		}
		saved := snapshot{Preferences: next, Revision: current.Revision + 1}
		s.Publish(PluginID, "preferences", saved)
		return saved, nil
	}
}

func (s *Service) settings(w http.ResponseWriter, r *http.Request) {
	var current snapshot
	var err error
	switch r.Method {
	case http.MethodPost, http.MethodPatch:
		var values map[string]any
		if !web.Decode(w, r, &values) {
			return
		}
		mode := patchSettings
		if r.Method == http.MethodPost {
			mode = initializeLocale
		}
		if !validSettings(values, true) || mode == initializeLocale && (len(values) != 1 || values["locale"] == nil) {
			web.Fail(w, http.StatusBadRequest, "HTTP_INVALID_REQUEST")
			return
		}
		current, err = s.update(r.Context(), mode, values)
	default:
		current, err = s.read(r.Context())
	}
	if err != nil {
		web.Fail(w, http.StatusInternalServerError, "HTTP_INTERNAL_ERROR")
		return
	}
	web.JSON(w, current)
}
