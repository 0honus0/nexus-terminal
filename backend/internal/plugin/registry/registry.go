package registry

import (
	"maps"
	"slices"

	"github.com/0honus0/nexus-terminal/backend/internal/plugin/catalog"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/registry/api"
	"github.com/0honus0/nexus-terminal/backend/internal/system/auth/login"
)

type registry map[string]plugin

type plugin struct {
	pkg           catalog.Manifest
	source        catalog.Source
	key           string
	enabled       bool
	entryURL      string
	entryRevision string
	issue         string
	blocked       *registryapi.RuntimeIssue
	authReady     bool
	login         login.Provider
}

func (p plugin) dependencies() map[string]string {
	if p.pkg.Nexus.DependsOn == nil {
		return map[string]string{}
	}
	return p.pkg.Nexus.DependsOn
}

func (p plugin) view() registryapi.View {
	v := registryapi.View{
		ID:               p.pkg.Name,
		HasBackend:       p.pkg.Native(),
		Runtime:          p.runtime(),
		Blocked:          p.blocked,
		Version:          p.pkg.Version,
		Kind:             p.pkg.Nexus.Kind,
		Icon:             p.pkg.Nexus.Icon,
		DisplayName:      p.pkg.DisplayName,
		LocalizedNames:   map[string]string{},
		DependsOn:        maps.Clone(p.dependencies()),
		OptionalServices: maps.Clone(p.pkg.Nexus.OptionalServices),
		Source:           p.source,
		Enabled:          p.enabled,

		Description:           p.pkg.Description,
		LocalizedDescriptions: map[string]string{},
	}
	for language, translation := range p.pkg.Nexus.I18n {
		if translation.DisplayName != "" {
			v.LocalizedNames[language] = translation.DisplayName
		}
		if translation.Description != "" {
			v.LocalizedDescriptions[language] = translation.Description
		}
	}
	if v.Blocked != nil {
		blocked := *v.Blocked
		v.Blocked = &blocked
	}
	if p.issue != "" {
		v.Issue = &p.issue
	}
	return v
}

func (r registry) baseline() map[string]catalog.Installed {
	items := make(map[string]catalog.Installed, len(r))
	for id, p := range r {
		items[id] = catalog.Installed{Package: p.pkg, StartFailed: p.enabled && !p.running(), Previous: catalog.Previous{
			Source: p.source, Version: p.pkg.Version, Enabled: p.enabled,
			// A retry may change the HTTP issue or dependency block without
			// changing a package. Readiness-only updates use plugin.runtime.
			Revision: catalog.Revision([]any{p.source, p.key, p.enabled, p.issue, p.blocked}),
		}}
	}
	return items
}

func (r registry) impact(id string) registryapi.Impact {
	installed := r.baseline()
	p := r[id]
	deps := catalog.Affected([]string{id}, installed)
	return registryapi.Impact{ID: id, Version: p.pkg.Version, Dependents: deps,
		Required: &p.pkg.Nexus.Mandatory, Revision: catalog.Revision([]any{installed[id].Revision, deps, p.pkg.Nexus.Mandatory})}
}

func (s *Service) Lookup(id string) (registryapi.View, bool) {
	p, ok := s.snapshot()[id]
	if !ok {
		return registryapi.View{}, false
	}
	return p.view(), true
}

func (s *Service) Installed() registryapi.InstalledSnapshot {
	current, revision := s.inventorySnapshot()
	items := make([]registryapi.View, 0, len(current))
	for _, id := range slices.Sorted(maps.Keys(current)) {
		items = append(items, current[id].view())
	}
	return registryapi.InstalledSnapshot{Revision: revision, Items: items}
}

func (s *Service) Impact(id string) (registryapi.Impact, bool) {
	current := s.snapshot()
	if _, ok := current[id]; !ok {
		return registryapi.Impact{}, false
	}
	return current.impact(id), true
}

func (s *Service) Baseline() map[string]catalog.Installed {
	result := s.snapshot().baseline()
	for id, item := range result {
		item.Package = cloneManifest(item.Package)
		result[id] = item
	}
	return result
}

// Only clone at the boundary. Traversals within the registry share immutable facts.
func cloneManifest(m catalog.Manifest) catalog.Manifest {
	m.PeerDependencies = maps.Clone(m.PeerDependencies)
	n := &m.Nexus
	n.DependsOn = maps.Clone(n.DependsOn)
	n.OptionalServices = maps.Clone(n.OptionalServices)
	n.I18n = maps.Clone(n.I18n)
	n.RequiredFor = slices.Clone(n.RequiredFor)
	if n.Login != nil {
		spec := *n.Login
		n.Login = &spec
	}
	return m
}
