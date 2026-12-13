package policy

import (
	"regexp"
	"testing"
)

func TestGrants(t *testing.T) {
	ids := map[string]bool{"password": true}
	names := map[string]bool{}
	valid := regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_-]*$")
	for _, m := range LoginMethods() {
		if ids[m.ID] || names[m.PluginID] || m.PluginID == "" || !valid.MatchString(m.ID) || !valid.MatchString(m.Start) || !valid.MatchString(m.Finish) || m.Start == m.Finish {
			t.Fatal(m)
		}
		ids[m.ID] = true
		names[m.PluginID] = true
		if got, ok := LoginFor(m.PluginID); !ok || got != m {
			t.Fatal(m)
		}
	}
	if _, ok := LoginFor("@test/untrusted"); ok {
		t.Fatal("unexpected login grant")
	}
	if m, _ := LoginFor("@nexus-terminal/oidc"); m.ReadAccount {
		t.Fatal("unexpected account grant")
	}
}
