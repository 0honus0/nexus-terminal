package state

import (
	"context"
	"net/http"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// Exercise real clients at the same barrier. Measure the complete loopback
// process, including both ends of the sockets, without machine-specific limits.
func TestConcurrentSubscribers(t *testing.T) {
	const clients, updates = 32, 48
	var h Hub
	base, _ := serve(t, &h)
	key := topic{"@test/example", "view"}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	sample := func(label string) {
		runtime.GC()
		var stats runtime.MemStats
		runtime.ReadMemStats(&stats)
		t.Logf("%s goroutines=%d heap_bytes=%d", label, runtime.NumGoroutine(), stats.HeapAlloc)
	}
	sample("initial")
	for round := range 3 {
		h.Publish(key.PluginID, key.Name, 0)
		var sockets [clients]*websocket.Conn
		var group sync.WaitGroup
		start := make(chan struct{})
		for i := range sockets {
			group.Go(func() {
				<-start
				c, _, err := websocket.Dial(ctx, base+"/api/state/ws", &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {base}}})
				if err != nil {
					t.Error(err)
					return
				}
				sockets[i] = c
				if err := wsjson.Write(ctx, c, map[string]any{"type": "subscribe", "topic": key}); err != nil {
					t.Error(err)
				}
			})
		}
		close(start)
		group.Wait()
		if t.Failed() {
			return
		}
		var id string
		for _, c := range sockets {
			got := next(t, c)
			if got.Topic != key || got.Revision != 0 || string(got.State) != "0" || id != "" && got.InstanceID != id {
				t.Fatal("different initial states")
			}
			id = got.InstanceID
		}
		sample("connected")
		began := time.Now()
		for _, c := range sockets {
			group.Go(func() {
				for revision := 1; revision <= updates; revision++ {
					var got struct {
						Topic           topic
						InstanceID      string
						Revision, State int
					}
					if err := wsjson.Read(ctx, c, &got); err != nil {
						t.Error(err)
						return
					}
					if got.Topic != key || got.InstanceID != id || got.Revision != revision || got.State != revision {
						t.Errorf("want revision %d, got %+v", revision, got)
						return
					}
				}
			})
		}
		for value := 1; value <= updates; value++ {
			h.Publish(key.PluginID, key.Name, value)
		}
		group.Wait()
		if t.Failed() {
			return
		}
		t.Logf("round=%d clients=%d updates=%d deliveries_per_second=%.0f", round, clients, updates, clients*updates/time.Since(began).Seconds())
		for _, c := range sockets[:clients/2] {
			send(t, c, "unsubscribe", key)
			send(t, c, "resync", key)
			if got := next(t, c); got.Revision != updates {
				t.Fatal("resync lost the last update")
			}
		}
		h.Revoke(key.PluginID, key.Name)
		h.Publish(key.PluginID, key.Name, 0)
		for i, c := range sockets {
			if i >= clients/2 && next(t, c).Type != "unavailable" {
				t.Fatal("missing revocation")
			}
			send(t, c, "subscribe", key)
			if got := next(t, c); got.Type != "snapshot" || got.InstanceID == id || got.Revision != 0 {
				t.Fatal("old instance after resubscription")
			}
			group.Go(func() { c.CloseNow() })
		}
		group.Wait()
		// Every completed subscription above is registered. No further
		// clients are admitted until all handlers have actually returned.
		h.handlers.Wait()
		if len(h.clients) != 0 {
			t.Fatal("disconnected subscribers retained")
		}
		sample("disconnected")
	}
	h.Close()
	sample("closed")
}
