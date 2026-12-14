package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/coder/websocket"
)

// A tick can own downstream RPC calls. Cancel their shared context before
// waiting for the native slot so request.cancelled reaches those calls too.
func (inst *Instance) cancelTick() {
	if inst.tickCancel != nil {
		inst.tickCancel()
	}
}

func (inst *Instance) tick() {
	timer := time.NewTicker(250 * time.Millisecond)
	defer timer.Stop()
	for {
		select {
		case <-inst.done:
			return
		case <-timer.C:
			inst.tickOnce()
		}
	}
}

func (inst *Instance) tickOnce() {
	s := inst.service
	s.mu.Lock()
	if s.active[inst.id] != inst || inst.paused {
		s.mu.Unlock()
		return
	}
	select {
	case <-inst.done:
		s.mu.Unlock()
		return
	default:
	}
	ctx, cancel := context.WithCancel(context.Background())
	inst.tickCancel = cancel
	s.mu.Unlock()

	data, err := s.invoke(ctx, inst, "plugin.tick", []byte("{}"))
	s.mu.Lock()
	inst.tickCancel = nil
	s.mu.Unlock()
	defer cancel()
	if ctx.Err() == nil && !errors.Is(err, errUnavailable) {
		inst.reportLifecycle("PLUGIN_TICK_FAILED", data, err)
	}
}

// The Rust SDK returns a normal ABI response for a handler's Problem.
// Only log stable error codes, never the raw plugin response.
func (inst *Instance) reportLifecycle(event string, data []byte, err error) bool {
	code := lifecycleIssue(data, err)
	if code != "" {
		slog.Warn(event, "pluginId", inst.id, "code", code)
	}
	return code == ""
}

func lifecycleIssue(data []byte, err error) string {
	if err != nil {
		return "NATIVE_CALL_FAILED"
	}
	var result *struct {
		Status *int
		Body   struct{ Code string }
	}
	if json.Unmarshal(data, &result) != nil || result == nil {
		return "PLUGIN_RESPONSE_INVALID"
	}
	if result.Status == nil || (*result.Status >= 200 && *result.Status < 300) {
		return ""
	}
	if *result.Status >= 400 && *result.Status < 600 && codePattern.MatchString(result.Body.Code) {
		return result.Body.Code
	}
	return "PLUGIN_RESPONSE_INVALID"
}

// The Rust SDK encodes a handler error in the transport response even
// when the ABI call succeeded. A normal or already-detached socket can
// reply with 1000 or 1008. Only 1011 indicates a server-side failure.
func transportCloseIssue(method string, data []byte, err error) string {
	if err != nil {
		return "NATIVE_CALL_FAILED"
	}
	var result *struct {
		Close websocket.StatusCode
		Error string
	}
	if json.Unmarshal(data, &result) != nil || result == nil {
		return "PLUGIN_RESPONSE_INVALID"
	}
	if method == "ws.handle" && result.Close == websocket.StatusInternalError {
		return "PLUGIN_SOCKET_INTERNAL_ERROR"
	}
	if method == "stream.handle" && result.Error != "" {
		if !codePattern.MatchString(result.Error) {
			return "PLUGIN_RESPONSE_INVALID"
		}
		return result.Error
	}
	return ""
}

type closeEvent struct {
	method string
	input  []byte
}

// The transport has already detached. Transfer ownership of its final event
// to the original instance so a busy slot or a reversible pause cannot lose it.
func (inst *Instance) queueClose(method string, payload any) {
	input, err := json.Marshal(payload)
	if err != nil {
		slog.Warn("PLUGIN_CLOSE_FAILED", "pluginId", inst.id, "method", method)
		return
	}
	s := inst.service
	s.mu.Lock()
	if s.active[inst.id] != inst || !inst.methods[method] {
		s.mu.Unlock()
		return
	}
	select {
	case <-inst.done:
		s.mu.Unlock()
		return
	default:
	}
	inst.pending = append(inst.pending, closeEvent{method, input})
	drain := s.claimPending(inst)
	s.mu.Unlock()
	if drain {
		s.release(inst)
	}
}

// Called under Service.mu. The current slot owner drains pending events
// before handing the slot to a waiting request. Resume handles paused events.
func (s *Service) claimPending(inst *Instance) bool {
	if s.active[inst.id] != inst || inst.paused || len(inst.pending) == 0 {
		return false
	}
	select {
	case inst.slot <- struct{}{}:
		return true
	default:
		return false
	}
}

func (s *Service) release(inst *Instance) {
	for {
		s.mu.Lock()
		if s.active[inst.id] != inst || inst.paused || len(inst.pending) == 0 {
			// Keep the empty check and handoff atomic with queueClose.
			<-inst.slot
			s.mu.Unlock()
			return
		}
		event := inst.pending[0]
		inst.pending[0] = closeEvent{}
		inst.pending = inst.pending[1:]
		if len(inst.pending) == 0 {
			inst.pending = nil
		}
		s.mu.Unlock()

		// Bound execution after admission, not the wait behind another call.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if event.method == "rpc.handle" || event.method == "request.resume" {
			ctx = context.WithValue(ctx, stopKey{}, true)
		}
		data, err := inst.dispatch(ctx, event.method, event.input)
		cancel()
		if event.method == "rpc.handle" || event.method == "request.resume" {
			inst.reportLifecycle("PLUGIN_DISCARD_FAILED", data, err)
		} else if code := transportCloseIssue(event.method, data, err); code != "" {
			slog.Warn("PLUGIN_CLOSE_FAILED", "pluginId", inst.id, "method", event.method, "code", code)
		}
	}
}
