package runtime

import (
	"maps"
	"slices"
	"sync"

	"github.com/0honus0/nexus-terminal/backend/internal/plugin/runtime/api"
)

type subscription struct {
	observer runtimeapi.Observer
	active   sync.WaitGroup
}

// Subscribe returns a barrier: no callback can outlive its removal.
// Never hold the runtime lock while probing a provider or draining calls.
func (s *Service) Subscribe(observer runtimeapi.Observer) func() {
	sub := &subscription{observer: observer}
	s.mu.Lock()
	if s.observers == nil {
		s.observers = make(map[*subscription]struct{})
	}
	s.observers[sub] = struct{}{}
	s.mu.Unlock()
	return sync.OnceFunc(func() {
		s.mu.Lock()
		delete(s.observers, sub)
		s.mu.Unlock()
		sub.active.Wait()
	})
}

func (s *Service) notify(deliver func(runtimeapi.Observer)) {
	s.mu.Lock()
	listeners := slices.Collect(maps.Keys(s.observers))
	s.mu.Unlock()
	for _, sub := range listeners {
		// A previous callback may have removed another observer in this batch.
		s.mu.Lock()
		_, live := s.observers[sub]
		if live {
			sub.active.Add(1)
		}
		s.mu.Unlock()
		if live {
			sub.deliver(deliver)
		}
	}
}

func (sub *subscription) deliver(callback func(runtimeapi.Observer)) {
	defer sub.active.Done()
	callback(sub.observer)
}

func (s *Service) publishCleanup() {
	s.notify(func(o runtimeapi.Observer) {
		if o.CleanupChanged != nil {
			o.CleanupChanged()
		}
	})
}
