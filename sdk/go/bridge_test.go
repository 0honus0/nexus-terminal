package nexus

import (
	"errors"
	"strings"
	"testing"

	"github.com/0honus0/nexus-terminal/sdk/go/testdata/host"
)

type nestedResult struct {
	store *storage
	value any
}

func (r *nestedResult) UnmarshalJSON([]byte) error {
	// Fail deterministically instead of hanging on a non-reentrant mutex.
	if !r.store.mu.TryLock() {
		return errors.New("SDK kept the storage lock while decoding plugin output")
	}
	r.store.mu.Unlock()
	var err error
	r.value, err = r.store.Get("inner")
	return err
}

func TestHostAllowsNestedDecode(t *testing.T) {
	if !host.Start() {
		t.Fatal("ABI setup failed")
	}
	defer host.Stop()
	s := &storage{}
	defer s.close()
	result := nestedResult{store: s}
	if err := Host(s, "storage.get", map[string]string{"key": "outer"}, &result); err != nil || result.value != float64(42) {
		t.Fatal(result.value, err)
	}
}

func TestShutdownDropsHandlersOnPanic(t *testing.T) {
	calls := 0
	RegisterHTTP([]byte(`{"name":"sample","version":"1.0.0"}`), func(Storage, Request) Response { return Response{} })
	OnShutdown(func() {
		calls++
		panic("shutdown")
	})
	nexusGoShutdown()
	nexusGoShutdown()
	if calls != 1 || instance.handle != nil || instance.shutdown != nil {
		t.Fatal("shutdown retained callbacks or repeated the hook")
	}
}

func TestHostRejectsMalformedRepliesAndReturnsBuffers(t *testing.T) {
	if !host.Start() {
		t.Fatal("ABI setup failed")
	}
	defer host.Stop()
	s := &storage{}
	defer s.close()
	before := host.Released()
	for _, method := range []string{"", "bad\x00suffix", strings.Repeat("a", 129)} {
		if err := s.Host(method, nil, nil); !errors.Is(err, errStorage) {
			t.Fatalf("invalid method %q accepted: %v", method, err)
		}
	}
	for _, method := range []string{"storage.set", "storage.commit", "references.set"} {
		input := map[string]string{"value": strings.Repeat("x", 1<<20)}
		if err := s.Host(method, input, nil); !errors.Is(err, errStorage) {
			t.Fatalf("oversized %s request accepted: %v", method, err)
		}
	}
	if host.Released() != before {
		t.Fatal("invalid request reached the host")
	}
	if err := s.Host(strings.Repeat("a", 128), nil, nil); err != nil {
		t.Fatal("valid maximum-length method rejected", err)
	}
	if err := s.Host("test.error", nil, nil); !errors.Is(err, errStorage) {
		t.Fatal("failed host call accepted", err)
	}
	host.Reply(`{}`)
	if _, err := s.Get("key"); !errors.Is(err, errStorage) {
		t.Fatal("missing value field accepted", err)
	}
	host.Reply(`{"value":null}`)
	if value, err := s.Get("key"); value != nil || err != nil {
		t.Fatal("valid null rejected", value, err)
	}
	if n := host.Released() - before; n != 4 {
		t.Fatalf("released %d buffers, want 4", n)
	}
}
