package runtime

import (
	"context"
	"testing"
)

func TestReferencesFollowImmediateCaller(t *testing.T) {
	s := Service{Storage: testStorage(t), active: map[string]*Instance{}}
	p := Instance{service: &s, id: "@test/provider", request: t.Context()}
	caller := &Instance{service: &s, id: "@test/immediate", dependsOn: map[string]string{p.id: "*"}}
	s.active[caller.id] = caller
	input := []byte(`{"consumer":"@test/ancestor","value":[1]}`)
	if _, err := p.callback("references.set", input); err == nil {
		t.Fatal("accepted unauthenticated caller")
	}
	p.request = context.WithValue(t.Context(), callerKey{}, caller)
	if _, err := p.callback("references.set", input); err != nil {
		t.Fatal(err)
	}
	if got, err := p.callback("references.get", nil); err != nil || string(got) != `{"value":[1]}` {
		t.Fatal("request chose caller", err)
	}
	if got, err := p.callback("references.list", nil); err != nil || string(got) != `{"values":[[1]]}` {
		t.Fatal(string(got), err)
	}
	ctx, cancel := context.WithCancel(p.request)
	cancel()
	p.request = ctx
	if _, err := p.callback("references.set", input); err == nil {
		t.Fatal("cancelled caller")
	}
	p.request = context.WithValue(t.Context(), callerKey{}, caller)
	delete(s.active, caller.id)
	if _, err := p.callback("references.get", nil); err == nil {
		t.Fatal("retired caller")
	}
}
