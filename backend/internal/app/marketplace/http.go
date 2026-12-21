package marketplace

import (
	"net/http"
	"regexp"

	"github.com/0honus0/nexus-terminal/backend/internal/infra/httpserver/api"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/catalog"
	"github.com/google/uuid"
)

var hashPattern = regexp.MustCompile("^[0-9a-f]{64}$")

func (s *Service) cleanup() map[string]bool {
	return map[string]bool{"restartRequired": s.app.Host.Runtime.Pending()}
}

func (s *Service) publishCleanup() {
	s.app.State.Publish("marketplace.cleanup", s.cleanup())
}

func (s *Service) registerHTTP(routes httpapi.Routes) {
	s.registerRepositories(routes)
	manager := routes.Group("/manager")
	manager.GET("/cleanup", func(c httpapi.Request) { c.JSON(s.cleanup()) })
	manager.GET("/plugins", func(c httpapi.Request) { c.JSON(s.app.Host.Plugins.Installed()) })
	manager.GET("/plugins/{id}", s.installedPlugin)
	manager.GET("/plugins/{id}/runtime-impact", s.impact(false))
	manager.GET("/plugins/{id}/uninstall-plan", s.impact(true))
	manager.PATCH("/plugins/{id}", s.setEnabled)
	manager.GET("/operations", s.operationsList)
	manager.GET("/operations/{id}", s.operation)
	manager.POST("/install-plan", s.plan)
	manager.POST("/install", s.confirm)
	manager.POST("/uninstall", s.remove)
	manager.GET("/retained-data", s.data)
	manager.POST("/clear-data", s.clear)
	manager.GET("/install-attempts", s.installAttempts)
	manager.DELETE("/install-attempts/{id}", s.dismiss)
}

func invalid(c httpapi.Request) { c.Fail(400, "HTTP_INVALID_REQUEST") }

func (s *Service) installedPlugin(c httpapi.Request) {
	item, ok := s.app.Host.Plugins.Lookup(c.PathValue("id"))
	if !ok {
		c.Fail(404, "MARKETPLACE_PLUGIN_NOT_INSTALLED")
		return
	}
	if item.Issue != nil {
		code := issueCode(*item.Issue)
		item.Issue = &code
	}
	c.JSON(item)
}

func (s *Service) impact(uninstall bool) httpapi.Handler {
	return func(c httpapi.Request) {
		item, ok := s.app.Host.Plugins.Impact(c.PathValue("id"))
		if !ok {
			c.Fail(404, "MARKETPLACE_PLUGIN_NOT_INSTALLED")
			return
		}
		if !uninstall {
			item.Required = nil
		}
		c.JSON(item)
	}
}

func (s *Service) operationsList(c httpapi.Request) {
	c.JSON(map[string]any{"items": s.list()})
}

func (s *Service) operation(c httpapi.Request) {
	id := c.PathValue("id")
	if len(id) != 36 || uuid.Validate(id) != nil {
		invalid(c)
		return
	}
	for _, op := range s.list() {
		if op.ID == id {
			c.JSON(op)
			return
		}
	}
	c.Fail(404, "MARKETPLACE_PLUGIN_OPERATION_NOT_FOUND")
}

type installPreview struct {
	Options []catalog.ServiceOption `json:"options,omitempty"`
	catalog.Plan
	Revision string `json:"revision"`
}

func (s *Service) plan(c httpapi.Request) {
	var input struct {
		catalog.Source
		Retry             bool     `json:"retry"`
		OptionalServices  []string `json:"optionalServices"`
		RecommendOptional bool     `json:"recommendOptional"`
	}
	if !c.Decode(&input) {
		return
	}
	target := input.Source
	if !catalog.ValidSource(target) || input.RecommendOptional && (input.Retry || input.OptionalServices != nil) || !validSelection(input.OptionalServices) {
		invalid(c)
		return
	}
	current := s.app.Host.Plugins.Baseline()
	if input.Retry {
		ok, err := s.retryable(c.Context(), target, current)
		if err != nil {
			c.Fail(500, "HTTP_INTERNAL_ERROR")
			return
		}
		if !ok {
			c.Fail(http.StatusConflict, changed)
			return
		}
	}
	index, err := s.catalogIndex(c.Context())
	if err != nil {
		c.Fail(500, "HTTP_INTERNAL_ERROR")
		return
	}
	plan, options, err := index.Preview(c.Context(), target, current, input.OptionalServices, input.RecommendOptional)
	translateIssues(&plan)
	for _, option := range options {
		if option.Issue != nil {
			translateIssue(option.Issue)
		}
	}
	if err != nil {
		c.Fail(500, "HTTP_INTERNAL_ERROR")
		return
	}
	// The worker verifies the preview digest before download and again before commit.
	c.JSON(installPreview{Plan: plan, Options: options, Revision: catalog.Revision(plan)})
}

func (s *Service) submit(c httpapi.Request, mutation change, observation string) {
	if !catalog.ValidName(mutation.PluginID) || observation != "" && (len(observation) != 36 || uuid.Validate(observation) != nil) {
		invalid(c)
		return
	}
	op, status, code := s.enqueue(mutation, observation)
	if code != "" {
		c.Fail(status, code)
		return
	}
	c.JSONStatus(status, op)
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

func (s *Service) confirm(c httpapi.Request) {
	var in struct {
		Target           catalog.Source `json:"target"`
		OptionalServices []string       `json:"optionalServices"`
		Revision         string         `json:"revision"`
		Observation      string         `json:"observationId"`
	}
	if !c.Decode(&in) {
		return
	}
	target := in.Target
	if !catalog.ValidSource(target) || !validSelection(in.OptionalServices) || !hashPattern.MatchString(in.Revision) {
		invalid(c)
		return
	}
	s.submit(c, change{Action: "install", PluginID: target.PluginID, Target: &target, Revision: in.Revision, OptionalServices: in.OptionalServices}, in.Observation)
}

func (s *Service) setEnabled(c httpapi.Request) {
	var in struct {
		Enabled     *bool  `json:"enabled"`
		Impact      string `json:"impactRevision"`
		Observation string `json:"observationId"`
	}
	if !c.Decode(&in) {
		return
	}
	if in.Enabled == nil || *in.Enabled && in.Impact != "" || !*in.Enabled && !hashPattern.MatchString(in.Impact) {
		invalid(c)
		return
	}
	id := c.PathValue("id")
	if _, ok := s.app.Host.Plugins.Lookup(id); !ok {
		c.Fail(404, "MARKETPLACE_PLUGIN_NOT_INSTALLED")
		return
	}
	s.submit(c, change{Action: "set-enabled", PluginID: id, Enabled: in.Enabled, ImpactRevision: in.Impact}, in.Observation)
}

func (s *Service) remove(c httpapi.Request) {
	var in struct {
		ID          string `json:"pluginId"`
		Revision    string `json:"revision"`
		Data        string `json:"data"`
		Observation string `json:"observationId"`
	}
	if !c.Decode(&in) {
		return
	}
	if !hashPattern.MatchString(in.Revision) || (in.Data != "keep" && in.Data != "clear") {
		invalid(c)
		return
	}
	s.submit(c, change{Action: "uninstall", PluginID: in.ID, Revision: in.Revision, Data: in.Data}, in.Observation)
}

func (s *Service) clear(c httpapi.Request) {
	var in struct {
		ID          string `json:"pluginId"`
		Observation string `json:"observationId"`
	}
	if !c.Decode(&in) {
		return
	}
	s.submit(c, change{Action: "clear-data", PluginID: in.ID}, in.Observation)
}

func (s *Service) data(c httpapi.Request) {
	items, err := s.retained(c.Context())
	if err != nil {
		c.Fail(500, "HTTP_INTERNAL_ERROR")
		return
	}
	c.JSON(map[string]any{"items": items})
}

func (s *Service) installAttempts(c httpapi.Request) {
	items, err := s.attempts(c.Context())
	if err != nil {
		c.Fail(500, "HTTP_INTERNAL_ERROR")
		return
	}
	c.JSON(map[string]any{"items": items})
}

func (s *Service) dismiss(c httpapi.Request) {
	id := c.PathValue("id")
	if !catalog.ValidName(id) {
		invalid(c)
		return
	}
	if err := s.dismissAttempt(c.Context(), id); err != nil {
		c.Fail(500, "HTTP_INTERNAL_ERROR")
		return
	}
	c.NoContent()
}
