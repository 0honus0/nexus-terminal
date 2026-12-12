// Package preferences owns the single owner's settings and their backup lifecycle.
package preferences

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"regexp"
	"sync"
	"unicode/utf16"

	"github.com/0honus0/nexus-terminal/internal/backend"
	"github.com/0honus0/nexus-terminal/internal/market"
	"github.com/0honus0/nexus-terminal/internal/web"
)

const (
	settingsID   = "@nexus-terminal/settings"
	settingsPath = "/api/plugins/%40nexus-terminal%2Fsettings/preferences"
)

type Service struct {
	Market   *market.Service
	Backends *backend.Service
	DB       *sql.DB
	Publish  func(pluginID, name string, value any)

	// Serialize writes and publication so a late caller cannot publish an older revision.
	write  sync.Mutex
	backup backups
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
		if !validField(key, value) {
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
	s.Publish(settingsID, "preferences", current)
	s.Publish(backupID, "backup.status", jobStatus{})
	return nil
}

func (s *Service) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET "+settingsPath, s.settings)
	mux.HandleFunc("POST "+settingsPath, s.settings)
	mux.HandleFunc("PATCH "+settingsPath, s.settings)
	mux.HandleFunc("POST "+backupPath+"/export", s.export)
	mux.HandleFunc("POST "+backupPath+"/preview", s.preview)
	mux.HandleFunc("POST "+backupPath+"/restore", s.restore)
	mux.HandleFunc("GET "+backupPath+"/status", s.status)
}

func (s *Service) read(ctx context.Context) (snapshot, error) {
	var current snapshot
	var raw []byte
	err := s.DB.QueryRowContext(ctx, `SELECT revision, value FROM preferences WHERE id='owner'`).Scan(&current.Revision, &raw)
	if err != nil {
		return snapshot{}, err
	}
	if json.Unmarshal(raw, &current.Preferences) != nil || !validSettings(current.Preferences, false) {
		return snapshot{}, errors.New("SETTINGS_DATA_INVALID")
	}
	return current, nil
}

type change int

const (
	initializeLocale change = iota
	patchSettings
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
		maps.Copy(next, values)
		if len(values) == 0 || current.Revision != 0 && (mode == initializeLocale || maps.Equal(next, current.Preferences)) {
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
		s.Publish(settingsID, "preferences", saved)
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
