package settings

import (
	"encoding/json"
	"errors"
	"regexp"
	"unicode/utf16"
)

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

// parse checks a complete stored value. Partial updates are HTTP-only.
func parse(raw []byte) (map[string]any, error) {
	var values map[string]any
	if json.Unmarshal(raw, &values) != nil || !validSettings(values, false) {
		return nil, errInvalid
	}
	return values, nil
}
