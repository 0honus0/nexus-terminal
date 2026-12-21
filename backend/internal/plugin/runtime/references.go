package runtime

import (
	"context"
	"encoding/json"
)

// Bind a reference to the direct RPC caller. An ancestor elsewhere in the
// dependency chain cannot be selected by passing an id in the request.
type callerKey struct{}

func (inst *Instance) references(ctx context.Context, method string, input []byte) ([]byte, error) {
	if len(input) > 1<<20 || inst.service.Storage == nil {
		return nil, errInvalid
	}
	records := inst.service.Storage.Namespace(inst.id)
	if method == "references.list" {
		values, err := records.References(ctx)
		if err != nil {
			return nil, err
		}
		return encodeMessage(map[string]any{"values": values})
	}
	var consumer string
	switch caller := ctx.Value(callerKey{}).(type) {
	case *Instance:
		if caller == nil || caller.dependsOn[inst.id] == "" || caller == inst || inst.service.instance(caller.id) != caller {
			return nil, errInvalid
		}
		consumer = caller.id
	case *linkedRPC:
		if caller == nil || caller.service != inst.service || caller.id == inst.id || inst.service.instance(inst.id) != inst {
			return nil, errInvalid
		}
		consumer = caller.id
	default:
		return nil, errInvalid
	}
	if method == "references.get" {
		value, err := records.Reference(ctx, consumer)
		if err != nil {
			return nil, err
		}
		return encodeMessage(map[string]any{"value": value})
	}
	var req struct{ Value json.RawMessage }
	if json.Unmarshal(input, &req) != nil || len(req.Value) == 0 {
		return nil, errInvalid
	}
	if err := records.SetReference(ctx, consumer, req.Value); err != nil {
		return nil, err
	}
	return []byte("{}"), nil
}
