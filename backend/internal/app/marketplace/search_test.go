package marketplace

import (
	"encoding/json"
	"runtime"
	"slices"
	"testing"

	"github.com/0honus0/nexus-terminal/backend/internal/plugin/catalog"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/native"
)

func TestSearchRanksSameVersionByUsableArtifact(t *testing.T) {
	if !native.Supported() {
		t.Skip("requires Linux with cgo")
	}
	for _, oldFirst := range []bool{false, true} {
		s, mux := openCatalog(t)
		const id = "@test/desktop"
		old := example(id, "1.0.0", nil)
		old.Package.Nexus.Entry.Backend = "dist/node/index.js"
		current := example(id, "1.0.0", nil)
		current.Package.Nexus.Entry.Backend = "native/backend.so"
		current.Distributions[0].Platform = &catalog.Platform{OS: "linux", Arch: runtime.GOARCH, Libc: "glibc", ABI: "1"}
		// Repository keys are normally random. Pin their relative order independently of insertion order.
		keys := []string{"00000000-0000-4000-8000-000000000001", "00000000-0000-4000-8000-000000000002"}
		if oldFirst {
			slices.Reverse(keys)
		}
		for i, v := range []catalog.Release{current, old} {
			repo := insertCatalog(t, s, []catalog.Plugin{{ID: id, Versions: []catalog.Release{v}}})
			if _, err := s.app.Host.DB.SQL().Exec("UPDATE repositories SET id=? WHERE id=?", keys[i], repo); err != nil {
				t.Fatal(err)
			}
		}
		w := request(mux, "GET", "/plugins", "")
		var result struct{ Items []catalog.Plugin }
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || len(result.Items) != 1 || len(result.Items[0].Versions) != 2 {
			t.Fatal(w.Body)
		}
		versions := result.Items[0].Versions
		if versions[0].RepositoryID != keys[0] || versions[1].RepositoryID != keys[1] {
			t.Fatalf("native source should rank first (native ID %s): %s", keys[0], w.Body)
		}
		// Choosing an unsupported repository explicitly must never silently switch sources.
		plan, err := s.resolve(t.Context(), catalog.Source{Kind: "repository", RepositoryID: keys[1], PluginID: id, Version: "1.0.0"}, nil)
		if err != nil || len(plan.Blockers) != 1 || plan.Blockers[0].Code != "PLUGIN_ARTIFACT_UNAVAILABLE" {
			t.Fatal(plan, err)
		}
	}
}
