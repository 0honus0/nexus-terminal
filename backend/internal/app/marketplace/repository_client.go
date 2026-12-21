package marketplace

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/0honus0/nexus-terminal/backend/internal/plugin/catalog"
)

const (
	invalidCatalog = "MARKETPLACE_REPOSITORY_CATALOG_INVALID"
	maxCatalog     = 8 << 20
)

func (s *Service) fetchCatalog(parent context.Context, address string) (string, string) {
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	stop := context.AfterFunc(s.downloads, cancel)
	defer stop()
	if s.downloads.Err() != nil {
		return "", "MARKETPLACE_REPOSITORY_FETCH_FAILED"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return "", "MARKETPLACE_REPOSITORY_FETCH_FAILED"
	}
	res, err := s.app.Host.Client.Do(req)
	var body []byte
	if err == nil {
		defer res.Body.Close()
		switch res.StatusCode {
		case 401, 403:
			return "", "MARKETPLACE_REPOSITORY_ACCESS_DENIED"
		case 404, 410:
			return "", "MARKETPLACE_REPOSITORY_CATALOG_NOT_FOUND"
		case 429:
			return "", "MARKETPLACE_REPOSITORY_RATE_LIMITED"
		}
		if res.StatusCode >= 500 {
			return "", "MARKETPLACE_REPOSITORY_SERVICE_UNAVAILABLE"
		}
		if res.StatusCode < 200 || res.StatusCode >= 300 {
			return "", "MARKETPLACE_REPOSITORY_HTTP_FAILED"
		}
		body, err = io.ReadAll(io.LimitReader(res.Body, maxCatalog+1))
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "", "MARKETPLACE_REPOSITORY_FETCH_TIMEOUT"
	}
	if err != nil || ctx.Err() != nil {
		return "", "MARKETPLACE_REPOSITORY_FETCH_FAILED"
	}
	var items []catalog.Plugin
	if len(body) > maxCatalog || json.Unmarshal(body, &items) != nil || catalog.Validate(items) != nil {
		return "", invalidCatalog
	}
	// 只保存本体使用的清单字段，来源始终由数据库记录决定。
	for i := range items {
		for j := range items[i].Versions {
			items[i].Versions[j].RepositoryID = ""
		}
	}
	raw, err := json.Marshal(items)
	if err != nil {
		return "", invalidCatalog
	}
	if ctx.Err() != nil || s.downloads.Err() != nil {
		return "", "MARKETPLACE_REPOSITORY_FETCH_FAILED"
	}
	return string(raw), ""
}
