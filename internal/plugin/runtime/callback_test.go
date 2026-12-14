package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"testing"
)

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
		{caller.id, "get"}, {connections, "list"}, {credentials, "resolve"}, {credentials, "references"}, {credentials, "auth.status"},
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

const (
	connections = "@nexus-terminal/connections"
	credentials = "@nexus-terminal/credentials"
)
