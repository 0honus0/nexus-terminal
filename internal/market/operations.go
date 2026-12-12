package market

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"time"

	"github.com/0honus0/nexus-terminal/internal/catalog"
	"github.com/google/uuid"
)

const (
	changed = "MARKETPLACE_INSTALL_PLAN_CHANGED"
	failed  = "MARKETPLACE_OPERATION_FAILED"
)

type change struct {
	Action         string          `json:"action"`
	PluginID       string          `json:"pluginId"`
	Enabled        *bool           `json:"enabled,omitempty"`
	Data           string          `json:"data,omitempty"`
	Target         *catalog.Source `json:"target,omitempty"`
	Revision       string          `json:"revision,omitempty"`
	ImpactRevision string          `json:"impactRevision,omitempty"`
}

type operation struct {
	ID            string     `json:"id"`
	ObservationID string     `json:"observationId,omitempty"`
	Change        change     `json:"change"`
	State         string     `json:"state"`
	CreatedAt     time.Time  `json:"createdAt"`
	FinishedAt    *time.Time `json:"finishedAt,omitempty"`
	Committed     bool       `json:"committed"`
	Completed     []string   `json:"completedPackages,omitempty"`
	Step          *step      `json:"step,omitempty"`
	Error         string     `json:"error,omitempty"`
}

type step struct {
	Phase    string `json:"phase"`
	PluginID string `json:"pluginId"`
}

func (s *Service) list() []operation {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.operations)
}

// A bounded FIFO belongs to the host. The observation ID deduplicates replays
// after a lost response, including while the original download is in flight.
func (s *Service) enqueue(c change, observation string) (operation, int, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancel == nil {
		return operation{}, 503, "HTTP_ROUTE_CLOSED"
	}
	if observation != "" {
		for _, op := range s.operations {
			if op.ObservationID != observation {
				continue
			}
			if revision(c) != revision(op.Change) {
				return operation{}, 409, "MARKETPLACE_OPERATION_CONFLICT"
			}
			return op, 202, ""
		}
	}
	op := operation{ID: uuid.NewString(), ObservationID: observation, Change: c, State: "queued", CreatedAt: time.Now().UTC()}
	select {
	case s.queue <- op:
		s.operations = append(s.operations, op)
		s.Publish(PluginID, "marketplace.operations", slices.Clone(s.operations))
		return op, 202, ""
	default:
		return operation{}, 503, failed
	}
}

func (s *Service) update(op operation) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, item := range s.operations {
		if item.ID != op.ID {
			continue
		}
		s.operations[i] = op
		if op.FinishedAt != nil && i >= 100 {
			s.operations = slices.Delete(s.operations, 0, i-99)
		}
		if s.cancel != nil {
			s.Publish(PluginID, "marketplace.operations", slices.Clone(s.operations))
		}
		return
	}
}

func (s *Service) run(ctx context.Context) {
	defer s.worker.Done()
	for op := range s.queue {
		if ctx.Err() != nil {
			return
		}
		op.State = "running"
		s.update(op)
		select {
		case s.changes <- struct{}{}:
			op.Error = s.apply(ctx, &op)
			<-s.changes
		case <-ctx.Done():
			return
		}
		if ctx.Err() != nil {
			return
		}
		if op.Error == "" {
			op.State = "succeeded"
		} else {
			op.State = "failed"
			slog.Warn(op.Error, "pluginId", op.Change.PluginID)
		}
		now := time.Now().UTC()
		op.FinishedAt = &now
		s.update(op)
	}
}

func (s *Service) apply(ctx context.Context, op *operation) string {
	c := op.Change
	id := c.PluginID
	current := s.snapshot()
	p, exists := current[id]
	switch c.Action {
	case "install":
		return s.install(ctx, op, current)
	case "clear-data":
		if exists {
			return "MARKETPLACE_RUNTIME_CONFLICT"
		}
		if err := s.clearData(ctx, id); err != nil {
			if errors.Is(err, errReferenced) {
				return errReferenced.Error()
			}
			return "MARKETPLACE_PLUGIN_DATA_CLEAR_FAILED"
		}
		op.Committed = true
		return ""
	}
	if !exists {
		return changed
	}
	next := maps.Clone(current)
	switch c.Action {
	case "reload":
		if !p.enabled {
			return "MARKETPLACE_PLUGIN_DISABLED"
		}
		if c.ImpactRevision != current.impact(id).Revision {
			return changed
		}
	case "set-enabled":
		if !*c.Enabled && c.ImpactRevision != current.impact(id).Revision {
			return changed
		}
		// 重复提交相同的启用意图不应像重载一样重新映射动态库。
		if p.enabled == *c.Enabled && p.issue == "" {
			op.Committed = true
			return ""
		}
		p.enabled = *c.Enabled
		next[id] = p
	case "uninstall":
		if c.Revision != current.impact(id).Revision {
			return changed
		}
		if p.pkg.Nexus.Mandatory {
			return "MARKETPLACE_PLUGIN_REQUIRED"
		}
		delete(next, id)
	default:
		return failed
	}

	var batch activations
	defer batch.discard()
	if issue := s.prepare(ctx, current, next, []string{id}, &batch); issue != "" {
		return issue
	}
	s.pause(current, &batch)
	if ctx.Err() != nil {
		return failed
	}
	switch c.Action {
	case "set-enabled":
		if _, err := s.DB.ExecContext(ctx, "UPDATE market_installed SET enabled=? WHERE plugin_id=?", p.enabled, id); err != nil {
			return failed
		}
	case "uninstall":
		if err := s.uninstall(ctx, p, c.Data == "keep"); err != nil {
			if errors.Is(err, errReferenced) {
				return errReferenced.Error()
			}
			return failed
		}
	}
	op.Committed = true
	s.activate(ctx, next, &batch)
	if c.Action == "uninstall" {
		s.removeAsset(p.key)
	}
	return ""
}

func (s *Service) progress(op *operation, phase, id string) {
	op.Step = &step{Phase: phase, PluginID: id}
	s.update(*op)
}

func (s *Service) install(ctx context.Context, op *operation, current registry) string {
	target := *op.Change.Target
	s.progress(op, "validate", target.PluginID)
	baseline := current.baseline()
	plan, err := s.Catalog.Plan(ctx, target, baseline)
	if err != nil {
		return failed
	}
	if len(plan.Blockers) != 0 || len(plan.Steps) == 0 || revision(plan) != op.Change.Revision {
		return changed
	}
	if _, err = s.DB.ExecContext(ctx, `INSERT OR REPLACE INTO market_attempts(plugin_id,version,repository_id,state) VALUES(?,?,?,'installing')`,
		target.PluginID, target.Version, target.RepositoryID); err != nil {
		return failed
	}

	prepared := []string{}
	defer func() {
		if op.Committed {
			return
		}
		for _, key := range prepared {
			s.removeAsset(key)
		}
		if ctx.Err() == nil {
			if _, err := s.DB.ExecContext(ctx, "UPDATE market_attempts SET state='failed' WHERE plugin_id=?", target.PluginID); err != nil {
				slog.Warn("MARKETPLACE_OPERATION_FAILED", "pluginId", target.PluginID)
			}
		}
	}()

	next := maps.Clone(current)
	for _, st := range plan.Steps {
		id := st.Package.Name
		old, exists := current[id]
		if !st.Package.Supported() {
			return "MARKETPLACE_PACKAGE_INVALID"
		}
		if st.Action == "reuse" {
			if !exists {
				return changed
			}
			old.enabled = st.Enabled
			next[id] = old
			continue
		}
		if st.Distribution == nil || !catalog.ValidSource(st.Source) || (exists && old.source.RepositoryID != st.Source.RepositoryID) {
			return changed
		}
		s.progress(op, "download", id)
		key, err := s.Assets.Prepare(ctx, st.Package, *st.Distribution)
		if err != nil {
			return assetIssue(err, "MARKETPLACE_PLUGIN_FETCH_FAILED")
		}
		prepared = append(prepared, key)
		next[id] = plugin{pkg: st.Package, source: st.Source, key: key, enabled: st.Enabled}
	}
	var batch activations
	defer batch.discard()
	var roots []string
	for _, st := range plan.Steps {
		id := st.Package.Name
		if st.Action != "reuse" || current[id].enabled != next[id].enabled || !current[id].running() {
			roots = append(roots, id)
		}
	}
	if issue := s.prepare(ctx, current, next, roots, &batch); issue != "" {
		return issue
	}
	// A repository refresh or removal during transfer invalidates its old preview.
	s.progress(op, "register", target.PluginID)
	s.pause(current, &batch)
	errChanged := errors.New(changed)
	err = s.Catalog.Confirm(ctx, target, baseline, func(latest catalog.Plan) error {
		if revision(latest) != op.Change.Revision {
			return errChanged
		}
		return s.commitInstall(ctx, latest, next)
	})
	if errors.Is(err, errChanged) {
		return changed
	}
	if err != nil {
		return failed
	}
	op.Committed = true
	for _, st := range plan.Steps {
		op.Completed = append(op.Completed, st.Package.Name)
	}
	s.progress(op, "activate", target.PluginID)
	s.activate(ctx, next, &batch)
	for _, id := range op.Completed {
		if old, exists := current[id]; exists && old.key != next[id].key {
			s.removeAsset(old.key)
		}
	}
	return ""
}
