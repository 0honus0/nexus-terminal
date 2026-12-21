package registry

import (
	"context"
	"maps"
	"slices"

	"github.com/0honus0/nexus-terminal/backend/internal/plugin/registry/api"
	"github.com/0honus0/nexus-terminal/backend/internal/system/auth/login"
)

func (p plugin) frontend() registryapi.Frontend {
	f := registryapi.Frontend{
		ID: p.pkg.Name, Version: p.pkg.Version, HasBackend: p.pkg.Native(),
		DependsOn: maps.Clone(p.dependencies()), OptionalServices: maps.Clone(p.pkg.Nexus.OptionalServices),
	}
	if p.entryURL != "" {
		f.EntryURL = &p.entryURL
	}
	return f
}

// Only the registry knows which dependencies may be loaded anonymously.
func (installed registry) logins() []login.Method {
	allowed := map[string]bool{}
	order, _ := installed.order()
	for _, id := range order {
		p := installed[id]
		allowed[id] = p.running() && (p.entryURL == "" || p.pkg.Nexus.Prelogin)
		allowed[id] = allowed[id] && allPublic(p, allowed)
	}
	var candidates []login.Candidate
	for _, id := range slices.Sorted(maps.Keys(installed)) {
		p := installed[id]
		if !p.running() || p.pkg.Nexus.Login == nil || p.login == nil || p.entryURL == "" {
			continue
		}
		candidates = append(candidates, login.Candidate{
			Method:             login.Method{PluginID: id, Revision: p.entryRevision, Spec: *p.pkg.Nexus.Login, Provider: p.login},
			PublicDependencies: allPublic(p, allowed),
		})
	}
	return login.Resolve(candidates)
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
func (s *Service) loginMethods() []login.Method {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.logins)
}

// Only reachable, opted-in frontend modules are public. Backend-only
// dependencies contribute identity and readiness, never an asset URL.
func (installed registry) publicEntries(methods []login.Method) map[string]string {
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
func (s *Service) ReadinessChanged(ctx context.Context) {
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
		p.authReady = s.app.Auth.ProviderReady(ctx, m.Provider)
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

func (s *Service) PublicRevision(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.public[id]
}

func (s *Service) Prelogin() []registryapi.PreloginEntry {
	s.mu.Lock()
	installed, public := s.installed, s.public
	s.mu.Unlock()
	items := []registryapi.PreloginEntry{}
	for _, id := range slices.Sorted(maps.Keys(public)) {
		p := installed[id]
		entry := registryapi.PreloginEntry{Frontend: p.frontend()}
		if info := p.runtime(); info != nil {
			entry.Backend = &registryapi.PreloginBackend{Runtime: info.Runtime, Readiness: info.Readiness}
		}
		items = append(items, entry)
	}
	return items
}
