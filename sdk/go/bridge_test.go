package nexus

import (
	"errors"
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
