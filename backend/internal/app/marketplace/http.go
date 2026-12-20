package marketplace

import (
	"maps"
	"net/http"
	"regexp"
	"slices"

	"github.com/0honus0/nexus-terminal/backend/internal/platform/web"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/catalog"
	"github.com/google/uuid"
)

const base = repositoryBase + "/manager"

var hashPattern = regexp.MustCompile("^[0-9a-f]{64}$")

func (s *Service) cleanup() map[string]bool {
	return map[string]bool{"restartRequired": s.Backends.Pending()}
}

func (s *Service) PublishCleanup() {
	s.Publish(PluginID, "marketplace.cleanup", s.cleanup())
}

func (s *Service) Register(mux *http.ServeMux) {
	s.registerRepositories(mux)
	mux.HandleFunc("GET "+base+"/cleanup", func(w http.ResponseWriter, r *http.Request) { web.JSON(w, s.cleanup()) })
	mux.HandleFunc("GET "+base+"/plugins", s.plugins)
	mux.HandleFunc("GET "+base+"/plugins/{id}", s.get)
	mux.HandleFunc("GET "+base+"/plugins/{id}/runtime-impact", s.get)
	mux.HandleFunc("GET "+base+"/plugins/{id}/uninstall-plan", s.get)
	mux.HandleFunc("PATCH "+base+"/plugins/{id}", s.setEnabled)
	mux.HandleFunc("GET "+base+"/operations", s.operationsList)
	mux.HandleFunc("GET "+base+"/operations/{id}", s.operation)
	mux.HandleFunc("POST "+base+"/install-plan", s.plan)
	mux.HandleFunc("POST "+base+"/install", s.confirm)
	mux.HandleFunc("POST "+base+"/uninstall", s.remove)
	mux.HandleFunc("GET "+base+"/retained-data", s.data)
	mux.HandleFunc("POST "+base+"/clear-data", s.clear)
	mux.HandleFunc("GET "+base+"/install-attempts", s.installAttempts)
	mux.HandleFunc("DELETE "+base+"/install-attempts/{id}", s.dismiss)
}

func invalid(w http.ResponseWriter) {
	web.Fail(w, 400, "HTTP_INVALID_REQUEST")
}

func (s *Service) plugins(w http.ResponseWriter, r *http.Request) {
	current := s.snapshot()
	items := make([]pluginView, 0, len(current))
	for _, id := range slices.Sorted(maps.Keys(current)) {
		items = append(items, current[id].view())
	}
	web.JSON(w, map[string]any{"items": items})
}

func (s *Service) get(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	current := s.snapshot()
	p, ok := current[id]
	if !ok {
		web.Fail(w, 404, "MARKETPLACE_PLUGIN_NOT_INSTALLED")
		return
	}
	switch r.Pattern {
	case "GET " + base + "/plugins/{id}":
		web.JSON(w, p.view())
	case "GET " + base + "/plugins/{id}/runtime-impact":
		result := current.impact(id)
		result.Required = nil
		web.JSON(w, result)
	default:
		web.JSON(w, current.impact(id))
	}
}

func (s *Service) operationsList(w http.ResponseWriter, r *http.Request) {
	web.JSON(w, map[string]any{"items": s.list()})
}

func (s *Service) operation(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if len(id) != 36 || uuid.Validate(id) != nil {
		invalid(w)
		return
	}
	for _, op := range s.list() {
		if op.ID == id {
			web.JSON(w, op)
			return
		}
	}
	web.Fail(w, 404, "MARKETPLACE_PLUGIN_OPERATION_NOT_FOUND")
}

type installPreview struct {
	Options []catalog.ServiceOption `json:"options,omitempty"`
	catalog.Plan
	Revision string `json:"revision"`
}

func (s *Service) plan(w http.ResponseWriter, r *http.Request) {
	var input struct {
		catalog.Source
		Retry             bool     `json:"retry"`
		OptionalServices  []string `json:"optionalServices"`
		RecommendOptional bool     `json:"recommendOptional"`
	}
	if !web.Decode(w, r, &input) {
		return
	}
	target := input.Source
	if !catalog.ValidSource(target) || input.RecommendOptional && (input.Retry || input.OptionalServices != nil) || !validSelection(input.OptionalServices) {
		invalid(w)
		return
	}
	current := s.snapshot()
	if input.Retry {
		ok, err := s.retryable(r.Context(), target, current)
		if err != nil {
			web.Fail(w, 500, "HTTP_INTERNAL_ERROR")
			return
		}
		if !ok {
			web.Fail(w, http.StatusConflict, changed)
			return
		}
	}
	index, err := s.catalogIndex(r.Context())
	if err != nil {
		web.Fail(w, 500, "HTTP_INTERNAL_ERROR")
		return
	}
	plan, options, err := index.Preview(r.Context(), target, current.baseline(), input.OptionalServices, input.RecommendOptional)
	translateIssues(&plan)
	for _, option := range options {
		if option.Issue != nil {
			translateIssue(option.Issue)
		}
	}
	if err != nil {
		web.Fail(w, 500, "HTTP_INTERNAL_ERROR")
		return
	}
	// The worker verifies the preview digest before download and again before commit.
	web.JSON(w, installPreview{Plan: plan, Options: options, Revision: revision(plan)})
}

func (s *Service) submit(w http.ResponseWriter, c change, observation string) {
	if !catalog.ValidName(c.PluginID) || observation != "" && (len(observation) != 36 || uuid.Validate(observation) != nil) {
		invalid(w)
		return
	}
	op, status, code := s.enqueue(c, observation)
	if code != "" {
		web.Fail(w, status, code)
		return
	}
	web.JSONStatus(w, status, op)
}

func validSelection(ids []string) bool {
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if !catalog.ValidName(id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

func (s *Service) confirm(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Target           catalog.Source `json:"target"`
		OptionalServices []string       `json:"optionalServices"`
		Revision         string         `json:"revision"`
		Observation      string         `json:"observationId"`
	}
	if !web.Decode(w, r, &in) {
		return
	}
	target := in.Target
	if !catalog.ValidSource(target) || !validSelection(in.OptionalServices) || !hashPattern.MatchString(in.Revision) {
		invalid(w)
		return
	}
	s.submit(w, change{Action: "install", PluginID: target.PluginID, Target: &target, Revision: in.Revision, OptionalServices: in.OptionalServices}, in.Observation)
}

func (s *Service) setEnabled(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Enabled     *bool  `json:"enabled"`
		Impact      string `json:"impactRevision"`
		Observation string `json:"observationId"`
	}
	if !web.Decode(w, r, &in) {
		return
	}
	if in.Enabled == nil || *in.Enabled && in.Impact != "" || !*in.Enabled && !hashPattern.MatchString(in.Impact) {
		invalid(w)
		return
	}
	id := r.PathValue("id")
	if _, ok := s.snapshot()[id]; !ok {
		web.Fail(w, 404, "MARKETPLACE_PLUGIN_NOT_INSTALLED")
		return
	}
	s.submit(w, change{Action: "set-enabled", PluginID: id, Enabled: in.Enabled, ImpactRevision: in.Impact}, in.Observation)
}

func (s *Service) remove(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID          string `json:"pluginId"`
		Revision    string `json:"revision"`
		Data        string `json:"data"`
		Observation string `json:"observationId"`
	}
	if !web.Decode(w, r, &in) {
		return
	}
	if !hashPattern.MatchString(in.Revision) || (in.Data != "keep" && in.Data != "clear") {
		invalid(w)
		return
	}
	s.submit(w, change{Action: "uninstall", PluginID: in.ID, Revision: in.Revision, Data: in.Data}, in.Observation)
}

func (s *Service) clear(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID          string `json:"pluginId"`
		Observation string `json:"observationId"`
	}
	if !web.Decode(w, r, &in) {
		return
	}
	s.submit(w, change{Action: "clear-data", PluginID: in.ID}, in.Observation)
}

func (s *Service) data(w http.ResponseWriter, r *http.Request) {
	items, err := s.retained(r.Context())
	if err != nil {
		web.Fail(w, 500, "HTTP_INTERNAL_ERROR")
		return
	}
	web.JSON(w, map[string]any{"items": items})
}

func (s *Service) installAttempts(w http.ResponseWriter, r *http.Request) {
	items, err := s.attempts(r.Context())
	if err != nil {
		web.Fail(w, 500, "HTTP_INTERNAL_ERROR")
		return
	}
	web.JSON(w, map[string]any{"items": items})
}

func (s *Service) dismiss(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !catalog.ValidName(id) {
		invalid(w)
		return
	}
	if _, err := s.DB.ExecContext(r.Context(), "DELETE FROM market_attempts WHERE plugin_id=? AND state!='installing'", id); err != nil {
		web.Fail(w, 500, "HTTP_INTERNAL_ERROR")
		return
	}
	w.WriteHeader(204)
}
