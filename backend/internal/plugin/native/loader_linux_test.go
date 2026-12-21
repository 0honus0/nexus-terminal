//go:build cgo && !android

package native

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T, flags ...string) Source {
	t.Helper()
	if !Supported() {
		t.Skip("requires glibc")
	}
	image := filepath.Join(t.TempDir(), "backend.so")
	args := []string{"-shared", "-fPIC", "-I../../../../sdk/native", "-o", image, "-DMARKER=\"" + image + ".closed\"", "../testdata/lifecycle.c"}
	compiler := os.Getenv("CC")
	if compiler == "" {
		compiler = "cc"
	}
	if out, err := exec.CommandContext(t.Context(), compiler, append(args, flags...)...).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return sourceFile(t, image)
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
	must(t, os.Remove(source.Path))
	exercise(last)
	last.Close()
	marker, err := os.ReadFile(source.Path + ".closed")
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
	if lib, err := s.Open(ctx, sourceFile(t, bad), nil); err == nil || lib != nil || s.Pending() {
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
	marker, err := os.ReadFile(source.Path + ".closed")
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

func sourceFile(t *testing.T, path string) Source {
	t.Helper()
	data, err := os.ReadFile(path)
	must(t, err)
	return Source{Path: path, SHA256: fmt.Sprintf("%x", sha256.Sum256(data))}
}

func TestRotateImages(t *testing.T) {
	ctx := t.Context()
	s := Loader{Directory: t.TempDir()}
	must(t, s.Init(ctx))
	defer s.Close()
	source := fixture(t, "-DREUSABLE")
	open := func(token string) *Library {
		t.Helper()
		lib, err := s.Open(ctx, source, func(_ string, _ []byte) ([]byte, error) { return []byte(token), nil })
		must(t, err)
		return lib
	}
	check := func(lib *Library, want string) {
		t.Helper()
		out, err := lib.Call(ctx, "echo", nil)
		must(t, err)
		if string(out) != want {
			t.Fatalf("got stale callback %q, want %q", out, want)
		}
	}
	live := open("first")
	first := live.image
	staged := open("staged")
	second := staged.image
	if first == second {
		t.Fatal("active image reused")
	}
	staged.Close() // abandoned transaction, old instance still live
	check(live, "first")
	for i := range 20 {
		token := fmt.Sprint(i)
		next := open(token)
		if next.image != second || next.id == staged.id {
			t.Fatal("expected alternate mapping with new callback")
		}
		live.Close()
		if _, ok := callbacks.Load(live.id); ok {
			t.Fatal("retired callback still published")
		}
		if _, err := live.Call(ctx, "echo", nil); !errors.Is(err, errClosed) {
			t.Fatal("retired instance still active")
		}
		live = next
		check(live, token)
		first, second = second, first
	}
	live.Close()
	live = open("again")
	check(live, "again")
	files, err := os.ReadDir(s.Directory)
	must(t, err)
	if len(files) != 2 || !s.Pending() {
		t.Fatalf("expected two images and one reclaimable: %v", files)
	}
}

func TestReuseRequiresSuccessfulResetAndMatchingDigest(t *testing.T) {
	for _, mode := range []string{"stop-failed", "reset-failed", "reinit-failed", "different-build", "same-build"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			s := Loader{Directory: t.TempDir()}
			must(t, s.Init(ctx))
			defer s.Close()
			flags := []string{"-DREUSABLE"}
			switch mode {
			case "reset-failed":
				flags = append(flags, "-DFAIL_RESET")
			case "reinit-failed":
				flags = append(flags, "-DFAIL_REINIT")
			}
			source := fixture(t, flags...)
			one, err := s.Open(ctx, source, nil)
			must(t, err)
			if mode == "stop-failed" {
				one.Discard()
			} else {
				one.Close()
			}
			if !s.Pending() {
				t.Fatal("stopped image not reported")
			}
			if mode == "different-build" {
				other := fixture(t, "-DREUSABLE")
				must(t, os.Rename(other.Path, source.Path))
				source = sourceFile(t, source.Path)
			}
			two, err := s.Open(ctx, source, nil)
			if mode == "reinit-failed" {
				if err == nil || err.Error() != "NATIVE_INIT_FAILED" || two != nil {
					t.Fatalf("failed reinit was published: %v", err)
				}
				two, err = s.Open(ctx, source, nil)
			}
			must(t, err)
			if (one.image == two.image) != (mode == "same-build") || s.Pending() != (mode != "same-build") {
				t.Fatal("unexpected mapping reuse or cleanup status")
			}
		})
	}
}

func TestShadowCopyVerifiesDigest(t *testing.T) {
	s := Loader{Directory: t.TempDir()}
	must(t, s.Init(t.Context()))
	defer s.Close()
	source := fixture(t, "-DREUSABLE")
	must(t, os.WriteFile(source.Path, []byte("changed"), 0600))
	if lib, err := s.Open(t.Context(), source, nil); lib != nil || err == nil || err.Error() != "NATIVE_IMAGE_INVALID" {
		t.Fatalf("unverified shadow reached dlopen: %v", err)
	}
	files, err := os.ReadDir(s.Directory)
	must(t, err)
	if len(files) != 0 || s.Pending() {
		t.Fatal("left rejected copy behind")
	}
}

func TestWorkerCannotBorrowLaterCall(t *testing.T) {
	ctx := t.Context()
	loader := Loader{Directory: t.TempDir()}
	must(t, loader.Init(ctx))
	defer loader.Close()
	lib, err := loader.Open(ctx, fixture(t, "-DLATE_WORKER", "-pthread"), func(method string, _ []byte) ([]byte, error) {
		if method != "next" {
			t.Errorf("unexpected callback %s", method)
		}
		return []byte(method), nil
	})
	must(t, err)
	_, err = lib.Call(ctx, "start", nil)
	must(t, err)
	result, err := lib.Call(ctx, "next", nil)
	if err != nil || string(result) != "next" {
		t.Fatalf("callback scope: %q %v", result, err)
	}
}
