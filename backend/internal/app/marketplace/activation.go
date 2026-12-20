package marketplace

import (
	"context"
	"errors"
	"maps"
	"slices"

	"github.com/0honus0/nexus-terminal/backend/internal/platform/version"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/assets"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/runtime"
)

const invalidBackend = "MARKETPLACE_BACKEND_INVALID"

// Expose only known package failures, including when the caller added context.
func assetIssue(err error, fallback string) string {
	switch {
	case errors.Is(err, assets.ErrMissing):
		return "MARKETPLACE_PACKAGE_MISSING"
	case errors.Is(err, assets.ErrPackage):
		return "MARKETPLACE_PACKAGE_INVALID"
	case errors.Is(err, assets.ErrIdentity):
		return "MARKETPLACE_PACKAGE_IDENTITY_MISMATCH"
	case errors.Is(err, assets.ErrFetch):
		return "MARKETPLACE_PLUGIN_FETCH_FAILED"
	case errors.Is(err, assets.ErrFrontend):
		return "MARKETPLACE_FRONTEND_INVALID"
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
		return "MARKETPLACE_PACKAGE_INVALID"
	}
	if !p.pkg.Supported() {
		return invalidBackend
	}
	if p.pkg.Nexus.Entry.Frontend != "" {
		entry, err := s.Assets.Stage(p.key, p.pkg)
		if err != nil {
			return assetIssue(err, "MARKETPLACE_FRONTEND_INVALID")
		}
		a.entry = entry
		p.entryURL = frontendBase + entry.Path()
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
	s.mu.Lock()
	s.installed = next
	s.logins = next.logins()
	s.public = next.publicEntries(s.logins)
	s.authRevision++
	s.mu.Unlock()
	s.RefreshAuth(ctx)
}

type readiness struct {
	State  string               `json:"state"`
	Reason *configurationReason `json:"reason,omitempty"`
}

type configurationReason struct {
	Code string `json:"code"`
}

type runtimeIssue struct {
	Code     string `json:"code"`
	PluginID string `json:"pluginId"`
	Required string `json:"required,omitempty"`
	Actual   string `json:"actual,omitempty"`
}

type runtimeInfo struct {
	ID        string         `json:"pluginId"`
	Version   string         `json:"version"`
	Runtime   string         `json:"runtime"`
	Readiness readiness      `json:"readiness"`
	Issues    []runtimeIssue `json:"issues"`
}

func ready(id, v string) runtimeInfo {
	return runtimeInfo{ID: id, Version: v, Runtime: "running", Readiness: readiness{State: "ready"}, Issues: []runtimeIssue{}}
}

func (p plugin) runtime() *runtimeInfo {
	if !p.enabled || !p.pkg.Native() {
		return nil
	}
	info := ready(p.pkg.Name, p.pkg.Version)
	if !p.running() {
		info.Runtime = "failed"
		info.Readiness.State = "pending"
		info.Issues = []runtimeIssue{{Code: "PLUGIN_START_FAILED", PluginID: p.pkg.Name}}
		if p.blocked != nil {
			info.Issues[0] = *p.blocked
		}
	} else if p.pkg.Nexus.Login != nil && !p.authReady {
		info.Readiness = readiness{State: "pending", Reason: &configurationReason{Code: "PLUGIN_CONFIGURATION_REQUIRED"}}
	}
	return &info
}

func (s *Service) publishRegistry(installed registry) {
	runtimes := make([]runtimeInfo, 0, len(s.Builtins)+len(installed))
	for _, id := range s.Builtins {
		runtimes = append(runtimes, ready(id, version.Host))
	}
	frontends := make([]frontend, 0, len(installed))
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
	s.Publish("", "plugin.runtime", runtimes)
	s.Publish(PluginID, "marketplace.frontends", frontends)
}
