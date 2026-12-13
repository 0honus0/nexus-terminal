package backend

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

func TestHTTPResume(t *testing.T) {
	for _, action := range []string{"resume", "cancel", "replace", "pause", "paused-owner", "busy-owner"} {
		t.Run(action, func(t *testing.T) {
			ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
			defer stop()
			req, cancel := context.WithCancel(ctx)
			defer cancel()
			entered, release := make(chan struct{}), make(chan struct{})
			closed := make(chan string, 1)
			var caller, provider socketFixture
			provider.startWith(t, func(method string, data []byte) ([]byte, error) {
				var in struct {
					Method string
					Input  struct{ Handle string }
				}
				if method != "rpc.handle" || json.Unmarshal(data, &in) != nil {
					return nil, errInvalid
				}
				if in.Method == "item.close" {
					closed <- in.Input.Handle
					return []byte(`{"status":200}`), nil
				}
				close(entered)
				select {
				case <-release:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
				return []byte(`{"status":200,"body":{"handle":"owned"}}`), nil
			})
			caller.startWith(t, func(method string, data []byte) ([]byte, error) {
				switch method {
				case "http.handle":
					return []byte(`{"rpc":{"pluginId":"@test/provider","method":"dial","input":{}},"state":"ticket","discard":{"pluginId":"@test/provider","method":"item.close"}}`), nil
				case "ws.handle":
					return []byte(`{}`), nil
				case "http.resume":
					var input struct {
						State string
						Reply struct{ Body struct{ Handle string } }
					}
					if json.Unmarshal(data, &input) != nil || input.State != "ticket" || input.Reply.Body.Handle != "owned" {
						return nil, errInvalid
					}
					return []byte(`{"status":204}`), nil
				}
				return nil, errInvalid
			})
			s := &caller.service
			inst := s.instance(socketTestID)
			inst.methods["http.handle"] = true
			inst.methods["http.resume"] = true
			inst.dependsOn = map[string]string{"@test/provider": "*"}
			remote := provider.service.instance(socketTestID)
			provider.service.active = nil
			remote.id = "@test/provider"
			remote.service = s
			remote.methods["rpc.handle"] = true
			s.active[remote.id] = remote
			done := make(chan error, 1)
			go func() {
				out, e := s.handleHTTP(req, inst, []byte("{}"))
				if e == nil && string(out) != `{"status":204}` {
					t.Errorf("unexpected response %q", out)
				}
				done <- e
			}()
			select {
			case <-entered:
			case <-ctx.Done():
				t.Fatal("dependency not entered")
			}
			if _, err := s.invoke(ctx, inst, "ws.handle", []byte("{}")); err != nil {
				t.Fatal("busy while waiting for dependency", err)
			}
			var releaseOwner func()
			switch action {
			case "paused-owner", "busy-owner":
				// Block delivery until the test has claimed the owner's slot.
				inst.slot <- struct{}{}
				close(release)
				if action == "paused-owner" {
					releaseOwner = s.Pause(remote.id)
				} else {
					remote.slot <- struct{}{}
					releaseOwner = func() { s.release(remote) }
				}
				cancel()
				s.release(inst)
			case "cancel":
				cancel()
			case "replace":
				s.Activate(inst.id, nil)
			case "pause":
				undo := s.Pause(inst.id)
				defer undo()
			}
			if releaseOwner == nil {
				close(release)
			}
			select {
			case err := <-done:
				if releaseOwner != nil {
					if len(closed) != 0 {
						t.Fatal("cleanup bypassed admission")
					}
					releaseOwner()
				}
				if action == "resume" {
					if err != nil || len(closed) != 0 {
						t.Fatalf("delivery failed: %v", err)
					}
				} else if err == nil || len(closed) != 1 || <-closed != "owned" {
					t.Fatalf("undelivered handle leaked: %v", err)
				}
			case <-ctx.Done():
				t.Fatal("continuation stalled")
			}
		})
	}
}

func TestCleanupAdmissionDeadline(t *testing.T) {
	var f socketFixture
	closed := make(chan string, 1)
	f.startWith(t, func(method string, input []byte) ([]byte, error) {
		if method != "rpc.handle" {
			return nil, errInvalid
		}
		closed <- string(input)
		return []byte(`{"status":200}`), nil
	})
	owner := f.service.instance(socketTestID)
	owner.methods["rpc.handle"] = true
	caller := Instance{id: "caller", service: &f.service, dependsOn: map[string]string{owner.id: "*"}}
	owner.slot <- struct{}{}
	ctx, cancel := context.WithCancel(context.WithValue(t.Context(), stopKey{}, true))
	cancel()
	_, err := caller.rpc(ctx, []byte(`{"pluginId":"@test/socket","method":"resource.close","input":{"id":"late"}}`))
	if err == nil || len(closed) != 0 {
		t.Fatal("claimed success with a busy dependency")
	}
	f.service.release(owner)
	if len(closed) != 1 {
		t.Fatal("cleanup lost during admission")
	}
	var request struct {
		Method string
		Input  struct{ ID string }
	}
	if json.Unmarshal([]byte(<-closed), &request) != nil || request.Method != "resource.close" || request.Input.ID != "late" {
		t.Fatal("wrong cleanup payload")
	}
}
