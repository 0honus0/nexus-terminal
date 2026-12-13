package backup

import (
	"context"
	"database/sql"
	"encoding/json"
	"reflect"
	"slices"

	"github.com/0honus0/nexus-terminal/internal/platform/policy"
	"github.com/0honus0/nexus-terminal/internal/plugin/backend"
)

var storageTable = declaration{
	Table: "storage", Version: 1, Keys: []string{"id"},
	Fields: map[string]string{"id": "plain", "value": "plain"},
}

type reference struct {
	Consumer string `json:"consumer"`
	Provider string `json:"provider"`
	Value    string `json:"value"`
}

func (e *entry) captureRows(ctx context.Context, tx *sql.Tx, capturedBytes *int) error {
	var active vaultIndex
	return backend.WalkStorage(ctx, tx, e.PluginID, func(r row) error {
		// WalkStorage orders the index ahead of its blocks. Retired and
		// staged ciphertext, including a first write without an index,
		// must not travel with a portable snapshot or consume its budget.
		if e.PluginID == policy.VaultStorage {
			if r.ID == "vault" {
				var err error
				active, err = parseVaultIndex(r.Value)
				if err != nil {
					return err
				}
			} else if vaultChunk.MatchString(r.ID) && !slices.Contains(active.keys, r.ID) {
				return nil
			}
		}
		*capturedBytes += len(r.Value) + len(r.ID) + len(`{"id":"","value":""}`)
		if *capturedBytes > captureLimit {
			return errTooLarge
		}
		e.Rows = append(e.Rows, r)
		return nil
	})
}

// The host validates the storage envelope, not the plugin's private schema.
func validateStorage(rows []row) error {
	if rows == nil {
		return errInvalid
	}
	seen := make(map[string]bool, len(rows))
	for _, r := range rows {
		if seen[r.ID] || !r.Valid() {
			return errInvalid
		}
		seen[r.ID] = true
	}
	return nil
}

func (a *archive) validatePlugins() error {
	grants := policy.PortableStorage()
	dependencies := make(map[string]map[string]string, len(a.Packages))
	for i, p := range a.Packages {
		e := &a.Entries[i+1]
		_, duplicate := dependencies[p.PluginID]
		if duplicate || p.PluginID != e.PluginID || !slices.Contains(grants, p.PluginID) {
			return errMismatch
		}
		if p.PluginVersion == "" || p.PluginVersion != e.PluginVersion || !reflect.DeepEqual(e.Table, storageTable) {
			return errMismatch
		}
		dependencies[p.PluginID] = p.DependsOn
		if err := validateStorage(e.Rows); err != nil {
			return err
		}
		if p.PluginID == policy.VaultStorage {
			if _, err := readVault(e, false); err != nil {
				return err
			}
		}
	}
	// Dependencies in the portable set are part of the same snapshot.
	for _, p := range a.Packages {
		for id := range p.DependsOn {
			if _, included := dependencies[id]; !included && slices.Contains(grants, id) {
				return errDependency
			}
		}
	}
	seen := map[[2]string]bool{}
	for _, r := range a.References {
		key := [2]string{r.Consumer, r.Provider}
		_, exported := dependencies[r.Provider]
		if seen[key] || !exported || dependencies[r.Consumer][r.Provider] == "" ||
			!backend.ValidReference(r.Consumer, r.Provider, json.RawMessage(r.Value)) {
			return errRelationship
		}
		seen[key] = true
	}
	return nil
}

func (a *archive) includes(id string) bool {
	return slices.ContainsFunc(a.Packages, func(p backupPackage) bool { return p.PluginID == id })
}

func (a *archive) captureReferences(ctx context.Context, tx *sql.Tx, size *int) error {
	if len(a.Packages) == 0 {
		return nil
	}
	return backend.WalkReferences(ctx, tx, func(consumer, provider string, value json.RawMessage) error {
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
func (a *archive) checkReferences(ctx context.Context, tx *sql.Tx) error {
	if len(a.Packages) == 0 {
		return nil
	}
	return backend.WalkReferences(ctx, tx, func(consumer, provider string, _ json.RawMessage) error {
		if a.includes(consumer) != a.includes(provider) {
			return errRelationship
		}
		return nil
	})
}

func (a *archive) restoreReferences(ctx context.Context, tx *sql.Tx) error {
	for _, p := range a.Packages {
		if err := backend.ClearReferences(ctx, tx, p.PluginID); err != nil {
			return err
		}
	}
	for _, r := range a.References {
		if err := backend.RestoreReference(ctx, tx, r.Consumer, r.Provider, json.RawMessage(r.Value)); err != nil {
			return err
		}
	}
	return nil
}
