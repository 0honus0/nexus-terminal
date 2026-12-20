package nexus

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestDispatch(t *testing.T) {
	var retained Storage
	instance := backend{handle: func(store Storage, req Request) Response {
		retained = store
		if req.Path != "/layouts/wide" || req.Body["version"] != float64(4) {
			t.Fatal(req)
		}
		return Response{Status: 204}
	}}
	for _, req := range []struct {
		input string
		want  int
	}{
		{`{"method":"PUT","path":"/layouts/wide","query":{},"body":{"version":4}}`, 204},
		{`{"method":"GET","path":"/layouts/wide","body":[]}`, 400},
		{`{"method":"GET","path":"/layouts/wide","extra":true}`, 400},
		{`{"method":"GET","path":"/layouts/wide"}{}`, 400},
		{`null`, 400},
	} {
		var response Response
		if err := json.Unmarshal(instance.dispatch("http.handle", []byte(req.input)), &response); err != nil || response.Status != req.want {
			t.Fatalf("dispatch %q = %+v, %v", req.input, response, err)
		}
	}
	if retained == nil {
		t.Fatal("no storage provided")
	}
	if _, err := retained.Get("key"); !errors.Is(err, errStorage) {
		t.Fatal("storage remained active")
	}
	if instance.dispatch("unknown", nil) != nil {
		t.Fatal("unknown method accepted")
	}
}

func TestProviderDispatch(t *testing.T) {
	var calls []string
	b := backend{name: "@test/demo", version: "0.0.2",
		rpc: func(s Storage, method string, input map[string]any) Response {
			if method != "read" || input["id"] != "record" {
				t.Fatal(method, input)
			}
			return Response{Status: 200, Body: input}
		},
		socket: func(s Storage, r SocketRequest) SocketResponse {
			if r.Event == "poll" {
				return SocketResponse{PollAfterMS: 1000}
			}
			return SocketResponse{Frames: []Frame{{Data: r.Data, Binary: true}}}
		},
		stream: func(s Storage, r StreamRequest) StreamResponse {
			return StreamResponse{Done: true, Data: []byte(r.ID)}
		},
		onTick: func(Storage) { calls = append(calls, "tick") },
		onStop: func(Storage) { calls = append(calls, "stop") },
	}
	var info struct{ Methods []string }
	if err := json.Unmarshal(b.dispatch("plugin.register", nil), &info); err != nil || len(info.Methods) != 5 {
		t.Fatal(info, err)
	}
	for _, tc := range []struct{ name, in, want string }{
		{"rpc.handle", `{"method":"read","input":{"id":"record"}}`, `{"status":200,"body":{"id":"record"}}`},
		{"ws.handle", `{"id":"ws","event":"message","data":"AQI="}`, `{"frames":[{"data":"AQI=","binary":true}]}`},
		{"ws.handle", `{"id":"ws","event":"poll"}`, `{"pollAfterMs":1000}`},
		{"stream.handle", `{"id":"id","event":"read"}`, `{"data":"aWQ=","done":true}`},
		{"plugin.tick", "{}", "{}"}, {"plugin.stop", "{}", "{}"},
		{"rpc.handle", `{"method":""}`, ""}, {"ws.handle", "{}", ""}, {"stream.handle", "{}", ""},
	} {
		if got := string(b.dispatch(tc.name, []byte(tc.in))); got != tc.want {
			t.Fatal(tc.name, got)
		}
	}
	if len(calls) != 2 || calls[0] != "tick" || calls[1] != "stop" {
		t.Fatal(calls)
	}
}

func TestEmptyBinaryResponse(t *testing.T) {
	for _, tc := range []struct {
		data []byte
		want string
	}{
		{nil, `{"status":200,"body":null}`},
		{[]byte{}, `{"status":200,"body":null,"data":""}`},
	} {
		got, err := json.Marshal(Response{Status: 200, Data: tc.data})
		if err != nil || string(got) != tc.want {
			t.Fatalf("got %s, want %s, err %v", got, tc.want, err)
		}
	}
}

func TestLoginChallengeResponse(t *testing.T) {
	b := backend{ready: func(_ Storage, origin string) bool { return origin == "https://site.test" }, login: func(Storage, Request) Response {
		return Response{Status: 200, ChallengeID: "opaque-id", Body: map[string]string{"redirect": "local"}}
	}}
	if got := string(b.dispatch("login.status", []byte(`{"origin":"https://site.test"}`))); got != `{"status":200,"body":{"ready":true}}` {
		t.Fatal(got)
	}
	if b.dispatch("rpc.handle", []byte(`{"method":"login.handle"}`)) != nil {
		t.Fatal("login exposed as RPC")
	}
	raw := b.dispatch("login.handle", []byte(`{"method":"POST","path":"/auth/start","body":{}}`))
	var response map[string]any
	if err := json.Unmarshal(raw, &response); err != nil || response["challengeId"] != "opaque-id" || response["authenticated"] != nil {
		t.Fatal(string(raw), err)
	}
}
