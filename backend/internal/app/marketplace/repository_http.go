package marketplace

import (
	"database/sql"
	"errors"
	"strings"

	"github.com/0honus0/nexus-terminal/backend/internal/infra/httpserver/api"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/catalog"
	"github.com/google/uuid"
)

func (s *Service) registerRepositories(routes httpapi.Routes) {
	routes.GET("/repositories", s.listRepositories)
	routes.POST("/repositories", s.addRepository)
	routes.PATCH("/repositories/{id}", s.updateRepository)
	routes.DELETE("/repositories/{id}", s.removeRepository)
	routes.POST("/repositories/{id}/refresh", s.refreshRepository)
	routes.GET("/plugins", s.searchCatalog)
}

func (s *Service) listRepositories(c httpapi.Request) {

	items, err := s.repositories(c.Context())
	if err != nil {
		c.Fail(500, "HTTP_INTERNAL_ERROR")
		return
	}
	c.JSON(map[string]any{"items": items})
}

func repositoryFailure(c httpapi.Request, code string, err error) bool {
	switch {
	case errors.Is(err, sql.ErrNoRows):
		c.Fail(404, "MARKETPLACE_REPOSITORY_NOT_FOUND")
	case errors.Is(err, errDuplicate):
		c.Fail(409, "MARKETPLACE_REPOSITORY_ALREADY_EXISTS")
	case err != nil:
		c.Fail(500, "HTTP_INTERNAL_ERROR")
	case code != "":
		fetchFailure(c, code)
	default:
		return false
	}
	return true
}

func (s *Service) addRepository(c httpapi.Request) {
	var input struct {
		URL string `json:"url"`
	}
	if !c.Decode(&input) {
		return
	}
	u, ok := catalog.RepositoryURL(input.URL)
	if !ok {
		c.Fail(400, "HTTP_INVALID_REQUEST")
		return
	}
	repo := catalog.Repository{ID: uuid.NewString(), URL: u.String(), Label: u.Hostname(), Official: u.String() == officialURL}

	code, err := s.add(c.Context(), repo)
	if !repositoryFailure(c, code, err) {
		c.JSONStatus(201, repo)
	}
}

func (s *Service) updateRepository(c httpapi.Request) {
	var input struct {
		URL   string `json:"url"`
		Label string `json:"label"`
	}
	if !c.Decode(&input) {
		return
	}
	u, ok := catalog.RepositoryURL(input.URL)
	id, label := c.PathValue("id"), strings.TrimSpace(input.Label)
	if !catalog.ValidRepositoryID(id) || !ok || label == "" {
		c.Fail(400, "HTTP_INVALID_REQUEST")
		return
	}

	if !repositoryFailure(c, "", s.writeRepository(c.Context(), id, u.String(), label)) {
		c.JSON(catalog.Repository{ID: id, URL: u.String(), Label: label, Official: u.String() == officialURL})
	}
}

func (s *Service) removeRepository(c httpapi.Request) {
	id := c.PathValue("id")
	if !catalog.ValidRepositoryID(id) {
		c.Fail(400, "HTTP_INVALID_REQUEST")
		return
	}

	if !repositoryFailure(c, "", s.deleteRepository(c.Context(), id)) {
		c.NoContent()
	}
}

func (s *Service) refreshRepository(c httpapi.Request) {
	id := c.PathValue("id")
	if !catalog.ValidRepositoryID(id) {
		c.Fail(400, "HTTP_INVALID_REQUEST")
		return
	}

	code, err := s.refresh(c.Context(), id)
	if !repositoryFailure(c, code, err) {
		c.NoContent()
	}
}

func fetchFailure(c httpapi.Request, code string) {
	status := 502
	if code == "MARKETPLACE_REPOSITORY_FETCH_TIMEOUT" {
		status = 504
	}
	c.Fail(status, code)
}
