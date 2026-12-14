package main

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Run the real CLI entry point in a disposable child. No database, port or
// environment setting from a running developer instance is used.
func TestMain(m *testing.M) {
	if os.Getenv("NEXUS_TEST_CHILD") == "1" {
		os.Args = os.Args[:1]
		main()
		return
	}
	os.Exit(m.Run())
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestCommandConfiguration(t *testing.T) {
	original := os.Args
	defer func() { os.Args = original }()
	os.Args = []string{"nexus", "bad-command"}
	t.Setenv("PORT", "")
	if err := run(); err == nil || err.Error() != "ARGUMENT_INVALID" {
		t.Fatalf("invalid argument: %v", err)
	}
	t.Setenv("PORT", "65536")
	if err := run(); err == nil || err.Error() != "HTTP_PORT_INVALID" {
		t.Fatalf("invalid port: %v", err)
	}
	t.Setenv("PORT", "0")
	t.Setenv("HOST", "127.0.0.1")
	t.Setenv("DATA_DIRECTORY", t.TempDir())
	t.Setenv("PUBLIC_ORIGIN", "https://example.test/path")
	os.Args = os.Args[:1]
	if err := run(); err == nil || err.Error() != "PUBLIC_ORIGIN_INVALID" {
		t.Fatalf("invalid origin: %v", err)
	}
}

func TestHealthcheckAndShutdown(t *testing.T) {
	exe, err := os.Executable()
	must(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe)
	dir := t.TempDir()
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "NEXUS_TEST_CHILD=1", "GORACE=halt_on_error=1", "HOST=127.0.0.1", "PORT=0", "PUBLIC_ORIGIN=", "DATA_DIRECTORY="+dir)
	cmd.Stderr = os.Stderr
	stdout, err := cmd.StdoutPipe()
	must(t, err)
	must(t, cmd.Start())
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	var entry struct{ Msg, Origin string }
	must(t, json.NewDecoder(stdout).Decode(&entry))
	if entry.Msg != "HTTP_LISTENING" || !strings.HasPrefix(entry.Origin, "http://127.0.0.1:") {
		t.Fatalf("unexpected startup event: %+v", entry)
	}
	u, err := url.Parse(entry.Origin)
	must(t, err)
	t.Setenv("HOST", u.Hostname())
	t.Setenv("PORT", u.Port())
	original := os.Args
	defer func() { os.Args = original }()
	os.Args = []string{"nexus", "healthcheck"}
	must(t, run())

	// Windows does not support sending SIGTERM to a child process.
	if runtime.GOOS != "windows" {
		must(t, cmd.Process.Signal(syscall.SIGTERM))
		must(t, cmd.Wait())
	}
}
