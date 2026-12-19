package nexus

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/0honus0/nexus-terminal/sdk/go/testdata/host"
)

type probe struct {
	Storage
	t                    *testing.T
	method, input, reply string
}

func (p probe) Host(method string, input, output any) error {
	p.t.Helper()
	raw, err := json.Marshal(input)
	var got, want any
	if err != nil || method != p.method || json.Unmarshal(raw, &got) != nil || json.Unmarshal([]byte(p.input), &want) != nil || !reflect.DeepEqual(got, want) {
		p.t.Fatalf("callback %s %s, want %s %s", method, raw, p.method, p.input)
	}
	if output == nil {
		return nil
	}
	return json.Unmarshal([]byte(p.reply), output)
}

func TestHostRequests(t *testing.T) {
	expect := func(method, input, reply string) Storage { return probe{nil, t, method, input, reply} }
	if err := Delete(expect("storage.delete", `{"key":"a"}`, ""), "a"); err != nil {
		t.Fatal(err)
	}
	if err := Commit(expect("storage.commit", `{"key":"a","value":1,"secret":{"id":"b","value":null}}`, ""), "a", 1, SecretChange{ID: "b"}); err != nil {
		t.Fatal(err)
	}
	v := "secret"
	if err := Commit(expect("storage.commit", `{"key":"a","value":2,"secret":{"id":"b","value":"secret"}}`, ""), "a", 2, SecretChange{ID: "b", Value: &v}); err != nil {
		t.Fatal(err)
	}
	if got, err := GetSecret(expect("secret.get", `{"id":"b"}`, `{"value":"secret"}`), "b"); err != nil || got == nil || *got != v {
		t.Fatal(got, err)
	}
	if id, err := UUID(expect("host.uuid", "{}", `{"id":"token"}`)); err != nil || id != "token" {
		t.Fatal(id, err)
	}
	if Cancelled(expect("request.cancelled", "{}", `{"cancelled":false}`)) {
		t.Fatal("active request reported cancelled")
	}
	if err := Publish(expect("state.publish", `{"name":"items","state":1}`, ""), "items", 1); err != nil {
		t.Fatal(err)
	}
	if got := Call(expect("plugin.call", `{"pluginId":"provider","method":"read","input":1}`, `{"status":409,"body":"busy"}`), "provider", "read", 1); got.Status != 409 || got.Body != "busy" {
		t.Fatal(got)
	}
	if data, done, err := ReadUpload(expect("upload.read", `{"id":"stream"}`, `{"data":"YQ==","done":true}`), "stream"); err != nil || !done || string(data) != "a" {
		t.Fatal(data, done, err)
	}
	if got, err := Seal(expect("crypto.seal", `{"value":"a"}`, `{"value":"b"}`), "a"); err != nil || got != "b" {
		t.Fatal(got, err)
	}
	if got, err := Open(expect("crypto.open", `{"value":"b"}`, `{"value":"a"}`), "b"); err != nil || got != "a" {
		t.Fatal(got, err)
	}
	if got, err := GetReferences(expect("references.get", "{}", `{"value":null}`)); err != nil || got != nil {
		t.Fatal(got, err)
	}
	if err := SetReferences(expect("references.set", `{"value":null}`, ""), nil); err != nil {
		t.Fatal(err)
	}
	if got, err := ListReferences(expect("references.list", "{}", `{"values":[1]}`)); err != nil || len(got) != 1 || got[0] != float64(1) {
		t.Fatal(got, err)
	}
	if name, err := Account(expect("auth.account", "{}", `{"username":""}`)); err != nil || name != "" {
		t.Fatal(name, err)
	}
}

func TestHostReplyValidation(t *testing.T) {
	if !host.Start() {
		t.Fatal("ABI setup failed")
	}
	defer host.Stop()
	s := &storage{}
	defer s.close()
	host.Reply(`{"value":null}`)
	if v, err := GetSecret(s, "a"); err != nil || v != nil {
		t.Fatal(v, err)
	}
	if _, err := Open(s, "a"); err == nil {
		t.Fatal("accepted null string")
	}
	for _, reply := range []string{`{}`, `{"value":false}`} {
		host.Reply(reply)
		if _, err := GetSecret(s, "a"); err == nil {
			t.Fatal(reply)
		}
	}
	host.Reply(`{}`)
	if _, err := GetReferences(s); err == nil {
		t.Fatal("accepted missing reference field")
	}
	if _, err := ListReferences(s); err == nil {
		t.Fatal("accepted missing references list")
	}
	for _, reply := range []string{`{}`, `{"cancelled":"false"}`, `{"cancelled":true}`, `{"cancelled":null}`} {
		host.Reply(reply)
		if !Cancelled(s) {
			t.Fatal(reply)
		}
	}
	for _, reply := range []string{`{"data":"YQ=="}`, `{"done":true}`, `{"data":"!","done":true}`, `{"data":"","done":false}`} {
		host.Reply(reply)
		if _, _, err := ReadUpload(s, "stream"); err == nil {
			t.Fatal(reply)
		}
	}
	host.Reply(`{"status":600}`)
	if got := Call(s, "provider", "read", nil); got.Status != 503 {
		t.Fatal(got)
	}
	s.close()
	if !Cancelled(s) || Publish(s, "name", 1) == nil {
		t.Fatal("closed callback still active")
	}
}
