package registry

import (
	"testing"

	"github.com/0honus0/nexus-terminal/backend/internal/plugin/runtime"
	"github.com/0honus0/nexus-terminal/backend/internal/system/auth/login"
)

func TestDuplicateLoginWithdrawn(t *testing.T) {
	p := plugin{enabled: true, entryURL: "/entry", login: new(runtime.Instance)}
	p.pkg.Nexus.Login = &login.Spec{ID: "duplicate", Start: "begin", Finish: "finish"}
	if len((registry{"first": p}).logins()) != 1 {
		t.Fatal("unique method missing")
	}
	if methods := (registry{"first": p, "second": p}).logins(); len(methods) != 0 {
		t.Fatal("ambiguous login method registered")
	}
}
