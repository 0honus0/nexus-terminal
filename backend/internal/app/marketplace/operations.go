package marketplace

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/0honus0/nexus-terminal/backend/internal/plugin/catalog"
	"github.com/google/uuid"
)

const (
	changed = "MARKETPLACE_INSTALL_PLAN_CHANGED"
	failed  = "MARKETPLACE_OPERATION_FAILED"
)

type change struct {
	OptionalServices []string        `json:"optionalServices,omitempty"`
	Action           string          `json:"action"`
	PluginID         string          `json:"pluginId"`
	Enabled          *bool           `json:"enabled,omitempty"`
	Data             string          `json:"data,omitempty"`
	Target           *catalog.Source `json:"target,omitempty"`
	Revision         string          `json:"revision,omitempty"`
	ImpactRevision   string          `json:"impactRevision,omitempty"`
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
			if catalog.Revision(c) != catalog.Revision(op.Change) {
				return operation{}, 409, "MARKETPLACE_OPERATION_CONFLICT"
			}
			return op, 202, ""
		}
	}
	op := operation{ID: uuid.NewString(), ObservationID: observation, Change: c, State: "queued", CreatedAt: time.Now().UTC()}
	select {
	case s.queue <- op:
		s.operations = append(s.operations, op)
		s.app.State.Publish("marketplace.operations", slices.Clone(s.operations))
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
		s.app.State.Publish("marketplace.operations", slices.Clone(s.operations))
		return
	}
}

func (s *Service) run() {
	// Closing the queue seals admission. Only downloads can be abandoned.
	for op := range s.queue {
		ctx := context.Background()
		if op.Change.Action == "install" {
			ctx = s.downloads
		}
		op.State = "running"
		s.update(op)
		op.Error = s.apply(ctx, &op)
		if op.Error == "" {
			op.State = "succeeded"
		} else {
			op.State = "failed"
			s.app.Log.Warn(op.Error, "pluginId", op.Change.PluginID)
		}
		now := time.Now().UTC()
		op.FinishedAt = &now
		s.update(op)
	}
}

func (s *Service) apply(ctx context.Context, op *operation) string {
	c := op.Change
	var issue string
	switch c.Action {
	case "install":
		return s.install(ctx, op)
	case "set-enabled":
		issue = s.app.Host.Plugins.SetEnabled(ctx, c.PluginID, *c.Enabled, c.ImpactRevision)
	case "uninstall":
		issue = s.app.Host.Plugins.Uninstall(ctx, c.PluginID, c.Revision, c.Data == "keep")
	case "clear-data":
		issue = s.app.Host.Plugins.ClearData(ctx, c.PluginID)
	default:
		return failed
	}
	op.Committed = issue == ""
	return issueCode(issue)
}

// Presentation codes are part of the market protocol only.
func issueCode(code string) string {
	switch code {
	case "":
		return ""
	case "PLUGIN_DATA_REFERENCED", "PLUGIN_DATA_CLEAR_FAILED", "PLUGIN_REQUIRED", "PLUGIN_FETCH_FAILED":
		return "MARKETPLACE_" + code
	default:
		return "MARKETPLACE_" + strings.TrimPrefix(code, "PLUGIN_")
	}
}

func (s *Service) progress(op *operation, phase, id string) {
	op.Step = &step{Phase: phase, PluginID: id}
	s.update(*op)
}
