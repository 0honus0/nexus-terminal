// Package builtin collects factories at link time. No instance is shared
// between hosts, including when several hosts run in the same process.
package builtin

import (
	"context"
	"slices"
	"sync"

	"github.com/0honus0/nexus-terminal/backend/internal/hostapi"
)

type Plugin interface {
	Register(*hostapi.AppContext) error
	Init(context.Context) error
	Close()
}

type Factory struct {
	ID  string
	New func() Plugin
}

var (
	mu     sync.Mutex
	linked []Factory
	sealed bool
)

// Register is called by an application's package initializer.
func Register(id string, create func() Plugin) {
	mu.Lock()
	defer mu.Unlock()
	if sealed {
		panic("builtin: registration after host startup")
	}
	linked = append(linked, Factory{id, create})
}

func Linked() []Factory {
	mu.Lock()
	defer mu.Unlock()
	sealed = true
	return slices.Clone(linked)
}
