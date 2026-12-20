package catalog

import (
	"encoding/base64"
	"runtime"
	"strings"
	"testing"

	"github.com/0honus0/nexus-terminal/backend/internal/platform/auth"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/native"
)

func TestFrontendEntrySelection(t *testing.T) {
	browser := example("sample", "1.0.0", nil).Package
	for _, path := range []string{"entry.js", "./entry.mjs", "web/index.JS", "./web/modules/entry.mjs"} {
		browser.Nexus.Entry.Frontend = path
		if !browser.BrowserOnly() || !browser.Matches(Distribution{}) {
			t.Errorf("rejected browser entry %q", path)
		}
	}
	for _, path := range []string{"web/style.css", "web/../main.js", "web/.hidden.js", "web./main.js", "web /main.js",
		"web/a:b.js", "web/a\\b.js", "web/\n.js", strings.Repeat("web/", 33) + "entry.js", strings.Repeat("x", 253) + ".js"} {
		browser.Nexus.Entry.Frontend = path
		mixed := browser
		mixed.Nexus.Entry.Backend = "native/backend.so"
		if browser.BrowserOnly() || browser.Matches(Distribution{}) || mixed.Native() {
			t.Errorf("accepted invalid frontend %q", path)
		}
	}
}

func TestInvalidBrowserEntryBlocksPlan(t *testing.T) {
	s := &Index{}
	app := example("app", "1.0.0", nil)
	app.Package.Nexus.Entry.Frontend = "web/app.css"
	id := insertCatalog(t, s, []Plugin{{"app", []Release{app}}})
	plan, err := s.Plan(t.Context(), Source{"repository", id, "app", "1.0.0"}, nil)
	if err != nil || len(plan.Steps) != 0 || len(plan.Blockers) != 1 || plan.Blockers[0].Code != "PLUGIN_ARTIFACT_UNAVAILABLE" {
		t.Fatal(plan, err)
	}
}

func TestNativeManifestShape(t *testing.T) {
	pkg := example("sample", "1.0.0", nil).Package
	for _, entry := range []Entry{
		{Backend: "native/backend.so"},
		{Backend: "native/backend.so", Frontend: "dist/index.js"},
		{Backend: "native/backend.so", Frontend: "./dist/browser/index.mjs"},
	} {
		pkg.Nexus.Entry = entry
		if !pkg.Native() || pkg.BrowserOnly() || pkg.Supported() != native.Supported() {
			t.Errorf("native entry %+v, supported=%t", entry, pkg.Supported())
		}
	}
	for _, entry := range []Entry{
		{Backend: "./native/backend.so"},
		{Backend: "dist/node/index.js", Frontend: "dist/index.js"},
		{Backend: "native/backend.so", Frontend: "index.js"},
		{Backend: "native/backend.so", Frontend: "native/index.js"},
		{Backend: "native/backend.so", Frontend: "./native/index.js"},
		{Backend: "native/backend.so", Frontend: "dist/../index.js"},
	} {
		pkg.Nexus.Entry = entry
		if pkg.Native() || pkg.BrowserOnly() || pkg.Supported() {
			t.Errorf("accepted invalid entry %+v", entry)
		}
	}
	pkg.Nexus.Entry = Entry{Backend: "native/backend.so"}
	pkg.Nexus.Login = &auth.LoginSpec{ID: "example", Start: "begin", Finish: "end"}
	if pkg.Native() {
		t.Fatal("accepted unsupported authentication provider")
	}
}

func TestDistributionMatching(t *testing.T) {
	browser := example("theme", "1.0.0", nil).Package
	backend := example("core", "1.0.0", nil).Package
	backend.Nexus.Entry = Entry{Backend: "native/backend.so"}
	if !browser.Matches(Distribution{}) || backend.Matches(Distribution{}) {
		t.Fatal("unqualified platform")
	}
	target := Platform{OS: "linux", Arch: runtime.GOARCH, Libc: "glibc", ABI: "1"}
	if browser.Matches(Distribution{Platform: &target}) || backend.Matches(Distribution{Platform: &target}) != native.Supported() {
		t.Fatal("exact target mismatch")
	}
	for _, wrong := range []Platform{
		{OS: "darwin", Arch: runtime.GOARCH, Libc: "glibc", ABI: "1"},
		{OS: "linux", Arch: "other", Libc: "glibc", ABI: "1"},
		{OS: "linux", Arch: runtime.GOARCH, Libc: "musl", ABI: "1"},
		{OS: "linux", Arch: runtime.GOARCH, ABI: "1"},
		{OS: "linux", Arch: runtime.GOARCH, Libc: "glibc"},
		{OS: "linux", Arch: runtime.GOARCH, Libc: "glibc", ABI: "2"},
		{OS: "linux", Arch: runtime.GOARCH, Libc: "glibc", ABI: "1", Node: ">=26"},
	} {
		if backend.Matches(Distribution{Platform: &wrong}) {
			t.Errorf("accepted platform %+v", wrong)
		}
	}
}

func TestIntegrityDigest(t *testing.T) {
	for name, size := range map[string]int{"sha256": 32, "sha384": 48, "sha512": 64} {
		item := Distribution{Integrity: name + "-" + base64.StdEncoding.EncodeToString(make([]byte, size))}
		algo, digest, ok := item.IntegrityDigest()
		if !ok || name != algo || len(digest) != size {
			t.Fatal(name)
		}
	}
	for _, value := range []string{"", "sha512-", "sha256-xyz", "md5-" + base64.StdEncoding.EncodeToString(make([]byte, 16)),
		"sha512-" + base64.StdEncoding.EncodeToString(make([]byte, 48))} {
		if _, _, ok := (Distribution{Integrity: value}).IntegrityDigest(); ok {
			t.Errorf("accepted integrity %q", value)
		}
	}
}

func TestNativeInstallPlan(t *testing.T) {
	s := &Index{}
	core := example("core", "1.0.0", nil)
	core.Package.Nexus.Entry = Entry{Backend: "native/backend.so"}
	match := core.Distributions[0]
	match.Platform = &Platform{OS: "linux", Arch: runtime.GOARCH, Libc: "glibc", ABI: "1"}
	node := match
	node.Platform = &Platform{OS: "linux", Arch: runtime.GOARCH, Libc: "glibc", ABI: "1", Node: ">=26"}
	bad := match
	bad.Integrity = "sha256-invalid"
	core.Distributions = append(core.Distributions, node, bad, match)
	browser := example("app", "1.0.0", map[string]string{"core": "^1"})
	mixed := example("mixed", "1.0.0", nil)
	mixed.Package.Nexus.Entry.Backend = "native/backend.so"
	mixed.Distributions = []Distribution{match}
	ambiguous := example("ambiguous", "1.0.0", nil)
	ambiguous.Package.Nexus.Entry.Backend = "native/backend.so"
	ambiguous.Distributions = []Distribution{match, match}
	repo := insertCatalog(t, s, []Plugin{{"app", []Release{browser}}, {"core", []Release{core}}, {"mixed", []Release{mixed}}, {"ambiguous", []Release{ambiguous}}})
	target := Source{"repository", repo, "app", "1.0.0"}
	plan, err := s.Plan(t.Context(), target, nil)
	if err != nil {
		t.Fatal(err)
	}
	if native.Supported() {
		if len(plan.Steps) != 2 || len(plan.Blockers) != 0 || plan.Steps[0].Package.Name != "core" || plan.Steps[0].Distribution == nil ||
			plan.Steps[0].Distribution.Platform == nil || *plan.Steps[0].Distribution.Platform != *match.Platform || plan.Steps[0].Distribution.Integrity != match.Integrity {
			t.Fatalf("wrong dependency selection %+v", plan)
		}
	} else if len(plan.Steps) != 0 || len(plan.Blockers) != 1 || plan.Blockers[0].Code != "PLUGIN_ARTIFACT_UNAVAILABLE" {
		t.Fatal(plan)
	}

	for _, id := range []string{"mixed", "ambiguous"} {
		p, err := s.Plan(t.Context(), Source{"repository", repo, id, "1.0.0"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		code := "PLUGIN_ARTIFACT_UNAVAILABLE"
		if native.Supported() {
			if id == "mixed" {
				if len(p.Steps) != 1 || len(p.Blockers) != 0 {
					t.Fatal(p)
				}
				continue
			}
			code = "PLUGIN_ARTIFACT_AMBIGUOUS"
		}
		if len(p.Steps) != 0 || len(p.Blockers) != 1 || p.Blockers[0].Code != code {
			t.Fatal(p)
		}
	}
	installed := map[string]Installed{"core": {Package: core.Package, Previous: Previous{Source: Source{"repository", repo, "core", "1.0.0"}, Version: "1.0.0", Revision: "old"}}}
	p, err := s.Plan(t.Context(), target, installed)
	if err != nil {
		t.Fatal(err)
	}
	if native.Supported() {
		if len(p.Steps) != 2 || p.Steps[0].Action != "reuse" || p.Steps[0].Distribution != nil {
			t.Fatal(p)
		}
	} else if len(p.Steps) != 0 || len(p.Blockers) != 1 || p.Blockers[0].Code != "PLUGIN_ARTIFACT_UNAVAILABLE" {
		t.Fatal(p)
	}
}

func TestLoginRequiresDualEntryRegardlessOfPackageName(t *testing.T) {
	m := example("sample", "1.0.0", nil).Package
	m.Nexus.Login = &auth.LoginSpec{ID: "example", Start: "begin", Finish: "end"}
	for _, id := range []string{"@test/login", "@other/custom", "unrelated"} {
		m.Name = id
		m.Nexus.Entry = Entry{Frontend: "web/index.js", Backend: "native/backend.so"}
		if m.Validate() != nil || !m.Native() || m.Supported() != native.Supported() || !m.ValidInstalledEntry() {
			t.Errorf("%s native=%v, supported=%v, installed entry=%v", id, m.Native(), m.Supported(), m.ValidInstalledEntry())
		}
		m.Nexus.Entry = Entry{Frontend: "web/index.js"}
		if m.BrowserOnly() || m.ValidInstalledEntry() {
			t.Errorf("%s browser-only login", id)
		}
		m.Nexus.Entry = Entry{Backend: "native/backend.so"}
		if m.Native() || m.ValidInstalledEntry() {
			t.Errorf("%s backend-only login", id)
		}
	}
}

func TestLoginDeclarationValidation(t *testing.T) {
	m := example("@example/login", "1.0.0", nil).Package
	m.Nexus.Entry = Entry{Frontend: "web/index.js", Backend: "native/backend.so"}
	for _, spec := range []auth.LoginSpec{
		{ID: "password", Start: "begin", Finish: "end"},
		{ID: "invalid/path", Start: "begin", Finish: "end"},
		{ID: "ok", Start: "begin", Finish: "begin"},
		{ID: "ok", Start: "../begin", Finish: "end"},
		{ID: "ok", Start: "begin", Finish: ""},
	} {
		m.Nexus.Login = &spec
		if m.Validate() == nil {
			t.Fatal("invalid login declaration accepted", spec)
		}
	}
}
