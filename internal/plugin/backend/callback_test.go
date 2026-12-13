package backend

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSecretScopes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "backend.key")
	s := Service{KeyPath: path}
	sealed, err := s.Seal(credentials, "test-value")
	if err != nil || strings.Contains(sealed, "test-value") {
		t.Fatal("invalid ciphertext", err)
	}
	again, err := s.Seal(credentials, "test-value")
	if err != nil || again == sealed {
		t.Fatal("nonce reused")
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 || info.Size() != 32 {
		t.Fatal("invalid master key file", err)
	}
	restarted := Service{KeyPath: path}
	got, err := restarted.Open(credentials, sealed)
	if err != nil || got != "test-value" {
		t.Fatal("cannot reopen saved data", err)
	}
	if _, err := restarted.Open(connections, sealed); err == nil {
		t.Fatal("cross-plugin decryption")
	}
	if _, err := restarted.Open(credentials, sealed+"AA"); err == nil {
		t.Fatal("modified ciphertext accepted")
	}
}

func TestDependencyCallbackScopes(t *testing.T) {
	s := Service{}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	caller := Instance{service: &s, id: "@test/client", dependsOn: map[string]string{credentials: "*"}, request: ctx}
	invoke := func(id, method string) error {
		data, _ := json.Marshal(map[string]any{"pluginId": id, "method": method, "input": map[string]string{}})
		_, err := caller.callback("plugin.call", data)
		return err
	}
	for _, v := range []struct{ id, method string }{
		{caller.id, "get"}, {connections, "list"}, {credentials, "resolve"}, {credentials, "connections.references"}, {credentials, "auth.status"},
	} {
		if err := invoke(v.id, v.method); !errors.Is(err, errInvalid) {
			t.Fatal(v, err)
		}
	}
	if err := invoke(credentials, "get"); !errors.Is(err, errUnavailable) {
		t.Fatal(err)
	}
	if _, err := caller.callback("auth.account", nil); err == nil {
		t.Fatal("ordinary plugin read login identity")
	}
	cancel()
	state, err := caller.callback("request.cancelled", []byte("{}"))
	if err != nil || string(state) != `{"cancelled":true}` {
		t.Fatal(string(state), err)
	}
	if err := invoke(credentials, "get"); !errors.Is(err, errInvalid) {
		t.Fatal(err)
	}
	caller.request = context.WithValue(t.Context(), stopKey{}, true)
	if _, err := caller.callback("storage.set", []byte(`{"key":"x","value":1}`)); err == nil {
		t.Fatal("write after retirement")
	}
}

func TestResponseHeaders(t *testing.T) {
	w := httptest.NewRecorder()
	respond(t.Context(), w, nil, "GET", []byte(`{"status":200,"data":"aGk=","headers":{"Content-Type":"text/html","Set-Cookie":"other=1","Location":"https://invalid","Content-Range":"bad\r\nInjected: true"}}`))
	if w.Code != 200 || w.Body.String() != "hi" || w.Header().Get("Content-Type") != "application/octet-stream" || w.Header().Get("Set-Cookie") != "" || w.Header().Get("Location") != "" || w.Header().Get("Content-Range") != "" {
		t.Fatal(w)
	}
}

func TestKeyPublicationNeverReplacesExistingData(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "backend.key")
	if err := os.WriteFile(path, []byte("short"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := publishKey(path, make([]byte, 32)); !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
	s := Service{KeyPath: path}
	if _, err := s.encryption(); err == nil {
		t.Fatal("short key accepted")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "short" {
		t.Fatal("key replaced", err)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
		t.Fatal("staged key left behind", err)
	}
}

const (
	connections = "@nexus-terminal/connections"
	credentials = "@nexus-terminal/credentials"
)
