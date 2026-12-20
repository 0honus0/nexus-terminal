package integration_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestPasskeyLogin(t *testing.T) {
	path := os.Getenv("NEXUS_TEST_PASSKEY_CATALOG")
	if path == "" {
		t.Skip("set NEXUS_TEST_PASSKEY_CATALOG to the trusted local package-all catalog")
	}
	if runtime.GOOS != "linux" {
		t.Skip("native passkey fixture requires Linux")
	}
	t.Setenv("NEXUS_TEST_CATALOG", path)
	repo := packageRepository(t)
	root := filepath.Join("..", "..")
	dir := t.TempDir()
	buildContext, stopBuild := context.WithTimeout(t.Context(), time.Minute)
	defer stopBuild()
	build := exec.CommandContext(buildContext, "pnpm", "exec", "vite", "build", "--outDir", filepath.Join(dir, "dist", "frontend"))
	build.Dir = root
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building host frontend: %v\n%s", err, output)
	}
	var h hostProcess
	h.start(t, dir)
	var client device
	client.connect(t, &h, true)
	var source struct{ ID string }
	client.call(t, "POST", marketBase+"/repositories", encode(t, map[string]string{"url": repo}), 201, &source)
	installPackage(t, &client, source.ID, "@nexus-terminal/passkey")
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	// WebAuthn requires a domain as relying party ID; keep the listener on loopback.
	origin := strings.Replace(h.origin, "127.0.0.1", "localhost", 1)
	cmd := exec.CommandContext(ctx, "node", "../plugin/plugins/passkey/tests/browser.mjs", origin)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "NEXUS_FIXTURE_LOGIN="+fixtureLogin)
	cmd.WaitDelay = 3 * time.Second
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("passkey login failed: %v\n%s", err, output)
	}
	must(t, h.cmd.Process.Signal(syscall.SIGTERM))
	must(t, h.cmd.Wait())
}
