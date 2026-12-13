package catalog

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	_ "modernc.org/sqlite"
)

func openCatalog(t *testing.T) (*Service, *http.ServeMux) {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	s := &Service{DB: db}
	if err := s.Init(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	mux := http.NewServeMux()
	s.Register(mux)
	return s, mux
}

func request(mux *http.ServeMux, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, base+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Cookie", "session=host")
	out := httptest.NewRecorder()
	mux.ServeHTTP(out, req)
	return out
}

func example(name, version string, deps map[string]string) release {
	m := Manifest{Name: name, Version: version, Type: "module", PeerDependencies: map[string]string{"nexus-terminal": ">=0.0.1"},
		Nexus: Nexus{Kind: "extension", Entry: Entry{Frontend: "dist/index.js"}, DependsOn: deps,
			I18n: map[string]Translation{"zh-CN": {Description: "颜色示例"}}}}
	return release{Package: m, Distributions: []Distribution{{Tarball: "https://example.test/plugin.tgz", Integrity: "sha512-" + base64.StdEncoding.EncodeToString(make([]byte, 64))}}}
}

func TestRepositoryLifecycle(t *testing.T) {
	s, mux := openCatalog(t)
	var repos struct{ Items []Repository }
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
	data := plugin{name, []release{v, example(name, "2.0.0-beta.1", nil)}}
	var broken atomic.Bool
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "" {
			t.Error("sent host cookies")
		}
		if broken.Load() {
			json.NewEncoder(w).Encode([]plugin{data, data})
			return
		}
		json.NewEncoder(w).Encode([]plugin{data})
	}))
	defer remote.Close()
	body := `{"url":"` + remote.URL + `/catalog.json"}`
	added := request(mux, "POST", "/repositories", body)
	var repo Repository
	if added.Code != 201 || json.Unmarshal(added.Body.Bytes(), &repo) != nil || repo.Official || repo.ID == original.ID {
		t.Fatal(added.Body)
	}
	if request(mux, "POST", "/repositories", body).Code != 409 {
		t.Fatal("duplicate URL accepted")
	}
	path := "/repositories/" + repo.ID
	broken.Store(true)
	if w := request(mux, "POST", path+"/refresh", ""); w.Code != 502 || !strings.Contains(w.Body.String(), errInvalid.Error()) {
		t.Fatal(w.Code, w.Body)
	}
	updated := request(mux, "PATCH", path, `{"label":"Local","url":"`+repo.URL+`"}`)
	if updated.Code != 200 {
		t.Fatal(updated.Body)
	}
	for _, filter := range []string{"stable", "prerelease"} {
		w := request(mux, "GET", "/plugins?kind=extension&keyword=示例&release="+filter, "")
		var result struct{ Items []plugin }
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
	all, err := s.snapshot(t.Context())
	if err != nil || len(all.sources) != 1 || all.sources[repo.ID].Label != "Local" || len(all.plugins[name]) != 2 {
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
	all, err := s.snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var id string
	for id = range all.sources {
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
	all, err = s.snapshot(t.Context())
	if err != nil || len(all.plugins) != 0 || all.sources[id].URL != remote.URL+"/changed" {
		t.Fatal(err, all)
	}
}

func insertCatalog(t *testing.T, s *Service, items []plugin) string {
	t.Helper()
	if err := validate(items); err != nil {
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
	source := insertCatalog(t, s, []plugin{
		{"app", []release{app}}, {"a", []release{v, example("a", "2.0.0", nil)}},
		{"b", []release{example("b", "1.0.0", map[string]string{"a": "^1.0.0"})}}, {"addon", []release{companion}},
	})
	target := Source{"repository", source, "app", "1.0.0"}
	plan, err := s.Plan(t.Context(), target, nil)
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
	err = s.Confirm(t.Context(), target, nil, func(now Plan) error {
		committed = reflect.DeepEqual(now, plan)
		return nil
	})
	if !committed || err != nil {
		t.Fatal("preview changed with no updates")
	}
	installed := map[string]Installed{"a": {Package: v.Package, Previous: Previous{Source: plan.Steps[0].Source, Version: "1.0.0", Revision: "existing"}}}
	plan, err = s.Plan(t.Context(), target, installed)
	if err != nil || len(plan.Steps) != 4 || plan.Steps[0].Action != "reuse" || plan.Steps[0].Previous.Revision != "existing" {
		t.Fatal(plan, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err = s.Confirm(ctx, target, nil, func(Plan) error { t.Fatal("committed canceled request"); return nil }); err == nil {
		t.Fatal("missing cancellation")
	}
}

func TestSharedRangeStillChecksCompanion(t *testing.T) {
	s, _ := openCatalog(t)
	app := example("app", "1.0.0", map[string]string{"addon": "*"})
	app.Package.Nexus.Kind = "application"
	companion := example("addon", "1.0.0", nil)
	companion.Package.Nexus.RequiredFor = []string{"app"}
	repo := insertCatalog(t, s, []plugin{
		{"app", []release{app}},
		{"addon", []release{companion, example("addon", "2.0.0", nil)}},
	})
	plan, err := s.Plan(t.Context(), Source{"repository", repo, "app", "1.0.0"}, nil)
	if err != nil || len(plan.Steps) != 2 || plan.Steps[0].Package.Version != "1.0.0" {
		t.Fatal(plan, err)
	}
}

func TestPlanBlockers(t *testing.T) {
	s, _ := openCatalog(t)
	node := example("backend", "1.0.0", nil)
	node.Package.Nexus.Entry.Backend = "index.js"
	future := example("future", "1.0.0", nil)
	future.Package.PeerDependencies["nexus-terminal"] = ">=9.0.0"
	unsigned := example("unsigned", "1.0.0", nil)
	unsigned.Distributions[0].Integrity = ""
	items := []plugin{
		{"backend", []release{node}}, {"future", []release{future}}, {"unsigned", []release{unsigned}},
		{"a", []release{example("a", "1.0.0", map[string]string{"b": "*"})}},
		{"b", []release{example("b", "1.0.0", map[string]string{"a": "*"})}},
		{"ambiguous", []release{example("ambiguous", "1.0.0", map[string]string{"lib": "*"})}},
		{"missing", []release{example("missing", "1.0.0", map[string]string{"unknown": "*"})}},
	}
	id := insertCatalog(t, s, items)
	for range 2 {
		insertCatalog(t, s, []plugin{{"lib", []release{example("lib", "1.0.0", nil)}}})
	}
	for name, code := range map[string]string{
		"backend": "PLUGIN_ARTIFACT_UNAVAILABLE", "future": "PLUGIN_SDK_INCOMPATIBLE", "unsigned": "PLUGIN_ARTIFACT_UNAVAILABLE",
		"a": "PLUGIN_DEPENDENCY_CYCLE", "ambiguous": "PLUGIN_SOURCE_AMBIGUOUS", "missing": "PLUGIN_DEPENDENCY_MISSING", "unknown": "MARKETPLACE_PLUGIN_SOURCE_NOT_FOUND",
	} {
		plan, err := s.Plan(t.Context(), Source{"repository", id, name, "1.0.0"}, nil)
		if err != nil || len(plan.Steps) != 0 || len(plan.Blockers) != 1 || plan.Blockers[0].Code != code {
			t.Fatal(name, code, plan, err)
		}
	}
}

func TestReinstallPlanIncludesBlockedConsumers(t *testing.T) {
	s, _ := openCatalog(t)
	repo := insertCatalog(t, s, []plugin{{"lib", []release{example("lib", "1.0.0", nil)}}})
	installed := map[string]Installed{
		"editor":  {Package: example("editor", "1.0.0", map[string]string{"lib": "^1.0.0"}).Package, Previous: Previous{Enabled: true}},
		"toolbar": {Package: example("toolbar", "1.0.0", map[string]string{"editor": "*"}).Package, Previous: Previous{Enabled: true}},
	}
	plan, err := s.Plan(t.Context(), Source{"repository", repo, "lib", "1.0.0"}, installed)
	if err != nil || len(plan.Steps) != 1 || !slices.Equal(plan.Affected, []string{"editor", "toolbar"}) {
		t.Fatal(plan, err)
	}
}

func TestUpgradePlansWithInstalledConsumers(t *testing.T) {
	s, _ := openCatalog(t)
	lib := example("lib", "1.0.0", nil)
	app := example("editor", "1.0.0", map[string]string{"lib": "^1.0.0"})
	child := example("toolbar", "1.0.0", map[string]string{"editor": "*"})
	next := example("editor", "2.0.0", map[string]string{"lib": "^2.0.0"})
	repo := insertCatalog(t, s, []plugin{
		{"lib", []release{example("lib", "2.0.0", nil)}},
		{"editor", []release{next}},
	})
	installed := map[string]Installed{}
	for _, r := range []release{lib, app, child} {
		id := r.Package.Name
		installed[id] = Installed{Package: r.Package, Previous: Previous{
			Source: Source{"repository", repo, id, "1.0.0"}, Version: "1.0.0", Enabled: true, Revision: "old",
		}}
	}
	if got := Affected([]string{"lib"}, installed); !slices.Equal(got, []string{"editor", "toolbar"}) {
		t.Fatal(got)
	}
	target := Source{"repository", repo, "lib", "2.0.0"}
	plan, err := s.Plan(t.Context(), target, installed)
	if err != nil || len(plan.Steps) != 2 || plan.Steps[1].Action != "update" || plan.Steps[1].Package.Name != "editor" || !slices.Equal(plan.Affected, []string{"toolbar"}) {
		t.Fatal(plan, err)
	}
	// 不能为了满足依赖擅自切换已安装包的来源。
	other := installed["editor"]
	other.Source.RepositoryID = uuid.NewString()
	installed["editor"] = other
	plan, err = s.Plan(t.Context(), target, installed)
	if err != nil || len(plan.Steps) != 0 || len(plan.Blockers) != 1 || plan.Blockers[0].Code != "PLUGIN_DEPENDENCY_VERSION_MISMATCH" {
		t.Fatal(plan, err)
	}
}

func TestManifestContract(t *testing.T) {
	for _, bad := range []string{"fs", "node_modules", "@a/.x", "@a/A", "@x/", "../relative", "-flag"} {
		if ValidName(bad) {
			t.Errorf("accepted invalid name %q", bad)
		}
	}
	for _, bad := range []string{"ftp://example.org/plugins", "https://user@example.org/plugins", "https://example.org/plugins#hash"} {
		if _, ok := repositoryURL(bad); ok {
			t.Errorf("accepted invalid repository %q", bad)
		}
	}
	for _, bad := range []string{"1", "1.0.0-", "1.0.0-00", "9007199254740992.0.0"} {
		if validVersion(bad) {
			t.Errorf("accepted invalid version %q", bad)
		}
	}
	app := example("app", "1.0.0", map[string]string{"app": "*"})
	if app.Package.Validate() == nil {
		t.Error("self dependency accepted")
	}
	if err := validate([]plugin{{"different", []release{example("app", "1.0.0", nil)}}}); err == nil {
		t.Error("different package names accepted")
	}
}

func TestPlannedActivationFollowsOnlyRequiredDependencies(t *testing.T) {
	s, _ := openCatalog(t)
	app := example("app", "2.0.0", map[string]string{"reuse": "*", "upgrade": "^2", "unrelated": "*"})
	app.Package.Nexus.Kind = "application"
	addon := example("addon", "1.0.0", nil)
	addon.Package.Nexus.RequiredFor = []string{"app"}
	repo := insertCatalog(t, s, []plugin{
		{"app", []release{app}}, {"addon", []release{addon}},
		{"upgrade", []release{example("upgrade", "2.0.0", map[string]string{"child": "*"})}},
		{"child", []release{example("child", "1.0.0", nil)}},
	})
	installed := map[string]Installed{}
	for _, name := range []string{"app", "reuse", "unrelated", "upgrade"} {
		pkg := example(name, "1.0.0", nil).Package
		installed[name] = Installed{Package: pkg, Previous: Previous{
			Source: Source{"repository", repo, name, pkg.Version}, Version: pkg.Version, Enabled: name == "unrelated",
		}}
	}
	target := Source{"repository", repo, "app", app.Package.Version}
	for _, enabled := range []bool{false, true} {
		if enabled {
			delete(installed, "app")
		}
		plan, err := s.Plan(t.Context(), target, installed)
		if err != nil || len(plan.Steps) != 6 {
			t.Fatal(plan, err)
		}
		for _, step := range plan.Steps {
			want := enabled || step.Package.Name == "unrelated"
			if step.Enabled != want {
				t.Errorf("target enabled=%t: %s %s enabled=%t", enabled, step.Action, step.Package.Name, step.Enabled)
			}
		}
	}
}

func TestEnabledConsumerRequiresTheSameDependenciesOnReuseAndUpdate(t *testing.T) {
	s, _ := openCatalog(t)
	provider := example("provider", "1.0.0", nil).Package
	middle := example("middle", "1.0.0", map[string]string{"provider": "*"}).Package
	repo := insertCatalog(t, s, []plugin{
		{"root", []release{
			example("root", "1.1.0", map[string]string{"middle": "^1"}),
			example("root", "2.0.0", map[string]string{"middle": "^2"}),
		}},
		{"middle", []release{example("middle", "2.0.0", middle.Nexus.DependsOn)}},
	})
	installed := map[string]Installed{}
	for _, pkg := range []Manifest{example("root", "1.0.0", map[string]string{"middle": "^1"}).Package, middle, provider} {
		installed[pkg.Name] = Installed{Package: pkg, Previous: Previous{
			Source: Source{"repository", repo, pkg.Name, pkg.Version}, Version: pkg.Version, Enabled: pkg.Name == "middle",
		}}
	}
	for target, action := range map[string]string{"1.1.0": "reuse", "2.0.0": "update"} {
		plan, err := s.Plan(t.Context(), Source{"repository", repo, "root", target}, installed)
		if err != nil || len(plan.Steps) != 3 || plan.Steps[1].Action != action {
			t.Fatal(plan, err)
		}
		if !plan.Steps[0].Enabled || !plan.Steps[1].Enabled || plan.Steps[2].Enabled {
			t.Fatalf("wrong enabled state on %s: %+v", action, plan.Steps)
		}
	}
}

func TestLabelUTF16Limit(t *testing.T) {
	for _, label := range []string{strings.Repeat("a", 128), strings.Repeat("界", 128), strings.Repeat("📦", 64)} {
		if !validLabel(label) || validLabel(label+"a") {
			t.Errorf("expected a 128-unit limit for %q", label)
		}
	}
	if validLabel(" leading") || validLabel("trailing ") {
		t.Error("accepted a label requiring trimming")
	}
}

func TestManifestRangeLimits(t *testing.T) {
	for _, limit := range []struct{ valid, invalid string }{
		{strings.Repeat("1||", 31) + "1", strings.Repeat("1||", 32) + "1"},
		{"1" + strings.Repeat(" ", 510) + "2", "1" + strings.Repeat(" ", 511) + "2"},
	} {
		if !validRange(limit.valid) || validRange(limit.invalid) {
			t.Fatalf("unexpected range boundary at %d bytes", len(limit.valid))
		}
	}
}

func TestManifestRanges(t *testing.T) {
	raw, err := os.ReadFile("testdata/ranges.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases map[string][]string
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for group, constraints := range cases {
		for _, constraint := range constraints {
			peer := example("consumer", "1.0.0", nil).Package
			peer.PeerDependencies["nexus-terminal"] = constraint
			plugin := example("consumer", "1.0.0", map[string]string{"provider": constraint}).Package
			for _, m := range []Manifest{peer, plugin} {
				if (m.Validate() == nil) != (group == "accepted") {
					t.Errorf("expected %q to be %s", constraint, group)
				}
			}
		}
	}
}

func TestInvalidRangeDoesNotBreakCatalog(t *testing.T) {
	s, mux := openCatalog(t)
	good := example("valid", "1.0.0", nil)
	id := insertCatalog(t, s, []plugin{{"valid", []release{good}}})
	bad := example("valid", "2.0.0", map[string]string{"provider": "!=1.0.0"})
	broken := []plugin{{"valid", []release{good, bad}}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(broken)
	}))
	defer server.Close()
	if _, err := s.DB.Exec("UPDATE repositories SET url=? WHERE id=?", server.URL, id); err != nil {
		t.Fatal(err)
	}
	w := request(mux, "POST", "/repositories/"+id+"/refresh", "")
	if w.Code != 502 || !strings.Contains(w.Body.String(), errInvalid.Error()) {
		t.Fatal(w.Code, w.Body)
	}
	// A failed refresh leaves the last known good catalog intact.
	all, err := s.snapshot(t.Context())
	if err != nil || len(all.plugins["valid"]) != 1 {
		t.Fatal(err, all)
	}
	raw, err := json.Marshal(broken)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec("UPDATE repositories SET catalog=? WHERE id=?", raw, id); err != nil {
		t.Fatal(err)
	}
	insertCatalog(t, s, []plugin{{"other", []release{example("other", "1.0.0", nil)}}})
	w = request(mux, "GET", "/plugins", "")
	var result struct{ Items []plugin }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || len(result.Items) != 2 ||
		result.Items[0].ID != "other" || result.Items[1].ID != "valid" || len(result.Items[1].Versions) != 1 ||
		result.Items[1].Versions[0].Package.Version != good.Package.Version {
		t.Fatal(w.Code, w.Body)
	}
}
