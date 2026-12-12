package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/0honus0/nexus-terminal/internal/catalog"
	"github.com/google/uuid"
)

// Run on Linux with a local Docker daemon. Both the package repository and
// container are restricted to loopback. The volume is private to this test.
func TestNativeImage(t *testing.T) {
	image := os.Getenv("NEXUS_TEST_IMAGE")
	if image == "" {
		t.Skip("set NEXUS_TEST_IMAGE to test all plugins in a local Docker image")
	}
	repoURL := packageRepository(t)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	index := packageIndex(t)
	if len(index) != 10 {
		t.Fatalf("expected ten packages, got %d", len(index))
	}
	name := "nexus-test-" + uuid.NewString()
	cmd := exec.CommandContext(ctx, "docker", "run", "--rm", "--pull=never", "--name", name, "--network=host",
		"--volume", "/app/data", "-e", "PORT=0", "-e", "HOST=127.0.0.1", image)
	stdout, err := cmd.StdoutPipe()
	must(t, err)
	cmd.Stderr = os.Stderr
	must(t, cmd.Start())
	defer func() {
		stop, done := context.WithTimeout(context.Background(), 20*time.Second)
		defer done()
		if err := exec.CommandContext(stop, "docker", "stop", "-t", "10", name).Run(); err != nil {
			_ = exec.CommandContext(stop, "docker", "rm", "-fv", name).Run()
			t.Error(err)
		}
		if err := cmd.Wait(); err != nil {
			t.Error(err)
		}
	}()
	var ready struct{ Msg, Origin string }
	must(t, json.NewDecoder(stdout).Decode(&ready))
	if ready.Msg != "HTTP_LISTENING" || !strings.HasPrefix(ready.Origin, "http://127.0.0.1:") {
		t.Fatal(ready)
	}
	var c device
	c.connect(t, &hostProcess{origin: ready.Origin}, true)
	var repo catalog.Repository
	c.call(t, "POST", marketBase+"/repositories", encode(t, map[string]string{"url": repoURL}), 201, &repo)
	installed := map[string]bool{}
	for _, item := range index {
		if installed[item.ID] {
			continue
		}
		if len(item.Versions) != 1 {
			t.Fatalf("expected one release of %s", item.ID)
		}
		target := catalog.Source{Kind: "repository", PluginID: item.ID, RepositoryID: repo.ID, Version: item.Versions[0].Package.Version}
		var plan catalog.Plan
		c.call(t, "POST", manager+"/install-plan", encode(t, target), 200, &plan)
		if len(plan.Blockers) != 0 || len(plan.Steps) == 0 {
			t.Fatalf("blocked installation: %+v", plan)
		}
		nativeOperation(t, &c, "POST", manager+"/install", map[string]any{"plan": plan}, "")
		for _, step := range plan.Steps {
			installed[step.Package.Name] = true
		}
	}
	if len(installed) != len(index) {
		t.Fatalf("only %d of %d plugins installed", len(installed), len(index))
	}
	const layouts = "/api/plugins/%40nexus-terminal%2Fworkspace/layouts/"
	const layout = `{"version":4,"locked":true,"dock":{"grid":{"width":640,"height":480,"orientation":"HORIZONTAL","root":{"type":"branch","data":[]}},"panels":{}}}`
	c.call(t, "PUT", layouts+"wide", layout, 204, nil)
	exerciseFavorites(t, &c)
	checkLayout := func() {
		t.Helper()
		var saved struct{ Layout struct{ Locked bool } }
		c.call(t, "GET", layouts+"wide", "", 200, &saved)
		if !saved.Layout.Locked {
			t.Fatal("missing workspace layout")
		}
	}
	checkLayout()
	const workspace = manager + "/plugins/%40nexus-terminal%2Fworkspace"
	var impact struct{ Revision string }
	c.call(t, "GET", workspace+"/runtime-impact", "", 200, &impact)
	nativeOperation(t, &c, "PATCH", workspace, map[string]any{"enabled": false, "impactRevision": impact.Revision}, "")
	c.call(t, "GET", layouts+"wide", "", 404, nil)
	fileFavorites(t, &c, "GET", "", "", 1)
	nativeOperation(t, &c, "PATCH", workspace, map[string]bool{"enabled": true}, "")
	checkLayout()
}
