package marketplace

import (
	"context"
	"errors"

	"github.com/0honus0/nexus-terminal/backend/internal/plugin/catalog"
)

var errDuplicate = errors.New("repository already exists")

type refresh struct {
	cancel context.CancelFunc
}

func (s *Service) invalidateRefresh(id string) {
	if previous := s.refreshes[id]; previous != nil {
		previous.cancel()
		delete(s.refreshes, id)
	}
}

func (s *Service) add(ctx context.Context, repo catalog.Repository) (string, error) {
	exists, err := s.hasRepository(ctx, repo.URL)
	if err != nil {
		return "", err
	}
	if exists {
		return "", errDuplicate
	}
	data, code := s.fetchCatalog(ctx, repo.URL)
	if code != "" {
		return code, nil
	}
	return "", s.insertRepository(ctx, repo, data)
}

func (s *Service) refresh(parent context.Context, id string) (string, error) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	current := &refresh{cancel}
	s.repositoryMu.Lock()
	s.invalidateRefresh(id)
	s.refreshes[id] = current
	s.repositoryMu.Unlock()

	address, err := s.repositoryAddress(ctx, id)
	var data, code string
	if err == nil {
		data, code = s.fetchCatalog(ctx, address)
	}
	s.repositoryMu.Lock()
	defer s.repositoryMu.Unlock()
	if s.refreshes[id] != current {
		return "", nil
	}
	delete(s.refreshes, id)
	if err == nil && code == "" {
		err = s.saveCatalog(ctx, id, address, data)
	}
	return code, err
}
