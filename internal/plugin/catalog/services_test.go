package catalog

import (
	"reflect"
	"slices"
	"testing"
)

func TestOptionalServicePreviewAndCommit(t *testing.T) {
	app := example("editor", "2.0.0", map[string]string{"core": "^1"})
	app.Package.Nexus.OptionalServices = map[string]string{"files": "~1.0.0", "missing": "*", "extra": "*", "conflict": "*"}
	files := example("files", "1.0.0", map[string]string{"core": "^1"})
	// Optional dependencies of an option are never selected on the user's behalf.
	files.Package.Nexus.OptionalServices = map[string]string{"nested": "*"}
	index := &Index{}
	repo := insertCatalog(t, index, []Plugin{
		{"editor", []Release{app}},
		{"core", []Release{example("core", "1.0.0", nil)}},
		{"files", []Release{files}},
		{"extra", []Release{example("extra", "1.0.0", nil)}},
		{"nested", []Release{example("nested", "1.0.0", nil)}},
		{"conflict", []Release{example("conflict", "1.0.0", map[string]string{"core": "^2"})}},
	})
	target := Source{"repository", repo, "editor", "2.0.0"}
	check := func(installed map[string]Installed, selected []string, recommend bool, want []string) []ServiceOption {
		t.Helper()
		plan, options, err := index.Preview(t.Context(), target, installed, selected, recommend)
		if err != nil || len(plan.Blockers) != 0 || !slices.Equal(plan.OptionalServices, want) || len(plan.Steps) != 2+len(want) {
			t.Fatalf("unexpected selection: %+v, %+v, %v", plan, options, err)
		}
		for _, step := range plan.Steps {
			if !step.Enabled || step.Package.Name == "nested" || step.Package.Name == "editor" && len(step.Package.Nexus.DependsOn) != 1 {
				t.Fatalf("invalid enabled set or manifest mutation: %+v", step)
			}
		}
		verified, err := index.Plan(t.Context(), target, installed, plan.OptionalServices...)
		if err != nil || !reflect.DeepEqual(plan, verified) {
			t.Fatalf("commit did not match preview: %+v %v", verified, err)
		}
		return options
	}
	options := check(nil, nil, true, []string{"extra", "files"})
	if len(options) != 4 || options[0].PluginID != "conflict" || options[0].Issue == nil || options[1].Issue != nil || options[2].Issue != nil || options[3].PluginID != "missing" || options[3].Issue == nil {
		t.Fatalf("wrong availability: %+v", options)
	}
	check(nil, []string{}, false, nil)
	check(nil, []string{"files"}, false, []string{"files"})
	check(nil, []string{"files", "extra"}, false, []string{"extra", "files"})
	disabled := map[string]Installed{"files": {Package: files.Package, Previous: Previous{Source: Source{"repository", repo, "files", "1.0.0"}, Version: "1.0.0"}}}
	if options := check(disabled, nil, true, []string{"extra"}); len(options) != 3 {
		t.Fatal("offered a disabled installed service")
	}
	previous := example("editor", "1.0.0", nil)
	check(map[string]Installed{"editor": {Package: previous.Package, Previous: Previous{Source: Source{"repository", repo, "editor", "1.0.0"}, Version: "1.0.0", Enabled: true}}}, nil, true, nil)
	for _, ids := range [][]string{{"nested"}, {"extra", "extra"}, {"missing"}, {"conflict"}, {"files"}} {
		plan, err := index.Plan(t.Context(), target, disabled, ids...)
		if err != nil || len(plan.Blockers) == 0 || len(plan.Steps) != 0 {
			t.Errorf("unexpected plan for %q: %+v %v", ids, plan, err)
		}
	}
}
