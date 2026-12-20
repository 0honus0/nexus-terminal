package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/0honus0/nexus-terminal/backend/internal/platform/state"
	"github.com/google/uuid"
)

type accountKey struct{}

var keyPattern = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,128}$`)

// Only synchronous host calls during an admitted request have a scope.
// Staged plugins cannot mutate data before the installation is committed.
func (inst *Instance) callback(method string, input []byte) ([]byte, error) {
	inst.callbackMu.Lock()
	defer inst.callbackMu.Unlock()
	ctx := inst.request
	if ctx == nil {
		return nil, errInvalid
	}
	if method == "request.cancelled" {
		return encodeMessage(map[string]bool{"cancelled": ctx.Err() != nil})
	}
	if ctx.Value(stopKey{}) != nil && method != "plugin.call" {
		return nil, errInvalid
	}
	if method == "plugin.call" {
		return inst.rpc(ctx, input)
	}
	if ctx.Err() != nil {
		return nil, errInvalid
	}
	switch method {
	case "host.uuid":
		return encodeMessage(map[string]string{"id": uuid.NewString()})
	case "crypto.seal", "crypto.open":
		return inst.crypt(method, input)
	case "auth.account":
		if ctx.Value(accountKey{}) == nil || inst.service.Username == nil {
			return nil, errInvalid
		}
		name, err := inst.service.Username(ctx)
		if err != nil {
			return nil, err
		}
		return encodeMessage(map[string]string{"username": name})
	case "stream.pipe":
		return inst.pipe(ctx, input)
	case "stream.push":
		out, _ := ctx.Value(outputKey{}).(*output)
		if out == nil || out.owner != inst || out.written {
			return nil, errInvalid
		}
		out.data = input
		out.written = true
		return []byte("{}"), nil
	case "plugin.stream":
		return inst.binaryRPC(ctx, input)
	case "stream.pull":
		return inst.readUpload(ctx, input)
	case "references.get", "references.set", "references.list":
		return inst.references(ctx, method, input)
	case "state.publish":
		var req struct {
			Name  string
			State json.RawMessage
		}
		if json.Unmarshal(input, &req) != nil || len(req.Name) > 128 || !state.ValidTopicName(req.Name) || len(req.State) == 0 || inst.service.Publish == nil {
			return nil, errInvalid
		}
		inst.topics[req.Name] = true
		inst.service.Publish(inst.id, req.Name, req.State)
		return []byte("{}"), nil
	}
	return inst.storage(ctx, method, input)
}

func (inst *Instance) crypt(method string, input []byte) ([]byte, error) {
	var req struct {
		Value string `json:"value"`
	}
	if json.Unmarshal(input, &req) != nil {
		return nil, errInvalid
	}
	var err error
	if method == "crypto.seal" {
		req.Value, err = inst.service.Storage.Seal(inst.id, req.Value)
	} else {
		req.Value, err = inst.service.Storage.Open(inst.id, req.Value)
	}
	if err != nil {
		return nil, err
	}
	return encodeMessage(req)
}

func (inst *Instance) allowsRPC(id, method string) bool {
	return id != inst.id && inst.dependsOn[id] != "" && keyPattern.MatchString(method) && !strings.HasPrefix(method, "auth.")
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
	// Permit cleanup of owned resources even after a request was cancelled.
	if ctx.Err() != nil || ctx.Value(stopKey{}) != nil {
		if !strings.HasSuffix(req.Method, ".close") {
			return nil, errInvalid
		}
		if ctx.Err() != nil && ctx.Value(stopKey{}) == nil {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(context.WithValue(context.WithoutCancel(ctx), stopKey{}, true), 5*time.Second)
			defer cancel()
		}
	}
	data, err := encodeMessage(map[string]any{"method": req.Method, "input": req.Input})
	if err != nil {
		return nil, err
	}
	s := inst.service
	owner := s.instance(req.PluginID)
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
	reply, err := s.invoke(context.WithValue(ctx, callerKey{}, inst), owner, "rpc.handle", data)
	// Cancellation before native entry cannot deliver a resource owner's
	// final close. Once admitted, Library.Call returns the actual result,
	// even if cancellation happens concurrently. Never replay that call.
	if owner != nil && strings.HasSuffix(req.Method, ".close") && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
		owner.queueClose("rpc.handle", json.RawMessage(data))
	}
	return reply, err
}

// Do not expand HTML characters in machine-to-machine JSON. A value near
// the transport budget must also fit when it is read back.
func encodeMessage(value any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(value); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte{'\n'}), nil
}
