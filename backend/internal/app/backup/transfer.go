package backup

import (
	"context"
	"database/sql"
	"maps"
	"slices"

	"github.com/0honus0/nexus-terminal/backend/internal/infra/sqlite/api"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/registry/api"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/store/api"
	"github.com/Masterminds/semver/v3"
)

// Bound the streaming snapshot independently of the final encoded JSON size.
const captureLimit = 2 * archiveLimit

func (s *Service) capture(ctx context.Context) (*archive, error) {
	inventory := s.app.Host.Plugins.Inventory()
	contents := &archive{Entries: []entry{}, Packages: []backupPackage{}, References: []reference{}}
	read := func() error {
		tx, err := s.app.Host.DB.SQL().BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return err
		}
		defer tx.Rollback()

		capturedBytes := 0
		for _, source := range s.sources {
			value, err := source.Export(ctx, tx)
			if err != nil {
				return err
			}
			capturedBytes += len(value)
			if capturedBytes > captureLimit {
				return errTooLarge
			}
			contents.Entries = append(contents.Entries, entry{PluginID: source.Owner, Table: document(source), Rows: []row{{ID: "owner", Value: value}}})
		}
		// Empty namespaces are significant: restore must clear stale target rows.
		for _, id := range slices.Sorted(maps.Keys(inventory.Owners)) {
			pkg := inventory.Owners[id]
			if !pkg.HasStorage {
				continue
			}

			e := entry{id, pkg.Version, storageTable, []row{}}
			err := e.captureRows(ctx, tx, s.app.Host.Snapshot, &capturedBytes)
			if err != nil {
				return err
			}
			contents.Packages = append(contents.Packages, backupPackage{id, pkg.Version, pkg.DependsOn})
			contents.Entries = append(contents.Entries, e)
		}
		if err := contents.captureReferences(ctx, tx, s.app.Host.Snapshot, &capturedBytes); err != nil {
			return err
		}
		return tx.Commit()
	}
	if err := s.app.Host.Plugins.WithPluginData(ctx, inventory.Revision, nil, read); err != nil {
		return nil, err
	}
	if err := s.validate(contents); err != nil {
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
func (a *archive) checkTarget(inventory registryapi.Inventory) ([]targetRequirement, error) {
	a.revision = inventory.Revision
	var requirements []targetRequirement
	var issue error
	for _, p := range a.Packages {
		target, ok := inventory.Owners[p.PluginID]
		if (p.PluginVersion == registryapi.LinkedStorageVersion || target.Version == registryapi.LinkedStorageVersion) && (!ok || p.PluginVersion != target.Version) {
			// Linked owners cannot be installed from a repository.
			return nil, errMismatch
		}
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
		if !target.HasStorage {
			return nil, errMismatch
		}
		if !maps.Equal(p.DependsOn, target.DependsOn) {
			return nil, errDependency
		}
		for _, id := range slices.Sorted(maps.Keys(p.DependsOn)) {
			if inventory.Owners[id].HasStorage && !a.includes(id) {
				return nil, errDependency
			}
			required := p.DependsOn[id]
			constraint, err := semver.NewConstraint(required)
			installed, bad := semver.StrictNewVersion(inventory.Owners[id].Version)
			if err != nil || bad != nil || !constraint.Check(installed) {
				if issue == nil {
					issue = errDependency
				}
				item := targetRequirement{id, required, inventory.Owners[id].Version}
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
func (s *Service) checkDatabase(ctx context.Context, tx *sql.Tx, a *archive) error {
	err := s.app.Host.Snapshot.CheckRestore(ctx, tx)
	for _, doc := range a.documents {
		if err != nil {
			break
		}
		err = doc.source.CheckRestore(ctx, tx)
	}
	switch err {
	case nil:
		return a.checkReferences(ctx, tx, s.app.Host.Snapshot)
	case sqliteapi.ErrTrigger:
		return errTrigger
	case sqliteapi.ErrForeignKey:
		return errRelationship
	default:
		return err
	}
}

func (s *Service) replace(ctx context.Context, a *archive) error {
	roots := make([]string, 0, len(a.Packages))
	for _, p := range a.Packages {
		roots = append(roots, p.PluginID)
	}
	return s.app.Host.Plugins.WithPluginData(ctx, a.revision, roots, func() error { return s.commitArchive(ctx, a) })
}

// Acquire all document locks in stable owner order before taking the SQLite
// connection. Each source publishes only after the common commit succeeds.
func (s *Service) commitArchive(ctx context.Context, a *archive) error {
	writes := make([]storeapi.WriteRestore, 0, len(a.documents))
	var commit func() error
	commit = func() error {
		if i := len(writes); i < len(a.documents) {
			doc := a.documents[i]
			return doc.source.WithRestore(ctx, doc.value, func(write storeapi.WriteRestore) error {
				writes = append(writes, write)
				return commit()
			})
		}
		tx, err := s.app.Host.DB.SQL().BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := s.checkDatabase(ctx, tx, a); err != nil {
			return err
		}
		for _, e := range a.Entries[len(a.documents):] {
			if err := s.app.Host.Snapshot.ReplaceStorage(ctx, tx, e.PluginID, e.Rows); err != nil {
				return err
			}
		}
		if err := a.restoreReferences(ctx, tx, s.app.Host.Snapshot); err != nil {
			return err
		}
		for _, write := range writes {
			if err := write(tx); err != nil {
				return err
			}
		}
		return tx.Commit()
	}
	return commit()
}
