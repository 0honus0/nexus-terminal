package main

import (
	"io/fs"
	"path/filepath"
	"testing"
)

// Count the files retained by the installer, excluding the download cache,
// database and filesystem block rounding. Reflinks can reduce physical usage.
func TestNativeFootprint(t *testing.T) {
	if len(packageIndex(t)) != 10 {
		t.Skip("requires the complete local catalog")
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
		libraries, copies  int
	}
	sample := func(label string) usage {
		t.Helper()
		var used usage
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
					used.copies++
				} else {
					used.originals += info.Size()
					if entry.Name() == "backend.so" {
						used.libraries++
					}
				}
				return nil
			}))
		}
		t.Logf("%s: packages=%d bytes (%d libraries), shadows=%d bytes (%d copies)", label, used.originals, used.libraries, used.shadows, used.copies)
		return used
	}
	restart := func(label string, want int) usage {
		t.Helper()
		h.crash(t)
		h.start(t, dir)
		used := sample(label)
		if used.libraries != want || used.copies != want {
			t.Fatalf("expected %d active backends, got %+v", want, used)
		}
		c.connect(t, &h, false)
		c.call(t, "GET", "/api/plugins/%40nexus-terminal%2Fworkspace/layouts/compact", "", 200, nil)
		return used
	}
	installPackage(t, &c, source.ID, "@nexus-terminal/workspace")
	restart("workspace", 6)
	for _, name := range []string{"remote-desktop", "passkey", "oidc", "theme"} {
		installPackage(t, &c, source.ID, "@nexus-terminal/"+name)
	}
	initial := restart("full", 9)
	for range 3 {
		var impact struct{ Revision string }
		c.call(t, "GET", manager+"/plugins/%40nexus-terminal%2Fssh/runtime-impact", "", 200, &impact)
		nativeOperation(t, &c, "POST", manager+"/reload", map[string]string{"pluginId": "@nexus-terminal/ssh", "impactRevision": impact.Revision}, "")
	}
	if used := sample("after three SSH reloads"); used.originals != initial.originals || used.shadows <= initial.shadows {
		t.Fatalf("expected additional shadows only, got %+v", used)
	}
	if used := restart("restarted", 9); used != initial {
		t.Fatalf("unexpected footprint after restart: %+v, want %+v", used, initial)
	}
}
