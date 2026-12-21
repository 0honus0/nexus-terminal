package runtime

import (
	"errors"
	"path/filepath"

	"github.com/0honus0/nexus-terminal/backend/internal/system/module"
)

func (s *Service) ID() string { return "plugin/runtime" }

func (s *Service) Register(app *module.Context) error {
	if app == nil || app.HTTP == nil || s.Storage == nil || app.State == nil || app.Auth == nil {
		return errors.New("runtime: missing host capabilities")
	}

	s.Directory = filepath.Join(app.Directory, ".shadow")
	s.Auth = app.Auth
	s.State = app.State
	s.PublicOrigin = app.PublicOrigin
	s.routes = app.HTTP.Group("/plugins")
	s.registerHTTP(s.routes)
	return nil
}
