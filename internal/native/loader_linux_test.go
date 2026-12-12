//go:build cgo && !android

package native

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T, flags ...string) string {
	t.Helper()
	if !Supported() {
		t.Skip("requires glibc")
	}
	image := filepath.Join(t.TempDir(), "backend.so")
	args := []string{"-shared", "-fPIC", "-I../../sdk/native", "-o", image, "-DMARKER=\"" + image + ".closed\"", "testdata/plugin.c"}
	compiler := os.Getenv("CC")
	if compiler == "" {
		compiler = "cc"
	}
	if out, err := exec.CommandContext(t.Context(), compiler, append(args, flags...)...).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return image
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestShadowLifecycle(t *testing.T) {
	ctx := t.Context()
	source := fixture(t)
	dir := t.TempDir()
	first := Loader{Directory: dir}
	must(t, first.Init(ctx))
	defer first.Close()
	second := Loader{Directory: dir}
	if err := second.Init(ctx); err == nil {
		t.Fatal("shared directory admitted a second owner")
	}
	echo := func(method string, b []byte) ([]byte, error) {
		return append([]byte(method+":"), b...), nil
	}
	exercise := func(lib *Library) {
		t.Helper()
		out, err := lib.Call(ctx, "echo", []byte("中文\x00!"))
		must(t, err)
		if string(out) != "echo:中文\x00!" {
			t.Fatalf("unexpected output %q", out)
		}
	}
	lib, err := first.Open(ctx, source, echo)
	must(t, err)
	exercise(lib)
	if first.Pending() {
		t.Fatal("active library flagged as retired")
	}
	lib.Close()
	lib.Close()
	if _, err := lib.Call(ctx, "echo", nil); !errors.Is(err, errClosed) || !first.Pending() {
		t.Fatalf("retired library: %v", err)
	}
	other, err := first.Open(ctx, source, echo)
	must(t, err)
	exercise(other)
	first.Close()
	if _, err := other.Call(ctx, "echo", nil); !errors.Is(err, errClosed) {
		t.Fatalf("loader did not close active library: %v", err)
	}
	shadows, err := os.ReadDir(dir)
	must(t, err)
	if len(shadows) != 2 {
		t.Fatalf("expected two distinct shadows, got %v", shadows)
	}
	must(t, os.WriteFile(filepath.Join(dir, "nx-unowned.so"), []byte("test"), 0600))
	must(t, second.Init(ctx))
	defer second.Close()
	files, err := os.ReadDir(dir)
	must(t, err)
	if second.Pending() || len(files) != 1 || files[0].Name() != "nx-unowned.so" {
		t.Fatalf("incorrect startup cleanup: %v", files)
	}
	last, err := second.Open(ctx, source, echo)
	must(t, err)
	must(t, os.Remove(source))
	exercise(last)
	last.Close()
	marker, err := os.ReadFile(source + ".closed")
	must(t, err)
	if string(marker) != "xxx" {
		t.Fatalf("expected exactly three shutdowns refusing late callbacks, got %q", marker)
	}
}

func TestCloseWaitsForAdmittedCall(t *testing.T) {
	source := fixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	s := Loader{Directory: t.TempDir()}
	must(t, s.Init(ctx))
	defer s.Close()
	started, finish := make(chan struct{}), make(chan struct{})
	lib, err := s.Open(ctx, source, func(_ string, _ []byte) ([]byte, error) {
		close(started)
		select {
		case <-finish:
			return []byte("done"), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	must(t, err)
	result := make(chan error, 1)
	go func() {
		data, err := lib.Call(ctx, "hold", nil)
		if err == nil && string(data) != "done" {
			err = errors.New("call output lost")
		}
		result <- err
	}()
	select {
	case <-started:
	case err := <-result:
		t.Fatalf("call returned before callback: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	closed := make(chan struct{})
	go func() {
		lib.Close()
		close(closed)
	}()
	for {
		lib.mu.Lock()
		closing := lib.closing
		lib.mu.Unlock()
		if closing {
			break
		}
		if err := ctx.Err(); err != nil {
			t.Fatal(err)
		}
		runtime.Gosched()
	}
	if _, err := lib.Call(ctx, "second", nil); !errors.Is(err, errClosed) {
		t.Fatalf("admitted call after close: %v", err)
	}
	select {
	case <-closed:
		t.Fatal("closed before call drained")
	default:
	}
	close(finish)
	must(t, <-result)
	select {
	case <-closed:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

func TestRejectedLibraries(t *testing.T) {
	for flag, want := range map[string]string{
		"-DOMIT_SYMBOL": "NATIVE_ENTRY_MISSING",
		"-DFAIL_INIT":   "NATIVE_INIT_FAILED",
		"-DBAD_ABI":     "NATIVE_ABI_INVALID",
		"-DBAD_TABLE":   "NATIVE_ABI_INVALID",
	} {
		t.Run(flag, func(t *testing.T) {
			source := fixture(t, flag)
			s := Loader{Directory: t.TempDir()}
			must(t, s.Init(t.Context()))
			defer s.Close()
			if lib, err := s.Open(t.Context(), source, nil); lib != nil || err == nil || err.Error() != want || !s.Pending() {
				t.Fatalf("unexpected load: %v, pending=%v", err, s.Pending())
			}
		})
	}
}

func TestCallValidation(t *testing.T) {
	source := fixture(t)
	ctx := t.Context()
	s := Loader{Directory: t.TempDir()}
	must(t, s.Init(ctx))
	defer s.Close()
	bad := filepath.Join(t.TempDir(), "bad.so")
	must(t, os.WriteFile(bad, []byte("not a library"), 0600))
	if lib, err := s.Open(ctx, bad, nil); err == nil || lib != nil || s.Pending() {
		t.Fatalf("invalid image: %v", err)
	}
	lib, err := s.Open(ctx, source, func(method string, _ []byte) ([]byte, error) {
		if method == "panic" {
			panic("fixture panic")
		}
		t.Error("unexpected callback")
		return nil, nil
	})
	must(t, err)
	for _, method := range []string{"panic", "bad-request", "bad-result", "huge-result", "", "has\x00nul", strings.Repeat("x", 129)} {
		if _, err := lib.Call(ctx, method, nil); err == nil {
			t.Fatalf("method %q should fail", method)
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := lib.Call(cancelled, "echo", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
}

func TestCancelledOpenRetiresLateResult(t *testing.T) {
	source := fixture(t, "-DWAIT_INIT")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s := Loader{Directory: t.TempDir()}
	must(t, s.Init(ctx))
	defer s.Close()
	// The plugin calls back while init is still on the stack. A successful
	// return after cancellation must still be shut down, never published.
	lib, err := s.Open(ctx, source, func(method string, _ []byte) ([]byte, error) {
		if method != "wait" {
			t.Errorf("unexpected callback %q", method)
		}
		cancel()
		return nil, nil
	})
	if lib != nil || !errors.Is(err, context.Canceled) || !s.Pending() {
		t.Fatalf("cancelled open returned lib=%v err=%v pending=%v", lib, err, s.Pending())
	}
	marker, err := os.ReadFile(source + ".closed")
	must(t, err)
	if string(marker) != "x" {
		t.Fatalf("late library cleanup: %q", marker)
	}
}

func TestCancelledCallReturnsOwnedHandle(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s := Loader{Directory: t.TempDir()}
	must(t, s.Init(ctx))
	defer s.Close()
	lib, err := s.Open(ctx, fixture(t), func(_ string, _ []byte) ([]byte, error) {
		cancel()
		return []byte("owned"), nil
	})
	must(t, err)
	result, err := lib.Call(ctx, "new", nil)
	if err != nil || string(result) != "owned" || ctx.Err() == nil {
		t.Fatal("lost late handle", err)
	}
}
