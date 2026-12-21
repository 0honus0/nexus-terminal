package registry

import (
	"testing"

	"github.com/0honus0/nexus-terminal/backend/internal/plugin/catalog"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/registry/api"
)

func TestInventoryRevisionFollowsRetryAndIgnoresReadiness(t *testing.T) {
	p := plugin{enabled: true, pkg: catalog.Manifest{Name: "example", Version: "1.0.0"}}
	revision := func() string { return catalog.Revision(registry{"example": p}.baseline()) }
	ready := revision()
	p.authReady = true
	if revision() != ready {
		t.Fatal("readiness invalidated the installation snapshot")
	}
	p.issue = "PLUGIN_PACKAGE_INVALID"
	failed := revision()
	p.issue = ""
	p.blocked = &registryapi.RuntimeIssue{Code: "PLUGIN_DEPENDENCY_NOT_RUNNING", PluginID: "other"}
	blocked := revision()
	p.blocked = nil
	if failed == ready || blocked == ready || failed == blocked || revision() != ready {
		t.Fatal("same-version retry did not update inventory facts")
	}
}

func TestInstallationProviderIsRequiredAndUnique(t *testing.T) {
	var s Service
	if _, err := s.load(t.Context()); err == nil {
		t.Fatal("started without installation provider")
	}
	if err := s.RegisterInstallations(nil); err == nil {
		t.Fatal("nil provider accepted")
	}
	provider := struct{ registryapi.Installations }{}
	if err := s.RegisterInstallations(provider); err != nil {
		t.Fatal(err)
	}
	if err := s.RegisterInstallations(provider); err == nil {
		t.Fatal("duplicate provider accepted")
	}
}

func TestLinkedStorageVersionIsIndependentOfHost(t *testing.T) {
	s := Service{linked: []linkedPlugin{{id: "linked"}}}
	if owner := s.Inventory().Owners["linked"]; owner.Version != registryapi.LinkedStorageVersion || !owner.HasStorage || catalog.ValidVersion(owner.Version) {
		t.Fatalf("ambiguous storage identity: %+v", owner)
	}
}
