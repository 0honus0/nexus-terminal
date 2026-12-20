package integration_test

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/0honus0/nexus-terminal/backend/internal/plugin/catalog"
)

// Run a production binary rather than reporting the size and RSS of a test binary.
func (h *hostProcess) startBundled(t *testing.T, exe, dir string) float64 {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, exe)
	cmd.Dir = dir
	cmd.Env = []string{"HOST=127.0.0.1", "PORT=0", "DATA_DIRECTORY=" + dir, "GOMAXPROCS=3", "HOME=" + dir, "TMPDIR=" + dir}
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	must(t, err)
	boot := time.Now()
	must(t, cmd.Start())
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})
	var ready struct{ Msg, Origin string }
	must(t, json.NewDecoder(out).Decode(&ready))
	elapsed := time.Since(boot)
	if ready.Msg != "HTTP_LISTENING" || !strings.HasPrefix(ready.Origin, "http://127.0.0.1:") {
		t.Fatal(ready)
	}
	go io.Copy(io.Discard, out)
	h.origin, h.cmd = ready.Origin, cmd
	return float64(elapsed.Microseconds()) / 1000
}

func (h *hostProcess) stopBundled(t *testing.T) {
	t.Helper()
	must(t, h.cmd.Process.Signal(os.Interrupt))
	must(t, h.cmd.Wait())
}

type footprint struct {
	Scenario                     string
	Installed                    []string
	HostBytes, HostGzipBytes     int64
	DownloadBytes, UnpackedBytes int64
	PackageBytes, ShadowBytes    int64
	Libraries                    int
	StartupMS                    float64
	Browser                      json.RawMessage
}

// Measure only the platform selected by the running host. A catalog may
// contain multiple architectures even when all releases have one version.
func (f *footprint) countArchive(t *testing.T, dist catalog.Distribution) {
	t.Helper()
	file, err := os.Open(filepath.Join(filepath.Dir(os.Getenv("NEXUS_TEST_CATALOG")), filepath.Base(dist.Tarball)))
	must(t, err)
	defer file.Close()
	info, err := file.Stat()
	must(t, err)
	f.DownloadBytes += info.Size()
	reader, err := gzip.NewReader(file)
	must(t, err)
	defer reader.Close()
	archive := tar.NewReader(reader)
	for {
		hdr, err := archive.Next()
		if err == io.EOF {
			break
		}
		must(t, err)
		if hdr.Typeflag == tar.TypeReg {
			f.UnpackedBytes += hdr.Size
		}
	}
}

// The installed versions and backend states come from the public management API.
func (f *footprint) inventory(t *testing.T, c *device, dir string, planned map[string]catalog.Step) {
	t.Helper()
	var response struct {
		Items []struct {
			PluginID, Version   string
			Enabled, HasBackend bool
			Issue               *string
			Blocked             *catalog.Issue
			Runtime             struct{ Runtime string }
		}
	}
	c.call(t, "GET", manager+"/plugins", "", 200, &response)
	f.Installed = []string{}
	if len(response.Items) != len(planned) {
		t.Fatal("installed set differs from confirmed plans")
	}
	for _, row := range response.Items {
		if !row.Enabled || row.Issue != nil || row.Blocked != nil || row.HasBackend && row.Runtime.Runtime != "running" {
			t.Fatal("inactive package", row.PluginID)
		}
		f.Installed = append(f.Installed, row.PluginID+"@"+row.Version)
		if row.HasBackend {
			f.Libraries++
		}
		step, ok := planned[row.PluginID]
		if !ok || step.Package.Version != row.Version || step.Distribution == nil {
			t.Fatal("missing confirmed release", row.PluginID)
		}
		f.countArchive(t, *step.Distribution)
	}
	slices.Sort(f.Installed)
	usage := sampleInstallation(t, dir, f.Scenario)
	if len(usage.copies) != f.Libraries || usage.libraries != f.Libraries {
		t.Fatal("unexpected library count after restart")
	}
	f.PackageBytes, f.ShadowBytes = usage.originals, usage.shadows
}

// Opt in separately from the native integration suite. Keep measurements
// comparable by using fresh data directories, browser profiles and processes.
func TestPluginFootprintMatrix(t *testing.T) {
	path := os.Getenv("NEXUS_FOOTPRINT_OUT")
	if path == "" {
		t.Skip("set NEXUS_FOOTPRINT_OUT for the bundled host and Chromium benchmark")
	}
	if os.Getenv("NEXUS_TEST_CATALOG") == "" || os.Getenv("NEXUS_TEST_HOST") == "" {
		t.Fatal("NEXUS_TEST_CATALOG and NEXUS_TEST_HOST are required")
	}
	// Require the official baseline even if a workspace-only catalog is valid.
	index := packageIndex(t)
	versions := make(map[string]string, len(index))
	for _, item := range index {
		if len(item.Versions) != 1 {
			t.Fatalf("expected one local release of %s", item.ID)
		}
		versions[item.ID] = item.Versions[0].Package.Version
	}
	for _, name := range []string{"workspace", "connections", "credentials", "ssh-tools", "file-manager", "oidc", "passkey", "desktop-tools", "remote-desktop", "theme"} {
		if versions["@nexus-terminal/"+name] == "" {
			t.Fatalf("incomplete official catalog, missing %s", name)
		}
	}
	exe, err := filepath.Abs(os.Getenv("NEXUS_TEST_HOST"))
	must(t, err)
	binary, err := os.ReadFile(exe)
	must(t, err)
	zipped, err := os.CreateTemp(t.TempDir(), "host-*.gz")
	must(t, err)
	defer zipped.Close()
	zw := gzip.NewWriter(zipped)
	_, err = zw.Write(binary)
	must(t, err)
	must(t, zw.Close())
	zipInfo, err := zipped.Stat()
	must(t, err)
	report := struct {
		Platform, HostSHA256 string
		Rows                 []footprint
	}{Platform: runtime.GOOS + "/" + runtime.GOARCH, HostSHA256: fmt.Sprintf("%x", sha256.Sum256(binary))}
	peer := filepath.Join(t.TempDir(), "peer")
	build := exec.CommandContext(t.Context(), "go", "build", "-mod=readonly", "-buildvcs=false", "-o", peer, "./server")
	build.Dir = filepath.Join("testdata", "ssh")
	if log, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building loopback peer: %v %s", err, log)
	}
	fixture := exec.CommandContext(t.Context(), peer)
	fixture.Env = append(os.Environ(), "NEXUS_TEST_EVENTS=1")
	out, err := fixture.StdoutPipe()
	must(t, err)
	must(t, fixture.Start())
	t.Cleanup(func() { _ = fixture.Process.Kill(); _ = fixture.Wait() })
	var local json.RawMessage
	must(t, json.NewDecoder(out).Decode(&local))
	go io.Copy(io.Discard, out)
	repo := packageRepository(t)
	for _, name := range []string{"empty", "terminal", "terminal-files", "all", "terminal-files-prefetch"} {
		if !t.Run(name, func(t *testing.T) {
			f := footprint{Scenario: name, HostBytes: int64(len(binary)), HostGzipBytes: zipInfo.Size()}
			dir := t.TempDir()
			var h hostProcess
			var c device
			h.startBundled(t, exe, dir)
			c.connect(t, &h, true)
			planned := make(map[string]catalog.Step)
			input := map[string]any{"owner": json.RawMessage(fixtureLogin), "peer": local}
			if name != "empty" {
				var source catalog.Repository
				c.call(t, "POST", marketBase+"/repositories", encode(t, map[string]string{"url": repo}), 201, &source)
				targets := []string{"@nexus-terminal/workspace"}
				if name == "all" {
					for _, item := range index {
						targets = append(targets, item.ID)
					}
				} else if name == "terminal" {
					// The browser tests dynamic installation after taking its final sample.
					input["fileTarget"] = catalog.Source{
						Kind: "repository", RepositoryID: source.ID, PluginID: fileManagerID, Version: versions[fileManagerID],
					}
				} else {
					targets = append(targets, fileManagerID)
				}
				for _, id := range targets {
					if _, ok := planned[id]; ok {
						continue
					}
					for _, step := range installPackage(t, &c, source.ID, id) {
						if id == "@nexus-terminal/workspace" && step.Package.Name == fileManagerID {
							t.Fatal("workspace installation must not include the optional file manager")
						}
						if step.Action != "reuse" {
							planned[step.Package.Name] = step
						}
					}
				}
			}
			c.http.CloseIdleConnections()
			h.stopBundled(t)
			f.StartupMS = h.startBundled(t, exe, dir)
			c.connect(t, &h, false)
			f.inventory(t, &c, dir, planned)
			c.http.CloseIdleConnections()
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			cmd := exec.CommandContext(ctx, "node", "footprint.mjs", h.origin, fmt.Sprint(h.cmd.Process.Pid), name)
			cmd.Stdin = strings.NewReader(encode(t, input))
			cmd.Stderr = os.Stderr
			output, err := cmd.Output()
			must(t, err)
			if !json.Valid(output) {
				t.Fatal("invalid browser measurement")
			}
			h.stopBundled(t)
			f.Browser = output
			t.Log(encode(t, f))
			report.Rows = append(report.Rows, f)
		}) {
			return
		}
	}
	if len(report.Rows) != 5 {
		t.Fatal("run the full matrix without a subtest filter")
	}
	data, err := json.MarshalIndent(report, "", "  ")
	must(t, err)
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	must(t, err)
	_, err = file.Write(append(data, '\n'))
	must(t, err)
	must(t, file.Close())
}
