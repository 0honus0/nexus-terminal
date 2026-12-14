package backend

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

// Enter through the real loader. The handshake cannot finish until another
// request has acquired the very same instance and changed the catalog.
func TestResumableRequest(t *testing.T) {
	for _, action := range []string{"complete", "cancel", "late", "pause", "pause-rollback", "retire", "invalid"} {
		t.Run(action, func(t *testing.T) {
			live, stop := context.WithTimeout(t.Context(), 5*time.Second)
			defer stop()
			ctx, cancel := context.WithCancel(live)
			defer cancel()
			var f socketFixture
			var inst *Instance
			var wrote, outstanding bool
			const waiting = `{"wait":"job-1"}`
			const delivered = `{"status":200,"body":{"handle":"owned"}}`
			entered := make(chan struct{})
			cleaned := make(chan string, 2)
			f.startWith(t, func(method string, input []byte) ([]byte, error) {
				switch method {
				case "rpc.handle":
					outstanding = true
					close(entered)
					return []byte(waiting), nil
				case "http.handle":
					wrote = true
					return []byte(`{"status":200,"body":{"wait":"ordinary data"}}`), nil
				case "request.resume":
					var p struct {
						ID     string
						Cancel bool
					}
					if json.Unmarshal(input, &p) != nil || p.ID != "job-1" || !outstanding {
						t.Error("invalid continuation or duplicate release")
						return nil, errInvalid
					}
					if p.Cancel {
						if _, err := inst.callback("host.uuid", nil); err == nil {
							t.Error("cleanup acquired normal write scope")
						}
						outstanding = false
						cleaned <- "cancel"
						return []byte("{}"), nil
					}
					if !wrote {
						return []byte(waiting), nil
					}
					if action == "invalid" {
						return []byte(`{"wait":"different"}`), nil
					}
					if action == "late" {
						cancel()
					}
					if action == "complete" || action == "late" {
						outstanding = false
						return []byte(delivered), nil
					}
					return []byte(waiting), nil
				case "plugin.stop":
					if outstanding {
						outstanding = false
						cleaned <- "stop"
					}
					return []byte("{}"), nil
				}
				return nil, errInvalid
			})
			s := &f.service
			inst = s.instance(socketTestID)
			inst.activated = true
			inst.methods = map[string]bool{"http.handle": true, "rpc.handle": true, "request.resume": true, "plugin.stop": true}
			done := make(chan error, 1)
			go func() {
				data, err := s.invoke(ctx, inst, "rpc.handle", []byte("{}"))
				if err == nil && string(data) != delivered {
					t.Errorf("bad delivery: %s", data)
				}
				done <- err
			}()
			select {
			case <-entered:
			case <-live.Done():
				t.Fatal("not admitted")
			}
			if data, err := s.handleHTTP(live, inst, []byte("{}")); err != nil || string(data) != `{"status":200,"body":{"wait":"ordinary data"}}` {
				t.Fatalf("concurrent write blocked or corrupted: %s %v", data, err)
			}
			var resume func()
			switch action {
			case "cancel":
				inst.slot <- struct{}{}
				resume = func() { s.release(inst) }
				cancel()
			case "pause":
				resume = s.Pause(inst.id)
			case "pause-rollback":
				undo := s.Pause(inst.id)
				undo()
			case "retire":
				s.Activate(inst.id, nil)
			}
			select {
			case err := <-done:
				if action == "complete" || action == "late" {
					if err != nil || len(cleaned) != 0 {
						t.Fatalf("delivery: %v", err)
					}
					return
				}
				if err == nil {
					t.Error("released an invalid result")
				}
				if resume != nil {
					if len(cleaned) != 0 {
						t.Error("cleanup bypassed admission")
					}
					resume()
				}
				want := "cancel"
				if action == "retire" {
					want = "stop"
				}
				if len(cleaned) != 1 || <-cleaned != want {
					t.Fatal("incorrect resource cleanup")
				}
			case <-live.Done():
				if resume != nil {
					resume()
				}
				t.Fatal("worker didn't finish")
			}
		})
	}
}
