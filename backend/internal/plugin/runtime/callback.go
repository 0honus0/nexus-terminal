package runtime

import (
	"bytes"
	"encoding/json"
	"regexp"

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
		if ctx.Value(accountKey{}) == nil || inst.service.Auth == nil {
			return nil, errInvalid
		}
		name, err := inst.service.Auth.Username(ctx)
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
		if json.Unmarshal(input, &req) != nil || len(req.State) == 0 || !inst.publisher.publish(req.Name, req.State) {
			return nil, errInvalid
		}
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
	if inst.service.Storage == nil {
		return nil, errInvalid
	}
	records := inst.service.Storage.Namespace(inst.id)
	var err error
	if method == "crypto.seal" {
		req.Value, err = records.Seal(req.Value)
	} else {
		req.Value, err = records.Open(req.Value)
	}
	if err != nil {
		return nil, err
	}
	return encodeMessage(req)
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
