package backup

import (
	"context"
	"database/sql"
	"encoding/json"
	"reflect"
	"slices"

	"github.com/0honus0/nexus-terminal/backend/internal/plugin/catalog"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/registry/api"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/store/api"
)

var storageTable = declaration{
	Table: "storage", Version: 2, Keys: []string{"id", "secret"},
	Fields: map[string]string{"id": "plain", "value": "plain", "secret": "boolean"},
}

type reference struct {
	Consumer string `json:"consumer"`
	Provider string `json:"provider"`
	Value    string `json:"value"`
}

func (e *entry) captureRows(ctx context.Context, tx *sql.Tx, store storeapi.Snapshot, capturedBytes *int) error {
	return store.WalkStorage(ctx, tx, e.PluginID, func(r row) error {
		*capturedBytes += len(r.Value) + len(r.ID) + len(`{"id":"","value":""}`)
		if *capturedBytes > captureLimit {
			return errTooLarge
		}
		e.Rows = append(e.Rows, r)
		return nil
	})
}

// The host validates the storage envelope, not the plugin's private schema.
func validateStorage(store storeapi.Snapshot, rows []row) error {
	if rows == nil {
		return errInvalid
	}
	type key struct {
		id     string
		secret bool
	}
	seen := make(map[key]bool, len(rows))
	for _, r := range rows {
		k := key{r.ID, r.Secret}
		if seen[k] || !store.ValidStorage(r) {
			return errInvalid
		}
		seen[k] = true
	}
	return nil
}

func (s *Service) validatePlugins(a *archive, storage []entry) error {
	store := s.app.Host.Snapshot
	dependencies := make(map[string]map[string]string, len(a.Packages))
	for i, p := range a.Packages {
		e := &storage[i]
		_, duplicate := dependencies[p.PluginID]
		if duplicate || p.PluginID != e.PluginID || !catalog.ValidName(p.PluginID) {
			return errMismatch
		}
		if p.PluginVersion == registryapi.LinkedStorageVersion {
			if len(p.DependsOn) != 0 {
				return errMismatch
			}
		} else if !catalog.ValidVersion(p.PluginVersion) {
			return errMismatch
		}
		if p.PluginVersion != e.PluginVersion || !reflect.DeepEqual(e.Table, storageTable) {
			return errMismatch
		}
		dependencies[p.PluginID] = p.DependsOn
		if err := validateStorage(store, e.Rows); err != nil {
			return err
		}
	}
	seen := map[[2]string]bool{}
	for _, r := range a.References {
		key := [2]string{r.Consumer, r.Provider}
		_, exported := dependencies[r.Provider]
		deps, included := dependencies[r.Consumer]
		if seen[key] || !exported || !included || !s.app.Host.Plugins.ValidReference(r.Consumer, r.Provider, deps) ||
			!store.ValidReference(r.Consumer, r.Provider, json.RawMessage(r.Value)) {
			return errRelationship
		}
		seen[key] = true
	}
	return nil
}

func (a *archive) includes(id string) bool {
	return slices.ContainsFunc(a.Packages, func(p backupPackage) bool { return p.PluginID == id })
}

func (a *archive) captureReferences(ctx context.Context, tx *sql.Tx, store storeapi.Snapshot, size *int) error {
	if len(a.Packages) == 0 {
		return nil
	}
	return store.WalkReferences(ctx, tx, func(consumer, provider string, value json.RawMessage) error {
		if !a.includes(consumer) {
			return nil
		}
		*size += len(consumer) + len(provider) + len(value)
		if *size > captureLimit {
			return errTooLarge
		}
		a.References = append(a.References, reference{consumer, provider, string(value)})
		return nil
	})
}

// A target-only consumer must not retain a reference to a replaced provider.
// Check again inside the write transaction in case it changed after preview.
func (a *archive) checkReferences(ctx context.Context, tx *sql.Tx, store storeapi.Snapshot) error {
	if len(a.Packages) == 0 {
		return nil
	}
	return store.WalkReferences(ctx, tx, func(consumer, provider string, _ json.RawMessage) error {
		if a.includes(consumer) != a.includes(provider) {
			return errRelationship
		}
		return nil
	})
}

func (a *archive) restoreReferences(ctx context.Context, tx *sql.Tx, store storeapi.Snapshot) error {
	for _, p := range a.Packages {
		if err := store.ClearReferences(ctx, tx, p.PluginID); err != nil {
			return err
		}
	}
	for _, r := range a.References {
		if err := store.RestoreReference(ctx, tx, r.Consumer, r.Provider, json.RawMessage(r.Value)); err != nil {
			return err
		}
	}
	return nil
}
