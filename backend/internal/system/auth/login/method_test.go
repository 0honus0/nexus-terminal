package login

import "testing"

type testProvider struct{ Provider }

func TestResolveRejectsAmbiguousOrReservedMethods(t *testing.T) {
	unique := Candidate{Method: Method{Spec: Spec{ID: "one", Start: "begin", Finish: "end"}, PluginID: "primary", Provider: testProvider{}}, PublicDependencies: true}
	hidden := unique
	hidden.PluginID = "secondary"
	hidden.PublicDependencies = false
	reserved := unique
	reserved.ID = "password"
	other := unique
	other.ID = "two"
	got := Resolve([]Candidate{unique, hidden, reserved, other})
	if len(got) != 1 || got[0].ID != "two" {
		t.Fatalf("unexpected methods: %+v", got)
	}
}
