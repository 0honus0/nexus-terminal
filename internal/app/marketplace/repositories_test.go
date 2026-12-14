package marketplace

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/0honus0/nexus-terminal/internal/platform/version"
	"github.com/0honus0/nexus-terminal/internal/plugin/catalog"
	"github.com/google/uuid"
)

func openCatalog(t *testing.T) (*Service, *http.ServeMux) {
	t.Helper()
	var h testHost
	h.start(t)
	return h.market, h.mux
}

func request(mux *http.ServeMux, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, repositoryBase+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Cookie", "session=host")
	out := httptest.NewRecorder()
	mux.ServeHTTP(out, req)
	return out
}

func example(name, version string, deps map[string]string) catalog.Release {
	m := catalog.Manifest{Name: name, Version: version, Type: "module", PeerDependencies: map[string]string{"nexus-terminal": ">=0.0.1"},
		Nexus: catalog.Nexus{Kind: "extension", Entry: catalog.Entry{Frontend: "dist/index.js"}, DependsOn: deps,
			I18n: map[string]catalog.Translation{"zh-CN": {Description: "颜色示例"}}}}
	return catalog.Release{Package: m, Distributions: []catalog.Distribution{{Tarball: "https://example.test/plugin.tgz", Integrity: "sha512-" + base64.StdEncoding.EncodeToString(make([]byte, 64))}}}
}

func TestRepositoryLifecycle(t *testing.T) {
	s, mux := openCatalog(t)
	var repos struct{ Items []catalog.Repository }
	first := request(mux, "GET", "/repositories", "")
	if err := json.Unmarshal(first.Body.Bytes(), &repos); err != nil || len(repos.Items) != 1 || !repos.Items[0].Official {
		t.Fatal(first.Body)
	}
	original := repos.Items[0]
	if original.URL != "https://raw.githubusercontent.com/0honus0/nexus-plugin/dev/catalog-dev.json" {
		t.Fatalf("fresh Go dev install used the wrong official catalog: %q", original.URL)
	}
	const name = "@test/colors"
	v := example(name, "1.0.0", nil)
	v.RepositoryID = original.ID
	data := catalog.Plugin{ID: name, Versions: []catalog.Release{v, example(name, "2.0.0-beta.1", nil)}}
	var broken atomic.Bool
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "" {
			t.Error("sent host cookies")
		}
		if broken.Load() {
			json.NewEncoder(w).Encode([]catalog.Plugin{data, data})
			return
		}
		json.NewEncoder(w).Encode([]catalog.Plugin{data})
	}))
	defer remote.Close()
	body := `{"url":"` + remote.URL + `/catalog.json"}`
	added := request(mux, "POST", "/repositories", body)
	var repo catalog.Repository
	if added.Code != 201 || json.Unmarshal(added.Body.Bytes(), &repo) != nil || repo.Official || repo.ID == original.ID {
		t.Fatal(added.Body)
	}
	if request(mux, "POST", "/repositories", body).Code != 409 {
		t.Fatal("duplicate URL accepted")
	}
	path := "/repositories/" + repo.ID
	broken.Store(true)
	if w := request(mux, "POST", path+"/refresh", ""); w.Code != 502 || !strings.Contains(w.Body.String(), invalidCatalog) {
		t.Fatal(w.Code, w.Body)
	}
	updated := request(mux, "PATCH", path, `{"label":"Local","url":"`+repo.URL+`"}`)
	if updated.Code != 200 {
		t.Fatal(updated.Body)
	}
	for _, filter := range []string{"stable", "prerelease"} {
		w := request(mux, "GET", "/plugins?kind=extension&keyword=示例&release="+filter, "")
		var result struct{ Items []catalog.Plugin }
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || len(result.Items) != 1 || len(result.Items[0].Versions) != 1 {
			t.Fatal(w.Body)
		}
		version := result.Items[0].Versions[0]
		if version.RepositoryID != repo.ID || strings.Contains(version.Package.Version, "beta") != (filter == "prerelease") {
			t.Fatal(version)
		}
	}
	if w := request(mux, "DELETE", "/repositories/"+original.ID, ""); w.Code != 204 {
		t.Fatal(w.Body)
	}
	s.Close()
	if err := s.Init(t.Context()); err != nil {
		t.Fatal(err)
	}
	all, err := s.catalogIndex(t.Context())
	if err != nil || len(all.Repositories) != 1 || all.Repositories[repo.ID].Label != "Local" || len(all.Plugins[name]) != 2 {
		t.Fatal(err, all)
	}
}

func TestRefreshCannotOverwriteNewAddress(t *testing.T) {
	s, mux := openCatalog(t)
	entered := make(chan struct{})
	stopped := make(chan struct{})
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-r.Context().Done()
		close(stopped)
	}))
	defer remote.Close()
	all, err := s.catalogIndex(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var id string
	for id = range all.Repositories {
	}
	path := "/repositories/" + id
	patch := func(address string) int {
		return request(mux, "PATCH", path, `{"label":"Local","url":"`+address+`"}`).Code
	}
	if patch(remote.URL) != 200 {
		t.Fatal("could not save URL")
	}
	response := make(chan int, 1)
	go func() { response <- request(mux, "POST", path+"/refresh", "").Code }()
	select {
	case <-entered:
	case code := <-response:
		t.Fatalf("refresh returned %d", code)
	}
	if patch(remote.URL+"/changed") != 200 {
		s.Close()
		t.Fatal("could not change URL")
	}
	<-stopped
	if code := <-response; code != 204 {
		t.Fatal(code)
	}
	all, err = s.catalogIndex(t.Context())
	if err != nil || len(all.Plugins) != 0 || all.Repositories[id].URL != remote.URL+"/changed" {
		t.Fatal(err, all)
	}
}

func insertCatalog(t *testing.T, s *Service, items []catalog.Plugin) string {
	t.Helper()
	if err := catalog.Validate(items); err != nil {
		t.Fatal(err)
	}
	id := uuid.NewString()
	raw, err := json.Marshal(items)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.DB.Exec("INSERT INTO repositories VALUES (?,?,?,?)", id, "https://example.test/"+id, "Test", raw)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestResolveSharedDependencyAndConfirm(t *testing.T) {
	s, _ := openCatalog(t)
	app := example("app", "1.0.0", map[string]string{"a": "*", "b": "*"})
	app.Package.Nexus.Kind = "application"
	companion := example("addon", "1.0.0", nil)
	companion.Package.Nexus.RequiredFor = []string{"app"}
	v := example("a", "1.0.0", nil)
	source := insertCatalog(t, s, []catalog.Plugin{
		{ID: "app", Versions: []catalog.Release{app}}, {ID: "a", Versions: []catalog.Release{v, example("a", "2.0.0", nil)}},
		{ID: "b", Versions: []catalog.Release{example("b", "1.0.0", map[string]string{"a": "^1.0.0"})}}, {ID: "addon", Versions: []catalog.Release{companion}},
	})
	target := catalog.Source{Kind: "repository", RepositoryID: source, PluginID: "app", Version: "1.0.0"}
	plan, err := s.resolve(t.Context(), target, nil)
	if err != nil || len(plan.Blockers) != 0 || len(plan.Steps) != 4 {
		t.Fatalf("%+v %v", plan, err)
	}
	var order []string
	for _, step := range plan.Steps {
		order = append(order, step.Package.Name)
	}
	if !slices.Equal(order, []string{"a", "addon", "b", "app"}) || plan.Steps[0].Package.Version != "1.0.0" {
		t.Fatal(order, plan.Steps[0])
	}
	var committed bool
	err = s.confirmPlan(t.Context(), target, nil, func(now catalog.Plan) error {
		committed = reflect.DeepEqual(now, plan)
		return nil
	})
	if !committed || err != nil {
		t.Fatal("preview changed with no updates")
	}
	installed := map[string]catalog.Installed{"a": {Package: v.Package, Previous: catalog.Previous{Source: plan.Steps[0].Source, Version: "1.0.0", Revision: "existing"}}}
	plan, err = s.resolve(t.Context(), target, installed)
	if err != nil || len(plan.Steps) != 4 || plan.Steps[0].Action != "reuse" || plan.Steps[0].Previous.Revision != "existing" {
		t.Fatal(plan, err)
	}
	installed["a"] = catalog.Installed{}
	plan, err = s.resolve(t.Context(), target, installed)
	if err != nil || len(plan.Blockers) != 1 || plan.Blockers[0].Code != "MARKETPLACE_INSTALLED_PACKAGE_UNAVAILABLE" {
		t.Fatal(plan, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err = s.confirmPlan(ctx, target, nil, func(catalog.Plan) error { t.Fatal("committed canceled request"); return nil }); err == nil {
		t.Fatal("missing cancellation")
	}
}

func TestInvalidRangeDoesNotBreakCatalog(t *testing.T) {
	s, mux := openCatalog(t)
	good := example("valid", "1.0.0", nil)
	id := insertCatalog(t, s, []catalog.Plugin{{ID: "valid", Versions: []catalog.Release{good}}})
	bad := example("valid", "2.0.0", map[string]string{"provider": "!=1.0.0"})
	broken := []catalog.Plugin{{ID: "valid", Versions: []catalog.Release{good, bad}}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(broken)
	}))
	defer server.Close()
	if _, err := s.DB.Exec("UPDATE repositories SET url=? WHERE id=?", server.URL, id); err != nil {
		t.Fatal(err)
	}
	w := request(mux, "POST", "/repositories/"+id+"/refresh", "")
	if w.Code != 502 || !strings.Contains(w.Body.String(), invalidCatalog) {
		t.Fatal(w.Code, w.Body)
	}
	// A failed refresh leaves the last known good catalog intact.
	all, err := s.catalogIndex(t.Context())
	if err != nil || len(all.Plugins["valid"]) != 1 {
		t.Fatal(err, all)
	}
	raw, err := json.Marshal(broken)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec("UPDATE repositories SET catalog=? WHERE id=?", raw, id); err != nil {
		t.Fatal(err)
	}
	insertCatalog(t, s, []catalog.Plugin{{ID: "other", Versions: []catalog.Release{example("other", "1.0.0", nil)}}})
	w = request(mux, "GET", "/plugins", "")
	var result struct{ Items []catalog.Plugin }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || len(result.Items) != 2 ||
		result.Items[0].ID != "other" || result.Items[1].ID != "valid" || len(result.Items[1].Versions) != 1 ||
		result.Items[1].Versions[0].Package.Version != good.Package.Version {
		t.Fatal(w.Code, w.Body)
	}
}

func TestHostServicesArePublishedAndReserved(t *testing.T) {
	const id = "@example/host-service"
	s, mux := openCatalog(t)
	s.Close()
	s.Builtins = []string{PluginID, id}
	var published []runtimeInfo
	s.Publish = func(_ string, topic string, value any) {
		if topic == "plugin.runtime" {
			published = value.([]runtimeInfo)
		}
	}
	check(t, s.Init(t.Context()))
	if !reflect.DeepEqual(published, []runtimeInfo{ready(PluginID, version.Host), ready(id, version.Host)}) {
		t.Fatalf("unexpected services %+v", published)
	}

	reserved := example(id, "1.0.0", nil)
	repo := insertCatalog(t, s, []catalog.Plugin{
		{ID: id, Versions: []catalog.Release{reserved}},
		{ID: appID, Versions: []catalog.Release{example(appID, "1.0.0", map[string]string{id: "*"})}},
	})
	// A malformed cache cannot relabel a reserved package as an external one.
	_, err := s.DB.Exec("UPDATE repositories SET catalog=json_insert(catalog,'$[#]',json_object('id','alias','versions',json_extract(catalog,'$[0].versions'))) WHERE id=?", repo)
	check(t, err)
	w := request(mux, "GET", "/plugins", "")
	var result struct{ Items []catalog.Plugin }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || len(result.Items) != 1 || result.Items[0].ID != appID {
		t.Fatal(w.Body)
	}
	for name, code := range map[string]string{id: "MARKETPLACE_PLUGIN_SOURCE_NOT_FOUND", "alias": "MARKETPLACE_PLUGIN_SOURCE_NOT_FOUND", appID: "PLUGIN_DEPENDENCY_MISSING"} {
		plan, err := s.resolve(t.Context(), catalog.Source{Kind: "repository", RepositoryID: repo, PluginID: name, Version: "1.0.0"}, nil)
		if err != nil || len(plan.Steps) != 0 || len(plan.Blockers) != 1 || plan.Blockers[0].Code != code {
			t.Fatal(name, plan, err)
		}
	}

	s.Close()
	raw, err := json.Marshal(reserved.Package)
	check(t, err)
	_, err = s.DB.Exec("INSERT INTO market_installed VALUES(?,?,?,?,1)", id, raw, repo, uuid.NewString())
	check(t, err)
	if err = s.Init(t.Context()); err == nil {
		t.Fatal("loaded a package with a host service ID")
	}
}

func TestCloseCancelsRefresh(t *testing.T) {
	s, mux := openCatalog(t)
	entered := make(chan struct{})
	stopped := make(chan struct{})
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-r.Context().Done()
		close(stopped)
	}))
	defer remote.Close()
	id := insertCatalog(t, s, []catalog.Plugin{})
	_, err := s.DB.Exec("UPDATE repositories SET url=? WHERE id=?", remote.URL, id)
	check(t, err)
	result := make(chan int, 1)
	go func() { result <- request(mux, "POST", "/repositories/"+id+"/refresh", "").Code }()
	select {
	case <-entered:
	case code := <-result:
		t.Fatalf("early refresh response %d", code)
	}
	s.Close()
	<-stopped
	if code := <-result; code != 502 {
		t.Fatal(code)
	}
	if _, code := s.fetchCatalog(t.Context(), remote.URL); code != "MARKETPLACE_REPOSITORY_FETCH_FAILED" {
		t.Fatal("accepted a new fetch after closure")
	}
	if len(s.refreshes) != 0 {
		t.Fatal("in-flight refresh survived closure")
	}
}
