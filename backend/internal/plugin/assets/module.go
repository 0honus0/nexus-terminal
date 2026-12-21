package assets

import (
	"errors"
	"path/filepath"

	"github.com/0honus0/nexus-terminal/backend/internal/system/module"
)

func (s *Store) ID() string { return "plugin/assets" }

func (s *Store) Register(app *module.Context) error {
	if app == nil || app.Directory == "" {
		return errors.New("assets: directory required")
	}
	s.Directory = filepath.Join(app.Directory, "packages")
	return nil
}
