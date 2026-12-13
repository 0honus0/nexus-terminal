package marketplace

import (
	"context"
	"maps"
	"net/http"
	"slices"

	"github.com/0honus0/nexus-terminal/internal/platform/web"
)

func (p plugin) frontend() frontend {
	f := frontend{ID: p.pkg.Name, Version: p.pkg.Version, DependsOn: p.dependencies(), HasBackend: p.pkg.Native()}
	if p.entryURL != "" {
		f.EntryURL = &p.entryURL
	}
	return f
}

func (p plugin) authProvider() bool {
	return p.running() && p.pkg.Nexus.AuthMethods && p.pkg.Native() && p.entryURL != ""
}

// AuthActive checks registration. The provider decides whether a login method
// is configured, independently of its availability for authenticated setup.
func (s *Service) AuthActive(id string) bool {
	return s.snapshot()[id].authProvider()
}

func (s *Service) AuthPlugins() []string {
	providers := []string{}
	for id, p := range s.snapshot() {
		if p.authProvider() {
			providers = append(providers, id)
		}
	}
	slices.Sort(providers)
	return providers
}

// Never hold the registry lock across an RPC. A later configuration change
// or package replacement discards the whole earlier result.
func (s *Service) RefreshAuth(ctx context.Context) {
	s.mu.Lock()
	s.authRevision++
	revision := s.authRevision
	current := s.installed
	s.mu.Unlock()
	if current == nil {
		return
	}
	next := maps.Clone(current)
	for id, p := range current {
		if p.authProvider() {
			p.authReady = s.AuthReady != nil && s.AuthReady(ctx, id)
			next[id] = p
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if revision != s.authRevision {
		return
	}
	s.installed = next
	s.publishRegistry(next)
}

type preloginBackend struct {
	Runtime   string    `json:"runtime"`
	Readiness readiness `json:"readiness"`
}

type preloginEntry struct {
	frontend
	Backend preloginBackend `json:"backend"`
}

func (s *Service) RegisterPublic(mux *http.ServeMux, authenticated func(*http.Request) bool) {
	mux.HandleFunc("GET /api/marketplace/frontends/prelogin", s.prelogin)
	mux.HandleFunc("GET /api/marketplace/frontends/{pluginID}/{revision}/{asset...}", func(w http.ResponseWriter, r *http.Request) {
		p := s.snapshot()[r.PathValue("pluginID")]
		if !(p.authProvider() && p.authReady) && !authenticated(r) {
			web.Fail(w, 401, "AUTH_REQUIRED")
			return
		}
		s.Assets.ServeHTTP(w, r)
	})
}

func (s *Service) prelogin(w http.ResponseWriter, r *http.Request) {
	installed := s.snapshot()
	items := []preloginEntry{}
	for _, id := range slices.Sorted(maps.Keys(installed)) {
		p := installed[id]
		if p.authProvider() && p.authReady {
			info := p.runtime()
			items = append(items, preloginEntry{frontend: p.frontend(), Backend: preloginBackend{Runtime: info.Runtime, Readiness: info.Readiness}})
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	web.JSON(w, map[string]any{"items": items})
}
