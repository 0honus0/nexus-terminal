package backup

import (
	"context"
	"database/sql"
	"maps"
	"slices"

	"github.com/0honus0/nexus-terminal/internal/app/marketplace"
	"github.com/0honus0/nexus-terminal/internal/app/settings"
	"github.com/0honus0/nexus-terminal/internal/platform/policy"
	"github.com/0honus0/nexus-terminal/internal/platform/version"
	"github.com/0honus0/nexus-terminal/internal/plugin/backend"
	"github.com/Masterminds/semver/v3"
)

// The on-disk vault wraps each secret in authenticated ciphertext and
// Base64 before the document itself is Base64-encoded. Bound the SQLite
// snapshot separately. encodeArchive checks the exact portable JSON size.
const captureLimit = 2 * archiveLimit

func (s *Service) inventory() marketplace.Inventory {
	if s.Market == nil {
		return marketplace.Inventory{}
	}
	return s.Market.Inventory()
}

func (s *Service) capture(ctx context.Context) (*archive, error) {
	inventory := s.inventory()
	contents := &archive{Packages: []backupPackage{}, References: []reference{}}
	read := func() error {
		tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return err
		}
		defer tx.Rollback()
		value, err := settings.Export(ctx, tx)
		if err != nil {
			return err
		}
		contents.Entries = []entry{{settings.PluginID, version.Host, settingsTable, []row{{ID: "owner", Value: value}}}}
		capturedBytes := len(value)
		for _, id := range policy.PortableStorage() {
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
		if err := contents.captureReferences(ctx, tx, &capturedBytes); err != nil {
			return err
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
		if err := s.transferVault(e, true); err != nil {
			return nil, err
		}
	}
	if err := contents.validate(); err != nil {
		return nil, err
	}
	return contents, nil
}

type targetRequirement struct {
	PluginID  string `json:"pluginId"`
	Required  string `json:"required"`
	Installed string `json:"installed,omitempty"`
}

// Return only package identifiers and versions after the file has been opened
// and its portable storage declarations validated. Never expose table contents.
func (a *archive) checkTarget(inventory marketplace.Inventory) ([]targetRequirement, error) {
	a.revision = inventory.Revision
	var requirements []targetRequirement
	var issue error
	for _, p := range a.Packages {
		target, ok := inventory.Installed[p.PluginID]
		if !ok || p.PluginVersion != target.Version {
			if _, err := semver.StrictNewVersion(p.PluginVersion); err != nil || len(p.PluginVersion) > 256 {
				return nil, errMismatch
			}
			if issue == nil {
				issue = errDependency
				if ok {
					issue = errVersion
				}
			}
			requirements = append(requirements, targetRequirement{p.PluginID, p.PluginVersion, target.Version})
			continue
		}
		if !target.Package.Native() || target.Package.Nexus.AuthMethods {
			return nil, errMismatch
		}
		if !maps.Equal(p.DependsOn, target.Package.Nexus.DependsOn) {
			return nil, errDependency
		}
		for _, id := range slices.Sorted(maps.Keys(p.DependsOn)) {
			required := p.DependsOn[id]
			constraint, err := semver.NewConstraint(required)
			installed, bad := semver.StrictNewVersion(inventory.Installed[id].Version)
			if err != nil || bad != nil || !constraint.Check(installed) {
				if issue == nil {
					issue = errDependency
				}
				item := targetRequirement{id, required, inventory.Installed[id].Version}
				if !slices.Contains(requirements, item) {
					requirements = append(requirements, item)
				}
			}
		}
	}
	return requirements, issue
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
	return a.checkReferences(ctx, tx)
}

func (s *Service) replace(ctx context.Context, a *archive) error {
	var roots []string
	for i := range a.Entries {
		e := &a.Entries[i]
		if e.PluginID == settings.PluginID {
			continue
		}
		if err := s.transferVault(e, false); err != nil {
			return err
		}
		roots = append(roots, e.PluginID)
	}
	if len(roots) == 0 {
		return s.commitArchive(ctx, a)
	}
	return s.Market.WithPluginData(ctx, a.revision, roots, func() error { return s.commitArchive(ctx, a) })
}

func (s *Service) commitArchive(ctx context.Context, a *archive) error {
	return s.Settings.Restore(ctx, a.settings, func(tx *sql.Tx) error {
		if err := a.checkDatabase(ctx, tx); err != nil {
			return err
		}
		for _, e := range a.Entries {
			if e.PluginID == settings.PluginID {
				continue
			}
			if err := backend.ReplaceStorage(ctx, tx, e.PluginID, e.Rows); err != nil {
				return err
			}
		}
		return a.restoreReferences(ctx, tx)
	})
}
