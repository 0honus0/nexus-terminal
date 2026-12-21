package registry

import (
	"context"
	"errors"
	"maps"
	"slices"

	"github.com/0honus0/nexus-terminal/backend/internal/plugin/assets"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/catalog"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/registry/api"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/runtime"
	"github.com/0honus0/nexus-terminal/backend/internal/system/version"
)

const invalidBackend = "PLUGIN_BACKEND_INVALID"

// Expose only known package failures, including when the caller added context.
func assetIssue(err error, fallback string) string {
	switch {
	case errors.Is(err, assets.ErrMissing):
		return "PLUGIN_PACKAGE_MISSING"
	case errors.Is(err, assets.ErrPackage):
		return "PLUGIN_PACKAGE_INVALID"
	case errors.Is(err, assets.ErrIdentity):
		return "PLUGIN_PACKAGE_IDENTITY_MISMATCH"
	case errors.Is(err, assets.ErrFetch):
		return "PLUGIN_FETCH_FAILED"
	case errors.Is(err, assets.ErrFrontend):
		return "PLUGIN_FRONTEND_INVALID"
	default:
		return fallback
	}
}

// 一次变更持有尚未发布的静态入口、原生实例和旧实例的恢复句柄。
// 数据库事务之前先完成可能失败的准备，事务提交后仅移交所有权。
type activation struct {
	id       string
	entry    *assets.Entry
	instance *runtime.Instance
}

type paused struct {
	id     string
	resume func()
}

type activations struct {
	changed map[string]bool
	staged  []activation
	paused  []paused
}

func (batch *activations) discard() {
	for _, a := range slices.Backward(batch.paused) {
		a.resume()
	}
	for _, a := range slices.Backward(batch.staged) {
		if a.entry != nil {
			a.entry.Close()
		}
		if a.instance != nil {
			a.instance.Close()
		}
	}
}

// 先暂停消费者并排空调用，再暂停其提供方。此时尚未获取数据库连接。
func (s *Service) pause(previous registry, batch *activations) {
	order, _ := previous.order()
	for _, id := range slices.Backward(order) {
		p := previous[id]
		if !batch.changed[id] || !p.running() {
			continue
		}
		a := paused{id: id, resume: func() {}}
		if p.pkg.Native() {
			a.resume = s.Backends.Pause(id)
		}
		batch.paused = append(batch.paused, a)
	}
}

func (s *Service) prepareBackend(ctx context.Context, p plugin) (*runtime.Instance, error) {
	file, err := s.Assets.BackendSource(p.key, p.pkg)
	if err != nil {
		return nil, err
	}
	return s.Backends.Prepare(ctx, file, p.pkg)
}

func (s *Service) stage(ctx context.Context, next registry, id string, batch *activations) string {
	p := next[id]
	a := activation{id: id}
	// A restart after changing host versions must recheck the installed manifest.
	if !p.pkg.CompatibleSDK() {
		return "PLUGIN_PACKAGE_INVALID"
	}
	if !p.pkg.Supported() {
		return invalidBackend
	}
	if p.pkg.Nexus.Entry.Frontend != "" {
		entry, err := s.Assets.Stage(p.key, p.pkg)
		if err != nil {
			return assetIssue(err, "PLUGIN_FRONTEND_INVALID")
		}
		a.entry = entry
		p.entryURL = assets.FrontendBase + entry.Path()
		p.entryRevision = entry.Revision()
	}
	if p.pkg.Native() {
		var err error
		a.instance, err = s.prepareBackend(ctx, p)
		if err != nil {
			if a.entry != nil {
				a.entry.Close()
			}
			return assetIssue(err, invalidBackend)
		}
	}
	if p.pkg.Nexus.Login != nil {
		p.login = a.instance
	}
	next[id] = p
	batch.staged = append(batch.staged, a)
	return ""
}

func (s *Service) activate(ctx context.Context, next registry, batch *activations) {
	previous := s.snapshot()
	for _, a := range batch.paused {
		s.Assets.Activate(a.id, nil)
		if previous[a.id].pkg.Native() {
			s.Backends.Activate(a.id, nil)
		}
		a.resume()
	}
	batch.paused = nil
	for _, a := range batch.staged {
		if a.instance != nil {
			s.Backends.Activate(a.id, a.instance)
		}
		if a.entry != nil {
			s.Assets.Activate(a.id, a.entry)
		}
	}
	batch.staged = nil
	revision := catalog.Revision(next.baseline())
	s.mu.Lock()
	s.inventoryRevision = revision
	s.installed = next
	s.logins = next.logins()
	s.public = next.publicEntries(s.logins)
	s.authRevision++
	s.mu.Unlock()
	s.installations.PublishRevision(revision)
	s.ReadinessChanged(ctx)
}

func ready(id, v string) registryapi.RuntimeInfo {
	return registryapi.RuntimeInfo{ID: id, Version: v, Runtime: "running", Readiness: registryapi.Readiness{State: "ready"}, Issues: []registryapi.RuntimeIssue{}}
}

func (p plugin) runtime() *registryapi.RuntimeInfo {
	if !p.enabled || !p.pkg.Native() {
		return nil
	}
	info := ready(p.pkg.Name, p.pkg.Version)
	if !p.running() {
		info.Runtime = "failed"
		info.Readiness.State = "pending"
		info.Issues = []registryapi.RuntimeIssue{{Code: "PLUGIN_START_FAILED", PluginID: p.pkg.Name}}
		if p.blocked != nil {
			info.Issues[0] = *p.blocked
		}
	} else if p.pkg.Nexus.Login != nil && !p.authReady {
		info.Readiness = registryapi.Readiness{State: "pending", Reason: &registryapi.ConfigurationReason{Code: "PLUGIN_CONFIGURATION_REQUIRED"}}
	}
	return &info
}

func (s *Service) publishRegistry(installed registry) {
	runtimes := make([]registryapi.RuntimeInfo, 0, len(s.linked)+len(installed))
	for _, entry := range s.linked {
		runtimes = append(runtimes, ready(entry.id, version.Host))
	}
	frontends := make([]registryapi.Frontend, 0, len(installed))
	for _, id := range slices.Sorted(maps.Keys(installed)) {
		p := installed[id]
		if info := p.runtime(); info != nil {
			runtimes = append(runtimes, *info)
		}
		if !p.running() {
			continue
		}
		frontends = append(frontends, p.frontend())
	}
	s.app.State.Publish("", "plugin.runtime", runtimes)
	s.app.State.Publish("", "plugin.frontends", frontends)
}
