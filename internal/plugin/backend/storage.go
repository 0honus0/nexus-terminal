package backend

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/0honus0/nexus-terminal/internal/platform/policy"
	"github.com/0honus0/nexus-terminal/internal/platform/state"
	"github.com/google/uuid"
)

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
		return json.Marshal(map[string]bool{"cancelled": ctx.Err() != nil})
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
		return json.Marshal(map[string]string{"id": uuid.NewString()})
	case "crypto.seal", "crypto.open":
		return inst.crypt(method, input)
	case "auth.account":
		if grant, ok := policy.LoginFor(inst.id); !ok || !grant.ReadAccount || !inst.authMethods || inst.service.Username == nil {
			return nil, errInvalid
		}
		name, err := inst.service.Username(ctx)
		if err != nil {
			return nil, err
		}
		return json.Marshal(map[string]string{"username": name})
	case "upload.read":
		return inst.readUpload(ctx, input)
	case "references.get", "references.set":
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
	if len(input) > 1<<20 {
		return nil, errInvalid
	}
	var req struct {
		Key   string          `json:"key"`
		Value json.RawMessage `json:"value"`
	}
	if json.Unmarshal(input, &req) != nil || !keyPattern.MatchString(req.Key) {
		return nil, errInvalid
	}
	db := inst.service.DB
	if inst.authMethods && (method == "storage.set" || method == "storage.delete") {
		defer inst.recordAuth("", false)
	}
	switch method {
	case "storage.get":
		var value []byte
		err := db.QueryRowContext(ctx, "SELECT value FROM backend_storage WHERE plugin_id=? AND key=?", inst.id, req.Key).Scan(&value)
		if errors.Is(err, sql.ErrNoRows) {
			return []byte(`{"value":null}`), nil
		}
		if err != nil {
			return nil, err
		}
		if !json.Valid(value) {
			return nil, errInvalid
		}
		return append(append([]byte(`{"value":`), value...), '}'), nil
	case "storage.delete":
		_, err := db.ExecContext(ctx, "DELETE FROM backend_storage WHERE plugin_id=? AND key=?", inst.id, req.Key)
		return []byte("{}"), err
	case "storage.set":
		if len(req.Value) == 0 {
			return nil, errInvalid
		}
		_, err := db.ExecContext(ctx, `INSERT INTO backend_storage(plugin_id,key,value) VALUES(?,?,?)
			ON CONFLICT(plugin_id,key) DO UPDATE SET value=excluded.value`, inst.id, req.Key, []byte(req.Value))
		if err != nil {
			return nil, err
		}
		return []byte("{}"), nil
	}
	return nil, errInvalid
}

func (inst *Instance) allowsRPC(id, method string) bool {
	if id == inst.id || inst.dependsOn[id] == "" || !keyPattern.MatchString(method) || strings.HasPrefix(method, "auth.") {
		return false
	}
	return policy.AllowsRPC(inst.id, id, method)
}

func (inst *Instance) rpc(ctx context.Context, input []byte) ([]byte, error) {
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
	data, err := json.Marshal(map[string]any{"method": req.Method, "input": req.Input})
	if err != nil {
		return nil, err
	}
	s := inst.service
	owner := s.instance(req.PluginID)
	reply, err := s.invoke(ctx, owner, "rpc.handle", data)
	// Cancellation before native entry cannot deliver a resource owner's
	// final close. Once admitted, Library.Call returns the actual result,
	// even if cancellation happens concurrently. Never replay that call.
	if owner != nil && strings.HasSuffix(req.Method, ".close") && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
		owner.queueClose("rpc.handle", json.RawMessage(data))
	}
	return reply, err
}

func (inst *Instance) references(ctx context.Context, method string, input []byte) ([]byte, error) {
	var req struct {
		Consumer string
		Value    json.RawMessage
	}
	if len(input) > 1<<20 || json.Unmarshal(input, &req) != nil || req.Consumer == inst.id {
		return nil, errInvalid
	}
	s := inst.service
	consumer := s.instance(req.Consumer)
	if method == "references.set" && (consumer == nil || consumer.dependsOn[inst.id] == "") {
		return nil, errInvalid
	}
	if method == "references.get" {
		var value json.RawMessage
		err := s.DB.QueryRowContext(ctx, "SELECT value FROM backend_references WHERE consumer_id=? AND provider_id=?", req.Consumer, inst.id).Scan(&value)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		return json.Marshal(map[string]any{"value": value})
	}
	if ctx.Value(callKey{req.Consumer}) == nil || len(req.Value) == 0 {
		return nil, errInvalid
	}
	return []byte("{}"), setReferences(ctx, s.DB, req.Consumer, inst.id, req.Value)
}

var ErrStorageReferenced = errors.New("plugin storage is still referenced")

func HasReferences(ctx context.Context, tx *sql.Tx, id string) (bool, error) {
	var found bool
	err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM backend_references WHERE provider_id=?)", id).Scan(&found)
	return found, err
}

// ClearStorage removes a consumer's references and stored data in the
// caller's uninstall transaction. Retained consumers still protect providers.
func ClearStorage(ctx context.Context, tx *sql.Tx, id string) error {
	referenced, err := HasReferences(ctx, tx, id)
	if err != nil {
		return err
	}
	if referenced {
		return ErrStorageReferenced
	}
	if err := ClearReferences(ctx, tx, id); err != nil {
		return err
	}
	return ReplaceStorage(ctx, tx, id, nil)
}
