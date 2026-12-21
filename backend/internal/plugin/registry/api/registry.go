// Package registryapi describes installation, inventory and activation snapshots.
package registryapi

import (
	"context"
	"database/sql"
	"errors"

	"github.com/0honus0/nexus-terminal/backend/internal/plugin/catalog"
)

type Readiness struct {
	State  string               `json:"state"`
	Reason *ConfigurationReason `json:"reason,omitempty"`
}

type ConfigurationReason struct {
	Code string `json:"code"`
}

type RuntimeIssue struct {
	Code     string `json:"code"`
	PluginID string `json:"pluginId"`
	Required string `json:"required,omitempty"`
	Actual   string `json:"actual,omitempty"`
}

type RuntimeInfo struct {
	ID        string         `json:"pluginId"`
	Version   string         `json:"version"`
	Runtime   string         `json:"runtime"`
	Readiness Readiness      `json:"readiness"`
	Issues    []RuntimeIssue `json:"issues"`
}

type View struct {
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
	Runtime          *RuntimeInfo      `json:"runtime"`
	Issue            *string           `json:"issue"`
	Blocked          *RuntimeIssue     `json:"blocked,omitempty"`

	Description           string            `json:"description,omitempty"`
	LocalizedDescriptions map[string]string `json:"localizedDescriptions,omitempty"`
}

type Impact struct {
	ID         string   `json:"pluginId"`
	Version    string   `json:"version"`
	Dependents []string `json:"dependents"`
	Revision   string   `json:"revision"`
	Required   *bool    `json:"required,omitempty"`
}

// LinkedStorageVersion identifies the private storage contract independently
// of the host release. It cannot collide with a package's semantic version.
const LinkedStorageVersion = "linked:1"

// DataOwner exposes the data owner properties needed to coordinate plugin data.
type DataOwner struct {
	Version    string
	DependsOn  map[string]string
	HasStorage bool
}

// Inventory binds a preview to the exact data owners,
// dependency graph and enabled state present on the receiving host.
type Inventory struct {
	Owners   map[string]DataOwner
	Revision string
}

var ErrInventoryChanged = errors.New("installed plugin inventory changed")

// The owner of a catalog must revalidate the plan under its own lock before
// invoking commit. Record runs inside the installation transaction.
type InstallHooks struct {
	Downloading func(string)
	Confirm     func(commit func() error) error
	Record      func(*sql.Tx) error
	Committed   func()
}

type Registry interface {
	RegisterInstallations(Installations) error
	Installed() InstalledSnapshot
	Reserved(string) bool
	ValidReference(consumer, provider string, dependencies map[string]string) bool
	Baseline() map[string]catalog.Installed
	Lookup(string) (View, bool)
	Impact(string) (Impact, bool)
	Inventory() Inventory
	WithPluginData(context.Context, string, []string, func() error) error
	SetEnabled(context.Context, string, bool, string) string
	Uninstall(context.Context, string, string, bool) string
	ClearData(context.Context, string) string
	Install(context.Context, catalog.Plan, string, InstallHooks) string
}
