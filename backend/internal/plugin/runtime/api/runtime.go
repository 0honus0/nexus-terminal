// Package runtimeapi exposes instance operations without the native loader.
package runtimeapi

import (
	"context"
	"encoding/json"
)

type RPC interface {
	Call(context.Context, string, string, any) (RPCResponse, error)
}

type RPCResponse struct {
	Status int             `json:"status"`
	Body   json.RawMessage `json:"body"`
}

// Observer receives synchronous runtime changes. Callbacks may inspect the
// runtime, but must not detach their own subscription.
type Observer struct {
	ReadinessChanged func(context.Context)
	CleanupChanged   func()
}

// Only expose supported operations. An app cannot activate an instance,
// read another module's login callbacks or shut down the host runtime.
type Runtime interface {
	Pending() bool
	Subscribe(Observer) func()
}
