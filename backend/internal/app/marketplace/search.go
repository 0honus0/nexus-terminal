package marketplace

import (
	"maps"
	"slices"
	"strings"

	"github.com/0honus0/nexus-terminal/backend/internal/infra/httpserver/api"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/catalog"
)

func (s *Service) searchCatalog(c httpapi.Request) {
	q := c.Query()
	for key, values := range q {
		if len(values) != 1 || (key != "keyword" && key != "kind" && key != "release") {
			c.Fail(400, "HTTP_INVALID_REQUEST")
			return
		}
	}
	kind, filter := q.Get("kind"), q.Get("release")
	if q.Has("kind") && kind != "application" && kind != "extension" || q.Has("release") && filter != "all" && filter != "stable" && filter != "prerelease" {
		c.Fail(400, "HTTP_INVALID_REQUEST")
		return
	}
	all, err := s.catalogIndex(c.Context())
	if err != nil {
		c.Fail(500, "HTTP_INTERNAL_ERROR")
		return
	}
	keyword := strings.ToLower(strings.TrimSpace(q.Get("keyword")))
	items := []catalog.Plugin{}
	for _, id := range slices.Sorted(maps.Keys(all.Plugins)) {
		row := catalog.Plugin{ID: id}
		var unavailable []catalog.Release
		for _, v := range all.Plugins[id] {
			if c.Context().Err() != nil {
				return
			}
			m := v.Package
			core, _, _ := strings.Cut(m.Version, "+")
			pre := strings.Contains(core, "-")
			if (kind != "" && m.Nexus.Kind != kind) || (filter == "stable" && pre) || (filter == "prerelease" && !pre) || !matches(m, keyword) {
				continue
			}
			// 前端按版本稳定排序；同版优先展示当前宿主可选的来源，保留其他来源供手动查看。
			// 仅复用安装计划的单包判断，不在搜索过程中解析依赖或修改安装来源。
			if len(all.Repositories) > 1 && len(all.Plugins[id]) > 1 && !v.Selectable() {
				unavailable = append(unavailable, v)
				continue
			}
			row.Versions = append(row.Versions, v)
		}
		row.Versions = append(row.Versions, unavailable...)
		if len(row.Versions) > 0 {
			items = append(items, row)
		}
	}
	c.JSON(map[string]any{"items": items})
}

func matches(m catalog.Manifest, keyword string) bool {
	if keyword == "" {
		return true
	}
	fields := []string{m.Name, m.DisplayName, m.Description}
	for _, t := range m.Nexus.I18n {
		fields = append(fields, t.DisplayName, t.Description)
	}
	return strings.Contains(strings.ToLower(strings.Join(fields, " ")), keyword)
}
