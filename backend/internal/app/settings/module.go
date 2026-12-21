// Package settings owns preference and desktop layout revisions for the local account.
package settings

import (
	"context"
	"errors"
	"sync"

	"github.com/0honus0/nexus-terminal/backend/internal/hostapi"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/builtin"
)

const PluginID = "@nexus-terminal/settings"

func init() {
	builtin.Register(PluginID, func() builtin.Plugin { return new(Service) })
}

type Service struct {
	app *hostapi.AppContext

	// Serialize commits with delivery so a late writer cannot publish an older revision.
	unsubscribe func()
	write       sync.Mutex
	observers   map[*observer]struct{}
}

func (s *Service) Register(app *hostapi.AppContext) error {
	if s.app != nil {
		return errors.New("settings: already registered")
	}
	if app == nil || app.HTTP == nil || app.Host.DB == nil {
		return errors.New("settings: HTTP and database required")
	}
	if err := app.Host.DB.Register(initSchema); err != nil {
		return err
	}
	if app.Host.Documents != nil {
		if err := app.Host.Documents.Register(s); err != nil {
			return err
		}
	}
	s.app = app
	s.registerHTTP()
	return nil
}

type observer struct {
	publish func(topic string, value any)
}

// Subscribe delivers the current snapshot and subsequent committed revisions.
// Subscribers run synchronously and must not call back into the service.
// Desktop layout changes are intentionally outside this feed.
func (s *Service) Subscribe(ctx context.Context, publish func(topic string, value any)) (func(), error) {
	if publish == nil {
		return nil, errors.New("settings: missing subscriber")
	}
	s.write.Lock()
	defer s.write.Unlock()
	current, err := s.read(ctx)
	if err != nil {
		return nil, err
	}
	if s.observers == nil {
		s.observers = make(map[*observer]struct{})
	}
	sub := &observer{publish}
	sub.publish("preferences", current)
	s.observers[sub] = struct{}{}
	return func() {
		s.write.Lock()
		defer s.write.Unlock()
		delete(s.observers, sub)
	}, nil
}

func (s *Service) publish(current snapshot) {
	for sub := range s.observers {
		sub.publish("preferences", current)
	}
}

func (s *Service) Init(ctx context.Context) error {
	if s.app.State == nil {
		return nil
	}
	unsubscribe, err := s.Subscribe(ctx, s.app.State.Publish)
	if err != nil {
		return err
	}
	s.unsubscribe = unsubscribe
	return nil
}

func (s *Service) Close() {
	if s.unsubscribe != nil {
		s.unsubscribe()
		s.unsubscribe = nil
	}
}
