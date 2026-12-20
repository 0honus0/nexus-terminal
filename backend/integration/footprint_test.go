package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/0honus0/nexus-terminal/backend/internal/plugin/catalog"
)

type installedUsage struct {
	originals, shadows int64
	libraries          int
	copies             map[string]fs.FileInfo
}

func sampleInstallation(t *testing.T, dir, label string) installedUsage {
	t.Helper()
	used := installedUsage{copies: make(map[string]fs.FileInfo)}
	for _, folder := range []string{"packages", ".shadow"} {
		must(t, filepath.WalkDir(filepath.Join(dir, folder), func(path string, entry fs.DirEntry, err error) error {
			if err != nil || !entry.Type().IsRegular() {
				return err
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			if folder == ".shadow" {
				used.shadows += info.Size()
				used.copies[path] = info
			} else {
				used.originals += info.Size()
				if entry.Name() == "backend.so" {
					used.libraries++
				}
			}
			return nil
		}))
	}
	t.Logf("%s: packages=%d bytes (%d libraries), shadows=%d bytes (%d copies)", label, used.originals, used.libraries, used.shadows, len(used.copies))
	return used
}

// Count the files retained by the installer, excluding the download cache,
// database and filesystem block rounding. Reflinks can reduce physical usage.
func TestNativeFootprint(t *testing.T) {
	if !slices.ContainsFunc(packageIndex(t), func(item localPackage) bool { return item.ID == "@nexus-terminal/remote-desktop" }) {
		t.Skip("requires the remote desktop plugin in addition to the workspace")
	}
	dir := t.TempDir()
	var h hostProcess
	var c device
	h.start(t, dir)
	c.connect(t, &h, true)
	var source struct{ ID string }
	c.call(t, "POST", marketBase+"/repositories", encode(t, map[string]string{"url": packageRepository(t)}), 201, &source)

	const layout = "/api/plugins/%40nexus-terminal%2Fworkspace/layouts/compact"
	restart := func(label string, want int) installedUsage {
		t.Helper()
		h.crash(t)
		h.start(t, dir)
		used := sampleInstallation(t, dir, label)
		if used.libraries != want || len(used.copies) != want {
			t.Fatalf("%s: expected one shadow for each of %d backends", label, want)
		}
		c.connect(t, &h, false)
		c.call(t, "GET", layout, "", 200, nil)
		return used
	}
	workspace := installPackage(t, &c, source.ID, "@nexus-terminal/workspace")
	restart("workspace", nativeBackends(workspace))
	all := installCatalog(t, &c, source.ID, workspace)
	const sshToolsID = "@nexus-terminal/ssh-tools"
	const sshToolsRecord = manager + "/plugins/%40nexus-terminal%2Fssh-tools"
	dependents := catalog.Affected([]string{sshToolsID}, all)
	libraries, replacements := 0, 0
	for id, item := range all {
		if item.Package.Nexus.Entry.Backend != "" {
			libraries++
			if id == sshToolsID || slices.Contains(dependents, id) {
				replacements++
			}
		}
	}
	initial := restart("full", libraries)
	// Stopping SSH Tools withdraws its consumers. Starting the same build should
	// reuse the idle images without staging any replacements.
	check := func(label string, status int) {
		t.Helper()
		c.call(t, "GET", layout, "", status, nil)
		c.call(t, "GET", fileManagerPath+"/preferences", "", status, nil)
		c.call(t, "GET", "/api/plugins/%40nexus-terminal%2Fdesktop-tools/modes", "", 200, nil)
		c.call(t, "GET", connectionsPath+"/catalog", "", 200, nil)
		c.call(t, "GET", credentialsPath, "", 200, nil)
		got := sampleInstallation(t, dir, label)
		if got.originals != initial.originals || got.libraries != initial.libraries ||
			got.shadows != initial.shadows || !maps.EqualFunc(got.copies, initial.copies, os.SameFile) {
			t.Fatalf("%s: expected the same shadow files and unchanged packages", label)
		}
	}
	disable := func() {
		t.Helper()
		var impact struct {
			Revision   string
			Dependents []string
		}
		c.call(t, "GET", sshToolsRecord+"/runtime-impact", "", 200, &impact)
		if !slices.Equal(impact.Dependents, dependents) {
			t.Fatalf("SSH Tools dependents: got %v, want %v", impact.Dependents, dependents)
		}
		nativeOperation(t, &c, "PATCH", sshToolsRecord, map[string]any{"enabled": false, "impactRevision": impact.Revision}, "")
	}
	enable := func(wantError string) {
		t.Helper()
		nativeOperation(t, &c, "PATCH", sshToolsRecord, map[string]bool{"enabled": true}, wantError)
	}
	for i := 1; i <= 10; i++ {
		disable()
		check(fmt.Sprintf("SSH Tools disabled %d", i), 404)
		enable("")
		check(fmt.Sprintf("SSH Tools enabled %d", i), 200)
	}

	// A cached image cannot substitute for a missing installed package.
	// The failed attempt must leave the graph stopped and the images reusable.
	disable()
	sshTools := installedPackageDir(t, dir, sshToolsID)
	held := filepath.Join(dir, "held-ssh-tools")
	must(t, os.Rename(sshTools, held))
	enable("MARKETPLACE_PACKAGE_MISSING")
	must(t, os.Rename(held, sshTools))
	check("failed to enable SSH Tools", 404)
	enable("")
	check("SSH Tools recovered", 200)
	// An in-place package replacement must stage all affected backends
	// before committing. Repeat with identical bytes to exercise both slots.
	var pool installedUsage
	for i := 1; i <= 4; i++ {
		installPackage(t, &c, source.ID, sshToolsID)
		c.call(t, "GET", layout, "", 200, nil)
		got := sampleInstallation(t, dir, fmt.Sprintf("SSH Tools replacement %d", i))
		if len(got.copies) != libraries+replacements || got.originals != initial.originals {
			t.Fatal("expected a second image only for SSH Tools and its consumers")
		}
		if i == 1 {
			pool = got
		} else if got.shadows != pool.shadows || !maps.EqualFunc(got.copies, pool.copies, os.SameFile) {
			t.Fatal("identical replacement grew or changed the shadow pool")
		}
	}
	if used := restart("restarted", libraries); used.originals != initial.originals || used.shadows != initial.shadows {
		t.Fatal("unexpected footprint after restart")
	}
}

func installedPackageDir(t *testing.T, dir, id string) string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, "packages", "*", "package.json"))
	must(t, err)
	for _, path := range paths {
		data, err := os.ReadFile(path)
		must(t, err)
		var pkg struct{ Name string }
		must(t, json.Unmarshal(data, &pkg))
		if pkg.Name == id {
			return filepath.Dir(path)
		}
	}
	t.Fatalf("missing installed package %s", id)
	return ""
}

// Serve the real distributions and one planning-only file manager candidate
// that requires a version of ssh-tools missing from the local catalog.
func fileImpactRepository(t *testing.T) string {
	t.Helper()
	base := strings.TrimSuffix(packageRepository(t), "catalog.json")
	index := packageIndex(t)
	for i, item := range index {
		for _, v := range item.Versions {
			for k, dist := range v.Distributions {
				v.Distributions[k].Tarball = base + filepath.Base(dist.Tarball)
			}
		}
		if item.ID == fileManagerID {
			candidate := item.Versions[0]
			candidate.Package.Version = brokenVersion
			candidate.Package.Nexus.DependsOn = maps.Clone(candidate.Package.Nexus.DependsOn)
			candidate.Package.Nexus.DependsOn["@nexus-terminal/ssh-tools"] = brokenVersion
			index[i].Versions = append(item.Versions, candidate)
		}
	}
	body := encode(t, index)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /catalog.json", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, body)
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server.URL + "/catalog.json"
}

// A rejected upgrade, a disabled provider, a missing package and a killed
// process have different failure boundaries. Check each from the same client.
func TestNativeFileManagerImpact(t *testing.T) {
	if !slices.ContainsFunc(packageIndex(t), func(item localPackage) bool { return item.ID == "@nexus-terminal/remote-desktop" }) {
		t.Skip("requires the remote desktop plugin in addition to the workspace")
	}
	dir := t.TempDir()
	var h hostProcess
	var c device
	h.start(t, dir)
	c.connect(t, &h, true)
	repo := fileImpactRepository(t)
	var source catalog.Repository
	c.call(t, "POST", marketBase+"/repositories", encode(t, map[string]string{"url": repo}), 201, &source)
	const workspace = "@nexus-terminal/workspace"
	steps := installPackage(t, &c, source.ID, workspace)
	if slices.ContainsFunc(steps, func(step catalog.Step) bool { return step.Package.Name == fileManagerID }) {
		t.Fatal("installing the workspace pulled in the optional file manager")
	}
	installPackage(t, &c, source.ID, "@nexus-terminal/remote-desktop")
	check := func(status int) {
		t.Helper()
		c.call(t, "GET", fileManagerPath+"/preferences", "", status, nil)
		c.call(t, "GET", workspacePath+"/layouts/compact", "", 200, nil)
		c.call(t, "GET", "/api/plugins/%40nexus-terminal%2Fdesktop-tools/modes", "", 200, nil)
		c.call(t, "GET", connectionsPath+"/catalog", "", 200, nil)
	}
	check(404)
	addFiles := func() {
		t.Helper()
		for _, step := range installPackage(t, &c, source.ID, fileManagerID) {
			if step.Package.Name != fileManagerID && step.Action != "reuse" {
				t.Fatalf("unexpected change while installing files: %+v", step)
			}
		}
		check(200)
	}
	addFiles()
	// The candidate requires a newer version of ssh-tools.
	var plan catalog.Plan
	target := catalog.Source{Kind: "repository", RepositoryID: source.ID, PluginID: fileManagerID, Version: brokenVersion}
	c.call(t, "POST", manager+"/install-plan", encode(t, target), 200, &plan)
	if len(plan.Steps) != 0 || len(plan.Blockers) != 1 || plan.Blockers[0].Code != "PLUGIN_DEPENDENCY_VERSION_MISMATCH" ||
		!slices.Equal(plan.Blockers[0].Path, []string{fileManagerID, "@nexus-terminal/ssh-tools"}) {
		t.Fatalf("expected conflict before downloading or registering the candidate, got %+v", plan)
	}
	check(200)
	var impact struct {
		Revision   string
		Dependents []string
	}
	c.call(t, "GET", fileManagerRecord+"/runtime-impact", "", 200, &impact)
	if len(impact.Dependents) != 0 {
		t.Fatalf("unexpected file manager dependents %q", impact.Dependents)
	}
	nativeOperation(t, &c, "PATCH", fileManagerRecord, map[string]any{"enabled": false, "impactRevision": impact.Revision}, "")
	check(404)
	nativeOperation(t, &c, "PATCH", fileManagerRecord, map[string]bool{"enabled": true}, "")
	check(200)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ws := c.subscribe(t, ctx, marketID, "marketplace.frontends")
	before := snapshot[[]struct{ PluginID string }](t, ctx, ws, "marketplace.frontends")
	h.crash(t)
	if _, _, err := ws.Read(ctx); err == nil || ctx.Err() != nil {
		t.Fatal("host crash did not promptly disconnect the subscriber")
	}
	c.http.CloseIdleConnections()
	// Simulate damage in a disposable installation while the process is down.
	must(t, os.Rename(installedPackageDir(t, dir, fileManagerID), filepath.Join(dir, "held-provider")))
	h.start(t, dir)
	c.connect(t, &h, false)
	check(404)
	var provider struct {
		Enabled bool
		Issue   string
	}
	c.call(t, "GET", fileManagerRecord, "", 200, &provider)
	if !provider.Enabled || provider.Issue != "MARKETPLACE_PACKAGE_MISSING" {
		t.Fatalf("lost enabled intent or missing-package diagnostic %+v", provider)
	}
	var consumer struct {
		Enabled bool
		Blocked *catalog.Issue
		Runtime struct{ Runtime string }
	}
	c.call(t, "GET", manager+"/plugins/%40nexus-terminal%2Fworkspace", "", 200, &consumer)
	if !consumer.Enabled || consumer.Blocked != nil || consumer.Runtime.Runtime != "running" {
		t.Fatalf("incorrect consumer state %+v", consumer)
	}
	// Repair only the damaged package via the public install operation.
	addFiles()
	recovered, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ws = c.subscribe(t, recovered, marketID, "marketplace.frontends")
	after := snapshot[[]struct{ PluginID string }](t, recovered, ws, "marketplace.frontends")
	if !slices.Equal(before, after) {
		t.Fatalf("frontend set changed after repair: %v -> %v", before, after)
	}
}
