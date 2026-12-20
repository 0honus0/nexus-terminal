package backup

import (
	"context"
	"database/sql"
	"maps"
	"slices"

	"github.com/0honus0/nexus-terminal/backend/internal/app/marketplace"
	"github.com/0honus0/nexus-terminal/backend/internal/app/settings"
	"github.com/0honus0/nexus-terminal/backend/internal/platform/storage"
	"github.com/0honus0/nexus-terminal/backend/internal/platform/version"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/runtime"
	"github.com/Masterminds/semver/v3"
)

// Bound the streaming snapshot independently of the final encoded JSON size.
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
		// Empty namespaces are significant: restore must clear stale target rows.
		for _, id := range slices.Sorted(maps.Keys(inventory.Installed)) {
			pkg := inventory.Installed[id]
			if !pkg.Native {
				continue
			}

			e := entry{id, pkg.Version, storageTable, []row{}}
			err := e.captureRows(ctx, tx, s.Storage, &capturedBytes)
			if err != nil {
				return err
			}
			contents.Packages = append(contents.Packages, backupPackage{id, pkg.Version, pkg.DependsOn})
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
			if issue == nil {
				issue = errDependency
				if ok {
					issue = errVersion
				}
			}
			requirements = append(requirements, targetRequirement{p.PluginID, p.PluginVersion, target.Version})
			continue
		}
		if !target.Native {
			return nil, errMismatch
		}
		if !maps.Equal(p.DependsOn, target.DependsOn) {
			return nil, errDependency
		}
		for _, id := range slices.Sorted(maps.Keys(p.DependsOn)) {
			if inventory.Installed[id].Native && !a.includes(id) {
				return nil, errDependency
			}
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

// Each owner checks its own tables. Repeat all checks in the write
// transaction because a successful preview may be several minutes old.
func (a *archive) checkDatabase(ctx context.Context, tx *sql.Tx) error {
	for _, check := range []func(context.Context, *sql.Tx) error{
		settings.CheckRestore, storage.CheckStorage, runtime.CheckReferences,
	} {
		switch err := check(ctx, tx); err {
		case nil:
		case storage.ErrTrigger:
			return errTrigger
		case storage.ErrForeignKey:
			return errRelationship
		default:
			return err
		}
	}
	return a.checkReferences(ctx, tx)
}

func (s *Service) replace(ctx context.Context, a *archive) error {
	roots := make([]string, 0, len(a.Packages))
	for _, p := range a.Packages {
		roots = append(roots, p.PluginID)
	}
	if s.Market == nil {
		if len(roots) != 0 {
			return errDependency
		}
		return s.commitArchive(ctx, a)
	}
	return s.Market.WithPluginData(ctx, a.revision, roots, func() error { return s.commitArchive(ctx, a) })
}

// Acquire the market slot and pause affected instances before taking the
// preferences lock. No plugin callback may run on the single DB connection.
func (s *Service) commitArchive(ctx context.Context, a *archive) error {
	return s.Settings.WithRestore(ctx, a.Entries[0].Rows[0].Value, func(write settings.WriteRestore) error {
		tx, err := s.DB.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := a.checkDatabase(ctx, tx); err != nil {
			return err
		}
		for _, e := range a.Entries[1:] {
			if err := s.Storage.ReplaceStorage(ctx, tx, e.PluginID, e.Rows); err != nil {
				return err
			}
		}
		if err := a.restoreReferences(ctx, tx); err != nil {
			return err
		}
		if err := write(tx); err != nil {
			return err
		}
		return tx.Commit()
	})
}
