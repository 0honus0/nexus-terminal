package marketplace

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/0honus0/nexus-terminal/backend/internal/plugin/catalog"
)

func bundle(t *testing.T, pkg catalog.Manifest, library []byte) []byte {
	t.Helper()
	manifest, err := json.Marshal(pkg)
	check(t, err)
	var b bytes.Buffer
	compressed := gzip.NewWriter(&b)
	tw := tar.NewWriter(compressed)
	files := map[string][]byte{"package.json": manifest}
	if pkg.Nexus.Entry.Frontend != "" {
		files[pkg.Nexus.Entry.Frontend] = []byte("export default {}")
	}
	if pkg.Nexus.Entry.Backend != "" {
		files[pkg.Nexus.Entry.Backend] = library
	}
	for path, raw := range files {
		check(t, tw.WriteHeader(&tar.Header{Name: "package/" + path, Mode: 0600, Size: int64(len(raw))}))
		_, err = tw.Write(raw)
		check(t, err)
	}
	check(t, tw.Close())
	check(t, compressed.Close())
	return b.Bytes()
}

func (p installPreview) confirmation() map[string]any {
	return map[string]any{"target": p.Target, "revision": p.Revision}
}

func (h *testHost) preview(t *testing.T, intercept func(http.ResponseWriter, *http.Request) bool) installPreview {
	t.Helper()
	return h.previewWithDescription(t, intercept, "")
}

func (h *testHost) previewWithDescription(t *testing.T, intercept func(http.ResponseWriter, *http.Request) bool, description string) installPreview {
	t.Helper()
	router := http.NewServeMux()
	server := httptest.NewServer(router)
	t.Cleanup(server.Close)
	var plugins []any
	for _, id := range []string{themeID, appID} {
		pkg := catalog.Manifest{Name: id, Description: description, Version: "1.0.0", Type: "module", PeerDependencies: map[string]string{"nexus-terminal": ">=0.0.1"},
			Nexus: catalog.Nexus{Kind: "extension", Entry: catalog.Entry{Frontend: "web/index.js"}}}
		if id == appID {
			pkg.Nexus.DependsOn = map[string]string{themeID: "^1.0.0"}
		}
		data := bundle(t, pkg, nil)
		path := "/" + id + ".tgz"
		router.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			if id == appID && intercept != nil && intercept(w, r) {
				return
			}
			w.Write(data)
		})
		hash := sha256.Sum256(data)
		dist := catalog.Distribution{Tarball: server.URL + path, Integrity: "sha256-" + base64.StdEncoding.EncodeToString(hash[:])}
		plugins = append(plugins, map[string]any{"id": id, "versions": []any{map[string]any{"package": pkg, "distributions": []catalog.Distribution{dist}}}})
	}
	router.HandleFunc("/catalog.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(plugins)
	})
	var repo catalog.Repository
	h.request(t, "POST", repositoryBase+"/repositories", map[string]string{"url": server.URL + "/catalog.json"}, 201, &repo)
	var plan installPreview
	h.request(t, "POST", base+"/install-plan", catalog.Source{Kind: "repository", PluginID: appID, RepositoryID: repo.ID, Version: "1.0.0"}, 200, &plan)
	if len(plan.Blockers) != 0 || len(plan.Steps) != 2 || plan.Steps[0].Package.Name != themeID {
		t.Fatalf("unexpected plan %+v", plan)
	}
	return plan
}
