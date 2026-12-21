package store

import (
	"testing"

	"github.com/0honus0/nexus-terminal/backend/internal/plugin/store/api"
)

type sampleDocument struct{ storeapi.Document }

func (sampleDocument) DocumentVersion() int { return 1 }

func (sampleDocument) DocumentName() string { return "prefs" }

func TestDocumentOwnerAndRegistrationLifetime(t *testing.T) {
	var service Service
	a, b := service.Documents("a"), service.Documents("b")
	for _, scope := range []storeapi.Documents{b, a} {
		if err := scope.Register(sampleDocument{}); err != nil {
			t.Fatal(err)
		}
	}
	if a.Register(sampleDocument{}) == nil {
		t.Fatal("duplicate owner")
	}
	if err := service.Init(t.Context()); err != nil {
		t.Fatal(err)
	}
	if service.Documents("c").Register(sampleDocument{}) == nil {
		t.Fatal("late registration")
	}
	sources := b.Sources()
	if len(sources) != 2 || sources[0].Owner != "a" || sources[1].Owner != "b" {
		t.Fatal(sources)
	}
	sources[0].Owner = "other"
	if a.Sources()[0].Owner != "a" {
		t.Fatal("modified registry through returned snapshot")
	}
}
