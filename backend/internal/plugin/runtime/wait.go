package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"time"
)

// Keep the original request scope and instance but not its native slot.
// Only an opaque ticket crosses a yield. Each individual turn still owns
// the complete read-modify-write sequence and its callback context.
func (s *Service) resumable(ctx context.Context, inst *Instance, method string, input []byte) (out []byte, err error) {
	s.mu.Lock()
	pause := inst.pauseSignal
	s.mu.Unlock()

	var ticket string
	var timed bool
	defer func() {
		if err != nil && ticket != "" {
			// Bind cleanup to the same image. A paused instance drains it
			// on rollback; a retiring instance uses plugin.stop instead.
			inst.queueClose("request.resume", map[string]any{"id": ticket, "cancel": true})
		}
	}()
	for {
		if err := s.acquire(ctx, inst, method); err != nil {
			return nil, err
		}
		// A pause and rollback may both have happened while queued.
		select {
		case <-pause:
			s.release(inst)
			return nil, errUnavailable
		default:
		}
		data, err := inst.dispatch(ctx, method, input)
		s.release(inst)
		if err != nil || !bytes.Contains(data, []byte(`"wait"`)) {
			// A completed call can transfer a resource even on concurrent
			// cancellation. Never discard or replay that reply.
			return data, err
		}
		var pending struct {
			Wait *string
		}
		if json.Unmarshal(data, &pending) != nil {
			return nil, errInvalid
		}
		if pending.Wait == nil {
			return data, nil
		}
		if !keyPattern.MatchString(*pending.Wait) || ticket != "" && *pending.Wait != ticket {
			return nil, errInvalid
		}
		if ticket == "" {
			ticket = *pending.Wait
			method = "request.resume"
			input, _ = json.Marshal(map[string]string{"id": ticket})
		}
		// I/O has its own idle deadlines while input is flowing. Once it
		// drains, apply the normal limit even if a worker stops reporting.
		if !timed {
			t, _ := ctx.Value(transferKey{}).(*transfer)
			if t == nil || t.pump == nil || t.pump.finished() {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 4*time.Minute)
				defer cancel()
				timed = true
			}
		}
		select {
		case <-time.After(20 * time.Millisecond):
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-pause:
			return nil, errUnavailable
		case <-inst.done:
			return nil, errUnavailable
		}
	}
}
