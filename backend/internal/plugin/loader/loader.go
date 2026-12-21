// Package loader binds both compiled and installed sources to one registry.
package loader

import (
	"context"
	"fmt"
	"net/http"

	"github.com/0honus0/nexus-terminal/backend/internal/hostapi"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/assets"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/builtin"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/entries"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/registry"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/registry/api"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/runtime"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/store"
	"github.com/0honus0/nexus-terminal/backend/internal/system/module"
)

func Register(ctx context.Context, host *module.Registrar) error {
	return register(ctx, host, builtin.Linked())
}

func register(ctx context.Context, host *module.Registrar, factories []builtin.Factory) error {
	records := new(store.Service)
	files := new(assets.Store)
	backends := &runtime.Service{Storage: records}
	plugins := &registry.Service{Storage: records, Assets: files, Backends: backends}
	instances := make([]builtin.Plugin, len(factories))
	for i, f := range factories {
		if f.New == nil {
			return fmt.Errorf("missing plugin factory %q", f.ID)
		}
		instance := f.New()
		if instance == nil {
			return fmt.Errorf("missing plugin instance %q", f.ID)
		}
		if err := plugins.Link(f.ID, instance); err != nil {
			return err
		}
		instances[i] = instance
	}
	if err := host.Register(ctx, records, files, backends, plugins, &entries.Routes{Entries: plugins, Files: files}); err != nil {
		return err
	}
	for i, instance := range instances {
		if err := ctx.Err(); err != nil {
			return err
		}
		id := factories[i].ID
		app := backends.Bind(id, hostapi.Extensions{
			DB: host.Database.Scope(id), Client: http.DefaultClient,
			Plugins: struct{ registryapi.Registry }{plugins},
		})
		if err := instance.Register(app); err != nil {
			return fmt.Errorf("register %s: %w", id, err)
		}
	}
	return nil
}
