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
	store := inst.service.Storage
	if store == nil {
		return nil, errInvalid
	}
	var err error
	switch method {
	case "storage.get":
		v, e := store.Get(ctx, inst.id, req.Key)
		if e != nil {
			return nil, e
		}
		return encodeMessage(map[string]any{"value": v})
	case "secret.get":
		v, e := store.Secret(ctx, inst.id, req.ID)
		if e != nil {
			return nil, e
		}
		return encodeMessage(map[string]any{"value": v})
	case "storage.set":
		err = store.Set(ctx, inst.id, req.Key, req.Value)
	case "storage.delete":
		err = store.Delete(ctx, inst.id, req.Key)
	case "storage.commit":
		var value *string
		if req.Secret == nil || json.Unmarshal(req.Secret.Value, &value) != nil {
			return nil, errInvalid
		}
		err = store.Commit(ctx, inst.id, req.Key, req.Value, req.Secret.ID, value)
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
