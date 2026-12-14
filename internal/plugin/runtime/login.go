package runtime

import (
	"context"
	"encoding/json"
)

// AuthReady reports marketplace configuration. Without a fixed public
// origin this registry is shared by all sites; login requests use AuthReadyAt.
func (s *Service) AuthReady(ctx context.Context, id string) bool {
	return s.AuthReadyAt(ctx, id, s.PublicOrigin)
}

func (s *Service) AuthReadyAt(ctx context.Context, id, origin string) bool {
	inst := s.instance(id)
	if inst == nil || !inst.authMethods {
		return false
	}
	input, err := json.Marshal(map[string]any{"method": "auth.status", "input": map[string]string{"origin": origin}})
	if err != nil {
		return false
	}
	// Record the result before releasing the slot, so a later configuration
	// write cannot be overtaken by an earlier status response.
	if s.acquire(ctx, inst, "rpc.handle") != nil {
		return false
	}
	defer s.release(inst)
	raw, err := inst.dispatch(ctx, "rpc.handle", input)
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

// AuthLastReady is only for rendering the login method list on timeout.
func (s *Service) AuthLastReady(id, origin string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	inst := s.active[id]
	return inst != nil && inst.authMethods && !inst.paused && inst.authOrigins[origin]
}

func (s *Service) AuthCall(ctx context.Context, id string, input []byte) ([]byte, error) {
	inst := s.instance(id)
	if inst == nil || !inst.authMethods {
		return nil, errUnavailable
	}
	data, err := s.invoke(ctx, inst, "http.handle", input)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return data, err
}
