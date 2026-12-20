package runtime

import (
	"context"
	"encoding/json"
)

func (inst *Instance) ReadyAt(ctx context.Context, origin string) bool {
	s := inst.service
	if !inst.methods["login.status"] {
		return false
	}
	input, err := json.Marshal(map[string]string{"origin": origin})
	if err != nil {
		return false
	}
	// Record the result before releasing the slot, so a later configuration
	// write cannot be overtaken by an earlier status response.
	if s.acquire(ctx, inst, "login.status") != nil {
		return false
	}
	defer s.release(inst)
	raw, err := inst.dispatch(ctx, "login.status", input)
	var response struct {
		Status int
		Body   struct{ Ready bool }
	}
	if ctx.Err() != nil {
		return false
	}
	ready := err == nil && json.Unmarshal(raw, &response) == nil && response.Status == 200 && response.Body.Ready
	inst.recordAuth(origin, ready)
	return ready
}

const maxAuthOrigins = 32

// An empty origin describes the provider as a whole, never a wildcard.
func (inst *Instance) recordAuth(origin string, ready bool) {
	inst.service.mu.Lock()
	defer inst.service.mu.Unlock()
	switch {
	case origin == "":
		if !ready {
			inst.authOrigins = nil
		}
	case !ready:
		delete(inst.authOrigins, origin)
	case len(origin) <= 1024 && len(inst.authOrigins) < maxAuthOrigins:
		if inst.authOrigins == nil {
			inst.authOrigins = make(map[string]bool)
		}
		inst.authOrigins[origin] = true
	}
}

// LastReady is only for rendering the login method list on timeout.
func (inst *Instance) LastReady(origin string) bool {
	s := inst.service
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.active[inst.id] == inst && !inst.paused && inst.authOrigins[origin]
}

func (inst *Instance) Login(ctx context.Context, input []byte) ([]byte, error) {
	data, err := inst.service.invoke(ctx, inst, "login.handle", input)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return data, err
}
