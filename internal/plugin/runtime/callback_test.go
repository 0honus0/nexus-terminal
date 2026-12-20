package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"testing"
)

func TestDependencyCallbackScopes(t *testing.T) {
	const provider = "@test/provider"
	s := Service{Username: func(context.Context) (string, error) { return "owner", nil }}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	caller := Instance{service: &s, id: "@test/client", dependsOn: map[string]string{provider: "*"}, request: ctx}
	invoke := func(id, method string) error {
		data, _ := json.Marshal(map[string]any{"pluginId": id, "method": method, "input": map[string]string{}})
		_, err := caller.callback("plugin.call", data)
		return err
	}
	for _, v := range []struct{ id, method string }{
		{caller.id, "get"}, {"@test/undeclared", "list"}, {provider, "auth.status"},
	} {
		if err := invoke(v.id, v.method); !errors.Is(err, errInvalid) {
			t.Fatal(v, err)
		}
	}
	for _, method := range []string{"get", "resolve", "references"} {
		if err := invoke(provider, method); !errors.Is(err, errUnavailable) {
			t.Fatal(method, err)
		}
	}
	if _, err := caller.callback("auth.account", nil); err == nil {
		t.Fatal("anonymous plugin read login identity")
	}
	caller.request = context.WithValue(ctx, accountKey{}, true)
	if v, err := caller.callback("auth.account", nil); err != nil || string(v) != `{"username":"owner"}` {
		t.Fatal(string(v), err)
	}
	cancel()
	state, err := caller.callback("request.cancelled", []byte("{}"))
	if err != nil || string(state) != `{"cancelled":true}` {
		t.Fatal(string(state), err)
	}
	if err := invoke(provider, "get"); !errors.Is(err, errInvalid) {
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
