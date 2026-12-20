package marketplace

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/0honus0/nexus-terminal/backend/internal/platform/auth"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/catalog"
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
	blocked       *runtimeIssue
	authReady     bool
	login         auth.LoginProvider
}

func (p plugin) dependencies() map[string]string {
	if p.pkg.Nexus.DependsOn == nil {
		return map[string]string{}
	}
	return p.pkg.Nexus.DependsOn
}

type frontend struct {
	ID               string            `json:"pluginId"`
	Version          string            `json:"version"`
	HasBackend       bool              `json:"hasBackend"`
	DependsOn        map[string]string `json:"dependsOn"`
	OptionalServices map[string]string `json:"optionalServices,omitempty"`
	EntryURL         *string           `json:"entryURL"`
}

type pluginView struct {
	ID               string            `json:"pluginId"`
	Version          string            `json:"version"`
	Kind             string            `json:"kind"`
	Icon             string            `json:"icon,omitempty"`
	DisplayName      string            `json:"displayName,omitempty"`
	LocalizedNames   map[string]string `json:"localizedNames,omitempty"`
	HasBackend       bool              `json:"hasBackend"`
	DependsOn        map[string]string `json:"dependsOn"`
	OptionalServices map[string]string `json:"optionalServices,omitempty"`
	Source           catalog.Source    `json:"source"`
	Enabled          bool              `json:"enabled"`
	Runtime          *runtimeInfo      `json:"runtime"`
	Issue            *string           `json:"issue"`
	Blocked          *runtimeIssue     `json:"blocked,omitempty"`

	Description           string            `json:"description,omitempty"`
	LocalizedDescriptions map[string]string `json:"localizedDescriptions,omitempty"`
}

func (p plugin) view() pluginView {
	v := pluginView{
		ID:               p.pkg.Name,
		HasBackend:       p.pkg.Native(),
		Runtime:          p.runtime(),
		Blocked:          p.blocked,
		Version:          p.pkg.Version,
		Kind:             p.pkg.Nexus.Kind,
		Icon:             p.pkg.Nexus.Icon,
		DisplayName:      p.pkg.DisplayName,
		LocalizedNames:   map[string]string{},
		DependsOn:        p.dependencies(),
		OptionalServices: p.pkg.Nexus.OptionalServices,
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
	if p.issue != "" {
		v.Issue = &p.issue
	}
	return v
}

// All inputs are immutable, JSON-only values from the installation contract.
func revision(item any) string {
	raw, err := json.Marshal(item)
	if err != nil {
		panic(err)
	}
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:])
}

func (r registry) baseline() map[string]catalog.Installed {
	items := make(map[string]catalog.Installed, len(r))
	for id, p := range r {
		items[id] = catalog.Installed{Package: p.pkg, StartFailed: p.enabled && !p.running(), Previous: catalog.Previous{
			Source: p.source, Version: p.pkg.Version, Enabled: p.enabled,
			Revision: revision([]any{p.source, p.key, p.enabled}),
		}}
	}
	return items
}

type impact struct {
	ID         string   `json:"pluginId"`
	Version    string   `json:"version"`
	Dependents []string `json:"dependents"`
	Revision   string   `json:"revision"`
	Required   *bool    `json:"required,omitempty"`
}

func (r registry) impact(id string) impact {
	installed := r.baseline()
	p := r[id]
	deps := catalog.Affected([]string{id}, installed)
	return impact{ID: id, Version: p.pkg.Version, Dependents: deps,
		Required: &p.pkg.Nexus.Mandatory, Revision: revision([]any{installed[id].Revision, deps, p.pkg.Nexus.Mandatory})}
}
