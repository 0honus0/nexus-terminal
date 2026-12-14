package host_test

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/0honus0/nexus-terminal/internal/plugin/catalog"
)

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

	type usage struct {
		originals, shadows int64
		libraries          int
		copies             map[string]fs.FileInfo
	}
	sample := func(label string) usage {
		t.Helper()
		used := usage{copies: make(map[string]fs.FileInfo)}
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
	const layout = "/api/plugins/%40nexus-terminal%2Fworkspace/layouts/compact"
	restart := func(label string, want int) usage {
		t.Helper()
		h.crash(t)
		h.start(t, dir)
		used := sample(label)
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
	const sshID = "@nexus-terminal/ssh"
	const sshRecord = manager + "/plugins/%40nexus-terminal%2Fssh"
	dependents := catalog.Affected([]string{sshID}, all)
	libraries, replacements := 0, 0
	for id, item := range all {
		if item.Package.Nexus.Entry.Backend != "" {
			libraries++
			if id == sshID || slices.Contains(dependents, id) {
				replacements++
			}
		}
	}
	initial := restart("full", libraries)
	// Stopping SSH withdraws its consumers. Starting the same build should
	// reuse the idle images without staging any replacements.
	check := func(label string, status int) {
		t.Helper()
		c.call(t, "GET", layout, "", status, nil)
		c.call(t, "GET", fileManagerPath+"/preferences", "", status, nil)
		c.call(t, "GET", "/api/plugins/%40nexus-terminal%2Fremote-desktop/modes", "", status, nil)
		got := sample(label)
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
		c.call(t, "GET", sshRecord+"/runtime-impact", "", 200, &impact)
		if !slices.Equal(impact.Dependents, dependents) {
			t.Fatalf("SSH dependents: got %v, want %v", impact.Dependents, dependents)
		}
		nativeOperation(t, &c, "PATCH", sshRecord, map[string]any{"enabled": false, "impactRevision": impact.Revision}, "")
	}
	enable := func(wantError string) {
		t.Helper()
		nativeOperation(t, &c, "PATCH", sshRecord, map[string]bool{"enabled": true}, wantError)
	}
	for i := 1; i <= 10; i++ {
		disable()
		check(fmt.Sprintf("SSH disabled %d", i), 404)
		enable("")
		check(fmt.Sprintf("SSH enabled %d", i), 200)
	}

	// A cached image cannot substitute for a missing installed package.
	// The failed attempt must leave the graph stopped and the images reusable.
	disable()
	ssh := installedPackageDir(t, dir, sshID)
	held := filepath.Join(dir, "held-ssh")
	must(t, os.Rename(ssh, held))
	enable("MARKETPLACE_PACKAGE_MISSING")
	must(t, os.Rename(held, ssh))
	check("failed to enable SSH", 404)
	enable("")
	check("SSH recovered", 200)
	// An in-place package replacement must stage all affected backends
	// before committing. Repeat with identical bytes to exercise both slots.
	var pool usage
	for i := 1; i <= 4; i++ {
		installPackage(t, &c, source.ID, sshID)
		c.call(t, "GET", layout, "", 200, nil)
		got := sample(fmt.Sprintf("SSH replacement %d", i))
		if len(got.copies) != libraries+replacements || got.originals != initial.originals {
			t.Fatal("expected a second image only for SSH and its consumers")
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
