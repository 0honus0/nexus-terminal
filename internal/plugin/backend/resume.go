package backend

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
)

// An HTTP handler can yield one dependency call. Keep the continuation local
// to this request and the original instance. No native callback, library
// pointer or plugin slot needs to be held while waiting for the dependency.
func (s *Service) handleHTTP(ctx context.Context, inst *Instance, input []byte) ([]byte, error) {
	data, err := s.invoke(ctx, inst, "http.handle", input)
	if err != nil || !inst.methods["http.resume"] || !bytes.Contains(data, []byte(`"rpc"`)) {
		return data, err
	}
	var pending struct {
		RPC     json.RawMessage
		State   json.RawMessage
		Discard *struct{ PluginID, Method string }
	}
	if json.Unmarshal(data, &pending) != nil {
		return nil, errInvalid
	}
	if pending.RPC == nil {
		return data, nil
	}
	cleanup := pending.Discard
	if len(pending.State) == 0 {
		return nil, errInvalid
	}
	var owner *Instance
	if cleanup != nil {
		if !inst.allowsRPC(cleanup.PluginID, cleanup.Method) || !strings.HasSuffix(cleanup.Method, ".close") {
			return nil, errInvalid
		}
		owner = s.instance(cleanup.PluginID)
		if owner == nil || !owner.methods["rpc.handle"] {
			return nil, errUnavailable
		}
	}
	scope := context.WithValue(ctx, callKey{inst.id}, true)
	reply, err := inst.rpc(scope, pending.RPC)
	if err != nil {
		return nil, err
	}
	resume, err := json.Marshal(map[string]json.RawMessage{"state": pending.State, "reply": reply})
	if err == nil {
		data, err = s.invoke(ctx, inst, "http.resume", resume)
	}
	// A successful ABI call transfers ownership even when the handler
	// returns a business error. If delivery failed, release late handles.
	if err != nil && cleanup != nil {
		var result struct {
			Status int
			Body   json.RawMessage
		}
		if json.Unmarshal(reply, &result) == nil && result.Status >= 200 && result.Status < 300 {
			// Keep the original owner, including across pause/rollback.
			// Admission delay must not consume the cleanup time budget.
			owner.queueClose("rpc.handle", map[string]any{"method": cleanup.Method, "input": result.Body})
		}
	}
	return data, err
}
