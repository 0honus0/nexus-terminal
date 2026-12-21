package runtime

import (
	"context"
	"encoding/json"
)

// The host binds the namespace to the instance. The wire protocol never
// accepts a namespace, a database table, or a key file from the caller.
func (inst *Instance) storage(ctx context.Context, method string, input []byte) ([]byte, error) {
	if len(input) > 1<<20 {
		return nil, errInvalid
	}
	var req struct {
		Key    string
		ID     string
		Value  json.RawMessage
		Secret *struct {
			ID    string
			Value json.RawMessage
		}
	}
	if err := json.Unmarshal(input, &req); err != nil {
		return nil, errInvalid
	}
	if inst.service.Storage == nil {
		return nil, errInvalid
	}
	records := inst.service.Storage.Namespace(inst.id)
	var err error
	switch method {
	case "storage.get":
		v, e := records.Get(ctx, req.Key)
		if e != nil {
			return nil, e
		}
		return encodeMessage(map[string]any{"value": v})
	case "secret.get":
		v, e := records.Secret(ctx, req.ID)
		if e != nil {
			return nil, e
		}
		return encodeMessage(map[string]any{"value": v})
	case "storage.set":
		err = records.Set(ctx, req.Key, req.Value)
	case "storage.delete":
		err = records.Delete(ctx, req.Key)
	case "storage.commit":
		var value *string
		if req.Secret == nil || json.Unmarshal(req.Secret.Value, &value) != nil {
			return nil, errInvalid
		}
		err = records.Commit(ctx, req.Key, req.Value, req.Secret.ID, value)
	default:
		return nil, errInvalid
	}
	if err != nil {
		return nil, err
	}
	if inst.methods["login.status"] {
		inst.recordAuth("", false)
	}
	return []byte("{}"), nil
}
