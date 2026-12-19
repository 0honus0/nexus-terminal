package nexus

import "encoding/base64"

// Host performs a scoped callback. A test Storage may implement the same
// method to supply deterministic dependencies without loading a shared object.
func Host(s Storage, method string, input, output any) error {
	api, ok := s.(interface{ Host(string, any, any) error })
	if !ok {
		return errStorage
	}
	return api.Host(method, input, output)
}

func Call(s Storage, pluginID, method string, input any) Response {
	var result Response
	err := Host(s, "plugin.call", map[string]any{"pluginId": pluginID, "method": method, "input": input}, &result)
	if err != nil || result.Status < 200 || result.Status > 599 {
		return Problem(503, "PLUGIN_DEPENDENCY_NOT_RUNNING")
	}
	return result
}

// field distinguishes an explicit null from a missing response field.
func field(s Storage, method string, input any, key string) (any, error) {
	var reply map[string]any
	if err := Host(s, method, input, &reply); err != nil {
		return nil, err
	}
	v, ok := reply[key]
	if !ok {
		return nil, errStorage
	}
	return v, nil
}

func stringField(s Storage, method string, input any, key string) (string, error) {
	v, err := field(s, method, input, key)
	if err != nil {
		return "", err
	}
	value, ok := v.(string)
	if !ok {
		return "", errStorage
	}
	return value, nil
}

func (s *storage) Get(key string) (any, error) {
	return field(s, "storage.get", map[string]string{"key": key}, "value")
}

func (s *storage) Set(key string, value any) error {
	return s.Host("storage.set", map[string]any{"key": key, "value": value}, nil)
}

// Delete removes only a JSON record from this plugin's namespace.
func Delete(s Storage, key string) error {
	return Host(s, "storage.delete", map[string]string{"key": key}, nil)
}

// SecretChange updates a private record. A nil value deletes the record.
type SecretChange struct {
	ID    string  `json:"id"`
	Value *string `json:"value"`
}

// Commit publishes a JSON value and one private record atomically.
func Commit(s Storage, key string, value any, secret SecretChange) error {
	return Host(s, "storage.commit", map[string]any{"key": key, "value": value, "secret": secret}, nil)
}

// GetSecret returns nil for a missing record.
func GetSecret(s Storage, id string) (*string, error) {
	v, err := field(s, "secret.get", map[string]string{"id": id}, "value")
	if err != nil || v == nil {
		return nil, err
	}
	value, ok := v.(string)
	if !ok {
		return nil, errStorage
	}
	return &value, nil
}

func UUID(s Storage) (string, error) {
	return stringField(s, "host.uuid", struct{}{}, "id")
}

// Cancelled is true unless the host explicitly confirms the request is active.
func Cancelled(s Storage) bool {
	v, err := field(s, "request.cancelled", struct{}{}, "cancelled")
	return err != nil || v != false
}

func Publish(s Storage, name string, state any) error {
	return Host(s, "state.publish", map[string]any{"name": name, "state": state}, nil)
}

// ReadUpload returns decoded bytes. Process the last chunk even when done is true.
func ReadUpload(s Storage, id string) (data []byte, done bool, err error) {
	var reply struct {
		Data *string `json:"data"`
		Done *bool   `json:"done"`
	}
	if err := Host(s, "upload.read", map[string]string{"id": id}, &reply); err != nil {
		return nil, false, err
	}
	if reply.Data == nil || reply.Done == nil {
		return nil, false, errStorage
	}
	data, err = base64.StdEncoding.Strict().DecodeString(*reply.Data)
	if err != nil || len(data) == 0 && !*reply.Done {
		return nil, false, errStorage
	}
	return data, *reply.Done, nil
}

func Seal(s Storage, value string) (string, error) {
	return stringField(s, "crypto.seal", map[string]string{"value": value}, "value")
}

func Open(s Storage, value string) (string, error) {
	return stringField(s, "crypto.open", map[string]string{"value": value}, "value")
}

func GetReferences(s Storage) (any, error) {
	return field(s, "references.get", struct{}{}, "value")
}

// SetReferences binds a value to the direct caller. Pass nil to clear it.
func SetReferences(s Storage, value any) error {
	return Host(s, "references.set", map[string]any{"value": value}, nil)
}

func ListReferences(s Storage) ([]any, error) {
	v, err := field(s, "references.list", struct{}{}, "values")
	if err != nil {
		return nil, err
	}
	values, ok := v.([]any)
	if !ok {
		return nil, errStorage
	}
	return values, nil
}

// Account requires an explicit account-read grant from the host.
func Account(s Storage) (string, error) {
	return stringField(s, "auth.account", struct{}{}, "username")
}
