package marketplace

import (
	"context"
	"maps"
	"net/http"
	"slices"

	"github.com/0honus0/nexus-terminal/backend/internal/platform/auth"
	"github.com/0honus0/nexus-terminal/backend/internal/platform/web"
)

func (p plugin) frontend() frontend {
	f := frontend{
		ID: p.pkg.Name, Version: p.pkg.Version, HasBackend: p.pkg.Native(),
		DependsOn: p.dependencies(), OptionalServices: p.pkg.Nexus.OptionalServices,
	}
	if p.entryURL != "" {
		f.EntryURL = &p.entryURL
	}
	return f
}

func (p plugin) authProvider() bool {
	return p.running() && p.pkg.Nexus.Login != nil && p.login != nil && p.entryURL != ""
}

// Resolve contributions against one immutable snapshot. Conflicting IDs
// cannot be routed unambiguously on a redirect, so withdraw both.
func (installed registry) logins() []auth.Login {
	allowed := map[string]bool{}
	order, _ := installed.order()
	for _, id := range order {
		p := installed[id]
		allowed[id] = p.running() && (p.entryURL == "" || p.pkg.Nexus.Prelogin)
		allowed[id] = allowed[id] && allPublic(p, allowed)
	}
	counts := map[string]int{}
	for _, p := range installed {
		if p.authProvider() {
			counts[p.pkg.Nexus.Login.ID]++
		}
	}
	var methods []auth.Login
	for _, id := range slices.Sorted(maps.Keys(installed)) {
		p := installed[id]
		if !p.authProvider() || counts[p.pkg.Nexus.Login.ID] != 1 {
			continue
		}
		if !allPublic(p, allowed) {
			continue
		}
		methods = append(methods, auth.Login{PluginID: id, Revision: p.entryRevision, LoginSpec: *p.pkg.Nexus.Login, Provider: p.login})
	}
	return methods
}

func allPublic(p plugin, allowed map[string]bool) bool {
	for dep := range p.dependencies() {
		if !allowed[dep] {
			return false
		}
	}
	return true
}

// The graph changes only on activation, not on each login or asset request.
func (s *Service) LoginMethods() []auth.Login {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.logins)
}

// Only reachable, opted-in frontend modules are public. Backend-only
// dependencies contribute identity and readiness, never an asset URL.
func (installed registry) publicEntries(methods []auth.Login) map[string]string {
	entries := map[string]string{}
	var add func(string)
	add = func(id string) {
		if _, seen := entries[id]; seen {
			return
		}
		entries[id] = installed[id].entryRevision
		for dep := range installed[id].dependencies() {
			add(dep)
		}
	}
	for _, m := range methods {
		if installed[m.PluginID].authReady {
			add(m.PluginID)
		}
	}
	return entries
}

// Never hold the registry lock across an RPC. A later configuration change
// or package replacement discards the whole earlier result.
func (s *Service) RefreshAuth(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	s.mu.Lock()
	s.authRevision++
	revision := s.authRevision
	current, methods := s.installed, s.logins
	s.mu.Unlock()
	if current == nil {
		return
	}
	next := maps.Clone(current)
	for id, p := range current {
		if p.authReady {
			p.authReady = false
			next[id] = p
		}
	}
	for _, m := range methods {
		p := next[m.PluginID]
		p.authReady = s.AuthReady != nil && s.AuthReady(ctx, m.Provider)
		next[m.PluginID] = p
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if revision != s.authRevision || ctx.Err() != nil {
		return
	}
	s.installed = next
	s.public = next.publicEntries(s.logins)
	s.publishRegistry(next)
}

type preloginBackend struct {
	Runtime   string    `json:"runtime"`
	Readiness readiness `json:"readiness"`
}

type preloginEntry struct {
	frontend
	Backend *preloginBackend `json:"backend"`
}

const frontendBase = "/api/marketplace/frontends/"

func (s *Service) RegisterPublic(mux *http.ServeMux, authenticated func(*http.Request) bool) {
	mux.HandleFunc("GET "+frontendBase+"prelogin", s.prelogin)
	mux.HandleFunc("GET "+frontendBase+"{pluginID}/{revision}/{asset...}", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		revision := s.public[r.PathValue("pluginID")]
		s.mu.Unlock()
		// A package replacement can activate new assets before the registry swap.
		if (revision == "" || revision != r.PathValue("revision")) && !authenticated(r) {
			web.Fail(w, 401, "AUTH_REQUIRED")
			return
		}
		if !s.Assets.ServeFrontend(w, r) {
			web.Fail(w, 404, "MARKETPLACE_FRONTEND_NOT_FOUND")
		}
	})
}

func (s *Service) prelogin(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	installed, public := s.installed, s.public
	s.mu.Unlock()
	items := []preloginEntry{}
	for _, id := range slices.Sorted(maps.Keys(public)) {
		p := installed[id]
		entry := preloginEntry{frontend: p.frontend()}
		if info := p.runtime(); info != nil {
			entry.Backend = &preloginBackend{Runtime: info.Runtime, Readiness: info.Readiness}
		}
		items = append(items, entry)
	}
	w.Header().Set("Cache-Control", "no-store")
	web.JSON(w, map[string]any{"items": items})
}
