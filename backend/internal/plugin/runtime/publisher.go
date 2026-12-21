package runtime

import (
	"sync"

	"github.com/0honus0/nexus-terminal/backend/internal/system/module"
	"github.com/0honus0/nexus-terminal/backend/internal/system/state"
)

type publisher struct {
	mu     sync.Mutex
	state  module.State
	owner  string
	topics map[string]struct{}
}

func newPublisher(bus module.State, id string) *publisher {
	return &publisher{state: bus, owner: id, topics: make(map[string]struct{})}
}

func (p *publisher) Publish(topic string, value any) {
	p.publish(topic, value)
}

// Native callbacks also need a result code for invalid or revoked topics.
func (p *publisher) publish(topic string, value any) bool {
	if p == nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.topics == nil || p.state == nil || len(topic) > 128 || !state.ValidTopicName(topic) {
		return false
	}
	p.topics[topic] = struct{}{}
	p.state.Publish(p.owner, topic, value)
	return true
}

func (p *publisher) close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for name := range p.topics {
		p.state.Revoke(p.owner, name)
	}
	p.topics = nil
}
