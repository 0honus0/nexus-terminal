package registry

import (
	"context"
	"maps"
	"slices"

	"github.com/0honus0/nexus-terminal/backend/internal/plugin/catalog"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/registry/api"
	"github.com/Masterminds/semver/v3"
)

func (p plugin) running() bool {
	return p.enabled && p.issue == "" && p.blocked == nil
}

// 先就绪提供方，再启动消费者。关闭按旧图倒序，升级按新图正序。
// 市场计划拒绝循环，恢复安装时也要单独隔离异常依赖链。
func (items registry) order() ([]string, map[string]bool) {
	done := map[string]bool{}
	cycles := map[string]bool{}
	visiting := map[string]int{}
	var order, stack []string
	var visit func(string)
	visit = func(id string) {
		if done[id] {
			return
		}
		if index, ok := visiting[id]; ok {
			for _, member := range stack[index:] {
				cycles[member] = true
			}
			return
		}
		visiting[id] = len(stack)
		stack = append(stack, id)
		for _, dep := range slices.Sorted(maps.Keys(items[id].pkg.Nexus.DependsOn)) {
			if _, ok := items[dep]; ok {
				visit(dep)
			}
		}
		stack = stack[:len(stack)-1]
		delete(visiting, id)
		done[id] = true
		order = append(order, id)
	}
	for _, id := range slices.Sorted(maps.Keys(items)) {
		visit(id)
	}
	return order, cycles
}

func (items registry) dependencyIssue(id string, cycles map[string]bool) *registryapi.RuntimeIssue {
	if cycles[id] {
		return &registryapi.RuntimeIssue{Code: "PLUGIN_DEPENDENCY_CYCLE", PluginID: id}
	}
	deps := items[id].pkg.Nexus.DependsOn
	for _, dep := range slices.Sorted(maps.Keys(deps)) {
		provider := items[dep]
		if !provider.running() {
			return &registryapi.RuntimeIssue{Code: "PLUGIN_DEPENDENCY_NOT_RUNNING", PluginID: dep}
		}
		constraint, err := semver.NewConstraint(deps[dep])
		version, bad := semver.StrictNewVersion(provider.pkg.Version)
		if err != nil || bad != nil || !constraint.Check(version) {
			return &registryapi.RuntimeIssue{Code: "PLUGIN_DEPENDENCY_VERSION_MISMATCH", PluginID: dep, Required: deps[dep], Actual: provider.pkg.Version}
		}
	}
	return nil
}

// 依赖中断只撤回入口，保留启用意图。提供方重新可用后恢复整个依赖闭包。
// 新版本不能启动时保留旧版本；启动时和此前已失败的间接消费者单独记录故障。
func (s *Service) prepare(ctx context.Context, previous, next registry, roots []string, batch *activations) string {
	direct := map[string]bool{}
	batch.changed = map[string]bool{}
	for _, id := range roots {
		direct[id] = true
		batch.changed[id] = true
	}
	for _, id := range catalog.Affected(roots, next.baseline()) {
		batch.changed[id] = true
	}
	order, cycles := next.order()
	for _, id := range order {
		if !batch.changed[id] {
			continue
		}
		if ctx.Err() != nil {
			return failed
		}
		p := next[id]
		p.entryURL, p.entryRevision = "", ""
		p.issue, p.blocked, p.authReady, p.login = "", nil, false, nil
		if p.enabled {
			p.blocked = next.dependencyIssue(id, cycles)
		}
		next[id] = p
		if !p.running() {
			// 未启用或受阻的新包也必须先通过注册。验证实例不发布，不启动定时任务。
			if previous != nil && previous[id].key != p.key && p.pkg.Native() {
				instance, err := s.prepareBackend(ctx, p)
				if err != nil {
					return assetIssue(err, invalidBackend)
				}
				instance.Close()
			}
			continue
		}
		if issue := s.stage(ctx, next, id, batch); issue != "" {
			if previous != nil && (direct[id] || previous[id].running()) {
				return issue
			}
			p.issue = issue
			next[id] = p
		}
	}
	if ctx.Err() != nil {
		return failed
	}
	return ""
}
