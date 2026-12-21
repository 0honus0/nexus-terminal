package settings

import (
	"errors"
	"net/http"

	"github.com/0honus0/nexus-terminal/backend/internal/infra/httpserver/api"
)

func (s *Service) registerHTTP() {
	s.app.HTTP.GET("/preferences", s.getPreferences)
	s.app.HTTP.POST("/preferences", s.initializeLocale)
	s.app.HTTP.PATCH("/preferences", s.patchPreferences)
	s.app.HTTP.PATCH("/pins", s.patchPins)
	s.app.HTTP.GET("/layout", s.getLayout)
	s.app.HTTP.PUT("/layout", s.putLayout)
}

func (s *Service) getPreferences(c httpapi.Request) {
	current, err := s.read(c.Context())
	respond(c, current, err)
}

func (s *Service) initializeLocale(c httpapi.Request) {
	var values map[string]any
	if !c.Decode(&values) {
		return
	}
	locale, ok := values["locale"].(string)
	if len(values) != 1 || !ok || !validField("locale", locale) {
		c.Fail(http.StatusBadRequest, "HTTP_INVALID_REQUEST")
		return
	}
	saved, err := s.update(c.Context(), initializeLocale(locale))
	respond(c, saved, err)
}

func (s *Service) patchPreferences(c httpapi.Request) {
	var values map[string]any
	if !c.Decode(&values) {
		return
	}
	if !validSettings(values, true) {
		c.Fail(http.StatusBadRequest, "HTTP_INVALID_REQUEST")
		return
	}
	saved, err := s.update(c.Context(), patchSettings(values))
	respond(c, saved, err)
}

// Change only the specified entries so concurrent pins never replace a peer's list.
func (s *Service) patchPins(c httpapi.Request) {
	var change map[string]any
	if !c.Decode(&change) {
		return
	}
	keys, _ := change["keys"].([]any)
	pinned, ok := change["pinned"].(bool)
	if len(change) != 2 || !ok || len(keys) == 0 || !validField("dockPins", keys) {
		c.Fail(http.StatusBadRequest, "HTTP_INVALID_REQUEST")
		return
	}
	saved, err := s.update(c.Context(), changePins(keys, pinned))
	respond(c, saved, err)
}

func (s *Service) getLayout(c httpapi.Request) {
	current, err := s.readLayout(c.Context())
	respond(c, current, err)
}

func (s *Service) putLayout(c httpapi.Request) {
	var input struct {
		Revision *int64         `json:"revision"`
		Layout   map[string]any `json:"layout"`
	}
	if !c.Decode(&input) {
		return
	}
	if input.Revision == nil || *input.Revision < 0 || !validLayout(input.Layout) {
		c.Fail(http.StatusBadRequest, "HTTP_INVALID_REQUEST")
		return
	}
	current, err := s.saveLayout(c.Context(), layoutSnapshot{Revision: *input.Revision, Layout: input.Layout})
	respond(c, current, err)
}

func respond(c httpapi.Request, value any, err error) {
	switch {
	case err == nil:
		c.JSON(value)
	case errors.Is(err, errLayoutConflict):
		c.JSONStatus(http.StatusConflict, value)
	case errors.Is(err, errTooManyPins):
		c.Fail(http.StatusBadRequest, "HTTP_INVALID_REQUEST")
	default:
		c.Fail(http.StatusInternalServerError, "HTTP_INTERNAL_ERROR")
	}
}
