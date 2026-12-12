package preferences

import (
	"context"
	"database/sql"
	"encoding/json"
	"maps"
	"slices"

	"github.com/0honus0/nexus-terminal/internal/backend"
	"github.com/0honus0/nexus-terminal/internal/market"
	"github.com/0honus0/nexus-terminal/internal/version"
	"github.com/Masterminds/semver/v3"
)

// The on-disk vault wraps each secret in authenticated ciphertext and
// Base64 before the document itself is Base64-encoded. Bound the SQLite
// snapshot separately. encodeArchive checks the exact portable JSON size.
const captureLimit = 2 * archiveLimit

func (s *Service) inventory() market.Inventory {
	if s.Market == nil {
		return market.Inventory{}
	}
	return s.Market.Inventory()
}

func (s *Service) capture(ctx context.Context) (*archive, error) {
	inventory := s.inventory()
	contents := &archive{Packages: []backupPackage{}}
	read := func() error {
		tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return err
		}
		defer tx.Rollback()
		var value string
		if err := tx.QueryRowContext(ctx, "SELECT value FROM preferences WHERE id='owner'").Scan(&value); err != nil {
			return err
		}
		contents.Entries = []entry{{settingsID, version.Host, settingsTable, []row{{ID: "owner", Value: value}}}}
		capturedBytes := len(value)
		for _, id := range slices.Sorted(maps.Keys(portable)) {
			pkg, ok := inventory.Installed[id]
			if !ok {
				continue
			}
			if !pkg.Package.Native() || pkg.Package.Nexus.AuthMethods {
				return errMismatch
			}
			e := entry{id, pkg.Version, storageTable, []row{}}
			err := e.captureRows(ctx, tx, &capturedBytes)
			if err != nil {
				return err
			}
			contents.Packages = append(contents.Packages, backupPackage{id, pkg.Version, pkg.Package.Nexus.DependsOn, pkg.Enabled})
			contents.Entries = append(contents.Entries, e)
		}
		return tx.Commit()
	}
	if s.Market != nil {
		if err := s.Market.WithPluginData(ctx, inventory.Revision, nil, read); err != nil {
			return nil, err
		}
	} else if err := read(); err != nil {
		return nil, err
	}
	for i := range contents.Entries {
		e := &contents.Entries[i]
		if e.PluginID == credentialsID {
			if err := s.transferVault(e, true); err != nil {
				return nil, err
			}
		}
	}
	if err := contents.validate(); err != nil {
		return nil, err
	}
	return contents, nil
}

func (e *entry) captureRows(ctx context.Context, tx *sql.Tx, capturedBytes *int) error {
	id := e.PluginID
	indexes := map[string]string{}
	var active map[string]chunkInfo
	return backend.WalkStorage(ctx, tx, id, func(r row) error {
		if id == workspaceID || id == credentialsID || id == connectionsID {
			// Sorted storage places each index before its own chunks.
			// The background belongs to appearance and precedes catalog.
			if r.ID == "catalog" || r.ID == "appearance" || r.ID == "vault" {
				indexes[r.ID] = r.Value
				var err error
				active, err = activeChunks(indexes)
				if err != nil {
					return err
				}
			} else if chunkKey.MatchString(r.ID) && active[r.ID].size == 0 {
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

func (a *archive) checkTarget(inventory market.Inventory) error {
	a.revision = inventory.Revision
	for _, p := range a.Packages {
		target, ok := inventory.Installed[p.PluginID]
		if !ok {
			return errDependency
		}
		if !target.Package.Native() || target.Package.Nexus.AuthMethods {
			return errMismatch
		}
		if p.PluginVersion != target.Version {
			return errVersion
		}
		if !maps.Equal(p.DependsOn, target.Package.Nexus.DependsOn) {
			return errDependency
		}
		for id, required := range p.DependsOn {
			constraint, err := semver.NewConstraint(required)
			installed, bad := semver.StrictNewVersion(inventory.Installed[id].Version)
			if err != nil || bad != nil || !constraint.Check(installed) {
				return errDependency
			}
		}
	}
	return nil
}

// Reject indirect writes through trigger code or foreign key actions. SQL
// identifiers and the replacement scopes are host-owned, never archive input.
func (a *archive) checkDatabase(ctx context.Context, tx *sql.Tx) error {
	var trigger, foreign bool
	if err := tx.QueryRowContext(ctx, `SELECT
 EXISTS(SELECT 1 FROM sqlite_schema WHERE type='trigger' AND tbl_name IN ('preferences','backend_storage','backend_references')),
 EXISTS(SELECT 1 FROM sqlite_schema s JOIN pragma_foreign_key_list(s.name) f WHERE s.type='table' AND f."table" IN ('preferences','backend_storage','backend_references'))`).Scan(&trigger, &foreign); err != nil {
		return err
	}
	if trigger {
		return errTrigger
	}
	if foreign {
		return errRelationship
	}
	if a.references == nil && slices.ContainsFunc(a.Packages, func(p backupPackage) bool { return p.PluginID == credentialsID }) {
		inUse, err := backend.HasCredentialReferences(ctx, tx)
		if err != nil {
			return err
		}
		if inUse {
			return errRelationship
		}
	}
	return nil
}

func (s *Service) replace(ctx context.Context, a *archive) error {
	var roots []string
	for i := range a.Entries {
		e := &a.Entries[i]
		if e.PluginID == settingsID {
			continue
		}
		if e.PluginID == credentialsID {
			if err := s.transferVault(e, false); err != nil {
				return err
			}
		}
		roots = append(roots, e.PluginID)
	}
	if len(roots) == 0 {
		return s.commitArchive(ctx, a)
	}
	return s.Market.WithPluginData(ctx, a.revision, roots, func() error { return s.commitArchive(ctx, a) })
}

func (s *Service) commitArchive(ctx context.Context, a *archive) error {
	s.write.Lock()
	defer s.write.Unlock()
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := a.checkDatabase(ctx, tx); err != nil {
		return err
	}
	raw, err := json.Marshal(a.settings)
	if err != nil {
		return err
	}
	saved := snapshot{Preferences: a.settings}
	if err := tx.QueryRowContext(ctx, "UPDATE preferences SET value=?, revision=revision+1 WHERE id='owner' RETURNING revision", string(raw)).Scan(&saved.Revision); err != nil {
		return err
	}
	for _, e := range a.Entries {
		if e.PluginID == settingsID {
			continue
		}
		if err := backend.ReplaceStorage(ctx, tx, e.PluginID, e.Rows); err != nil {
			return err
		}
	}
	if refs := a.references; refs != nil {
		if err := backend.ReplaceCredentialReferences(ctx, tx, refs.Targets, refs.Proxies, refs.Desktops); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.Publish(settingsID, "preferences", saved)
	return nil
}
