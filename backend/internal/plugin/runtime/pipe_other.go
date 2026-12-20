//go:build !linux

package runtime

import "context"

func (inst *Instance) pipe(context.Context, []byte) ([]byte, error) { return nil, errInvalid }
