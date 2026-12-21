package registry

import (
	"slices"
	"testing"

	"github.com/0honus0/nexus-terminal/backend/internal/plugin/catalog"
)

func TestDependencyOrderAndDiagnostics(t *testing.T) {
	items := registry{}
	for _, id := range []string{"a", "b", "z"} {
		items[id] = plugin{enabled: true, pkg: catalog.Manifest{Name: id, Version: "1.0.0", Nexus: catalog.Nexus{Entry: catalog.Entry{Backend: "native/backend.so"}, DependsOn: map[string]string{}}}}
	}
	items["a"].pkg.Nexus.DependsOn["b"] = "^1"
	items["b"].pkg.Nexus.DependsOn["z"] = ">=1.0.0 <2"
	order, cycles := items.order()
	if !slices.Equal(order, []string{"z", "b", "a"}) || len(cycles) != 0 {
		t.Fatalf("order=%q cycles=%v", order, cycles)
	}
	if issue := items.dependencyIssue("b", cycles); issue != nil {
		t.Fatal(issue)
	}
	z := items["z"]
	z.pkg.Version = "2.0.0"
	items["z"] = z
	issue := items.dependencyIssue("b", cycles)
	if issue == nil || issue.Code != "PLUGIN_DEPENDENCY_VERSION_MISMATCH" || issue.PluginID != "z" || issue.Actual != "2.0.0" || issue.Required != ">=1.0.0 <2" {
		t.Fatalf("missing mismatch details %+v", issue)
	}
	z.pkg.Nexus.DependsOn["b"] = "^1"
	_, cycles = items.order()
	if len(cycles) != 2 || !cycles["b"] || !cycles["z"] || items.dependencyIssue("b", cycles).Code != "PLUGIN_DEPENDENCY_CYCLE" {
		t.Fatalf("incorrect cycle %v", cycles)
	}
	delete(items, "z")
	var batch activations
	if code := (&Service{}).prepare(t.Context(), nil, items, []string{"z"}, &batch); code != "" {
		t.Fatal(code)
	}
	for _, id := range []string{"a", "b"} {
		item := items[id]
		if !item.enabled || item.running() || item.runtime().Issues[0].Code != "PLUGIN_DEPENDENCY_NOT_RUNNING" {
			t.Fatalf("unavailable consumer %+v", item)
		}
	}
}

func TestRestartBlocksIncompatibleSDKWithoutLosingInstallIntent(t *testing.T) {
	const appID, themeID = "example", "theme"
	app := catalog.Manifest{Name: appID, Version: "1.0.0", Nexus: catalog.Nexus{DependsOn: map[string]string{themeID: "^1.0.0"}}}
	theme := catalog.Manifest{Name: themeID, Version: "1.0.0", PeerDependencies: map[string]string{"nexus-terminal": ">=9.0.0"}}
	items := registry{
		appID:   {pkg: app, enabled: true},
		themeID: {pkg: theme, enabled: true},
	}
	var batch activations
	defer batch.discard()
	if code := (&Service{}).prepare(t.Context(), nil, items, []string{themeID}, &batch); code != "" {
		t.Fatal(code)
	}
	if p := items[themeID]; !p.enabled || p.running() || p.issue != "PLUGIN_PACKAGE_INVALID" {
		t.Fatal(p)
	}
	if p := items[appID]; !p.enabled || p.running() || p.blocked == nil || p.blocked.PluginID != themeID {
		t.Fatal(p)
	}
}
