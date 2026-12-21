package module

import (
	"context"
	"fmt"
	"slices"
)

type step struct {
	id    string
	start func(context.Context) error
	close func()
}

type Lifecycle struct {
	pending []step
	cleanup []func()
}

func (l *Lifecycle) Add(s Service) {
	var close func()
	if resource, ok := s.(interface{ Close() }); ok {
		close = resource.Close
	}
	if starter, ok := s.(interface{ Init(context.Context) error }); ok {
		l.OnStart(s.ID(), starter.Init, close)
	} else if close != nil {
		l.cleanup = append(l.cleanup, close)
	}
}

// A failed start unwinds its own partial work. Only completed steps are
// released by the host, in reverse order, including on startup failure.
func (l *Lifecycle) OnStart(id string, start func(context.Context) error, close func()) {
	l.pending = append(l.pending, step{id, start, close})
}

func (l *Lifecycle) Start(ctx context.Context) error {
	pending := l.pending
	l.pending = nil
	for _, s := range pending {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := s.start(ctx); err != nil {
			return fmt.Errorf("start %s: %w", s.id, err)
		}
		if s.close != nil {
			l.cleanup = append(l.cleanup, s.close)
		}
	}
	return ctx.Err()
}

func (l *Lifecycle) Close() {
	for _, release := range slices.Backward(l.cleanup) {
		release()
	}
	l.cleanup = nil
	l.pending = nil
}
