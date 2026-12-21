package store

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/0honus0/nexus-terminal/backend/internal/plugin/store/api"
)

// Documents binds registration to one owner. Private records do not need
// registration. Only modules with additional tables provide a document.
func (s *Service) Documents(owner string) storeapi.Documents {
	return documents{store: s, owner: owner}
}

type documents struct {
	store *Service
	owner string
}

func (d documents) Register(doc storeapi.Document) error {
	s := d.store
	if s.sealed || d.owner == "" || doc == nil || doc.DocumentName() == "" || doc.DocumentName() == "storage" || doc.DocumentVersion() < 1 {
		return errors.New("store: invalid document registration")
	}
	for _, source := range s.sources {
		if source.Owner == d.owner {
			return errors.New("store: duplicate document owner")
		}
	}
	s.sources = append(s.sources, storeapi.Source{Owner: d.owner, Document: struct{ storeapi.Document }{doc}})
	return nil
}

// Init seals the registration phase before any linked application starts.
// The owner order also determines the lock order for multi-table restores.
func (s *Service) Init(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	slices.SortFunc(s.sources, func(a, b storeapi.Source) int { return strings.Compare(a.Owner, b.Owner) })
	s.sealed = true
	return nil
}

func (d documents) Sources() []storeapi.Source {
	return slices.Clone(d.store.sources)
}
