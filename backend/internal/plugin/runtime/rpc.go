package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/0honus0/nexus-terminal/backend/internal/plugin/runtime/api"
)

func validRPCMethod(method string) bool {
	return keyPattern.MatchString(method) && !strings.HasPrefix(method, "auth.")
}

// The caller comes from Bind. Installed plugins additionally resolve their
// declared dependency graph before entering this same dispatcher.
type linkedRPC struct {
	service *Service
	id      string
}

func (client *linkedRPC) Call(ctx context.Context, id, method string, input any) (runtimeapi.RPCResponse, error) {
	var result runtimeapi.RPCResponse
	if id == client.id || !validRPCMethod(method) {
		return result, errInvalid
	}
	data, err := client.service.dispatchRPC(context.WithValue(ctx, callerKey{}, client), id, method, input, nil)
	if err != nil {
		return result, err
	}
	if json.Unmarshal(data, &result) != nil || result.Status < 200 || result.Status > 599 {
		return runtimeapi.RPCResponse{}, errInvalid
	}
	return result, nil
}

func (inst *Instance) allowsRPC(id, method string) bool {
	return id != inst.id && inst.dependsOn[id] != "" && validRPCMethod(method)
}

func (inst *Instance) rpc(ctx context.Context, input []byte) ([]byte, error) {
	return inst.callRPC(ctx, input, nil)
}

func (inst *Instance) callRPC(ctx context.Context, input []byte, link *rpcLink) ([]byte, error) {
	var req struct {
		PluginID string
		Method   string
		Input    json.RawMessage
	}
	if json.Unmarshal(input, &req) != nil || !inst.allowsRPC(req.PluginID, req.Method) {
		return nil, errInvalid
	}
	return inst.service.dispatchRPC(context.WithValue(ctx, callerKey{}, inst), req.PluginID, req.Method, req.Input, link)
}

func (s *Service) dispatchRPC(ctx context.Context, id, method string, input any, link *rpcLink) ([]byte, error) {
	// Permit cleanup of owned resources even after a request was cancelled.
	if ctx.Err() != nil || ctx.Value(stopKey{}) != nil {
		if !strings.HasSuffix(method, ".close") {
			return nil, errInvalid
		}
		if ctx.Err() != nil && ctx.Value(stopKey{}) == nil {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(context.WithValue(context.WithoutCancel(ctx), stopKey{}, true), 5*time.Second)
			defer cancel()
		}
	}
	data, err := encodeMessage(map[string]any{"method": method, "input": input})
	if err != nil {
		return nil, err
	}
	owner := s.instance(id)
	if link != nil {
		if owner == nil {
			return nil, errInvalid
		}
		// Reject invalid routes and output targets before consuming the input.
		link.source.detached = true
		link.out.owner = owner
		ctx = context.WithValue(ctx, outputKey{}, &link.out)
		ctx = context.WithValue(ctx, inputKey{}, &upload{inst: owner, reader: link.source.reader})
	}
	reply, err := s.invoke(ctx, owner, "rpc.handle", data)
	// Cancellation before native entry cannot deliver a resource owner's
	// final close. Once admitted, Library.Call returns the actual result,
	// even if cancellation happens concurrently. Never replay that call.
	if owner != nil && strings.HasSuffix(method, ".close") && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
		owner.queueClose("rpc.handle", json.RawMessage(data))
	}
	return reply, err
}
