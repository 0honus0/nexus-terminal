package runtime

import (
	"context"
	"encoding/binary"
	"os"
	"syscall"
)

// Native plugins on Linux receive ownership of the read descriptor only.
// A worker can hold it without retaining a callback or a Go pointer.
func (inst *Instance) pipe(ctx context.Context, id []byte) ([]byte, error) {
	t, _ := ctx.Value(transferKey{}).(*transfer)
	up, err := inst.source(ctx, string(id))
	if err != nil || up.buf != nil || t == nil || t.pump != nil {
		return nil, errInvalid
	}
	var pair [2]int
	if err = syscall.Pipe2(pair[:], syscall.O_CLOEXEC|syscall.O_NONBLOCK); err != nil {
		return nil, err
	}
	up.detached = true
	ctx, cancel := context.WithCancel(ctx)
	t.pump = &inputPump{cancel: cancel, writer: os.NewFile(uintptr(pair[1]), "http-input"), done: make(chan struct{})}
	go t.pump.run(ctx, up.reader)
	return binary.LittleEndian.AppendUint32(nil, uint32(pair[0])), nil
}
