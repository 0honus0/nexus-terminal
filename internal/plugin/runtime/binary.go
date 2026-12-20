package runtime

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"os"
	"time"
)

// A dependency receives its own invocation-bound input and output. Neither
// direction implicitly grants access to the calling plugin's HTTP body.
type rpcLink struct {
	source *upload
	out    output
}

func (inst *Instance) binaryRPC(ctx context.Context, frame []byte) ([]byte, error) {
	if len(frame) < 4 {
		return nil, errInvalid
	}
	size := int(binary.LittleEndian.Uint32(frame))
	if size <= 0 || size > len(frame)-4 {
		return nil, errInvalid
	}
	meta, payload := frame[4:4+size], frame[4+size:]
	var opts struct {
		Upload  string
		Forward bool
	}
	if json.Unmarshal(meta, &opts) != nil {
		return nil, errInvalid
	}
	link := rpcLink{source: &upload{reader: bytes.NewReader(payload)}}
	if opts.Upload != "" {
		up, err := inst.source(ctx, opts.Upload)
		if err != nil || up.buf != nil || len(payload) != 0 {
			return nil, errInvalid
		}
		link.source = up
	}
	var dest *output
	if opts.Forward {
		dest, _ = ctx.Value(outputKey{}).(*output)
		if dest == nil || dest.owner != inst || dest.written {
			return nil, errInvalid
		}
	}
	reply, err := inst.callRPC(ctx, meta, &link)
	if err != nil {
		return nil, err
	}
	if dest != nil && link.out.written {
		dest.data, dest.written = link.out.data, true
		link.out.data = nil
	}
	if len(reply)+len(link.out.data)+4 > 4<<20 {
		return nil, errInvalid
	}
	result := make([]byte, 4, 4+len(reply)+len(link.out.data))
	binary.LittleEndian.PutUint32(result, uint32(len(reply)))
	result = append(result, reply...)
	return append(result, link.out.data...), nil
}

type inputPump struct {
	cancel context.CancelFunc
	writer *os.File
	done   chan struct{}
}

func (p *inputPump) finished() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

func (p *inputPump) stop(t *transfer) {
	p.cancel()
	if p.finished() {
		return
	}
	// A consumer can fail while the sender is stalled. Wake both I/O ends
	// before the HTTP handler returns ownership of the connection.
	_ = p.writer.Close()
	t.mu.Lock()
	_ = t.controller.SetReadDeadline(time.Now())
	t.mu.Unlock()
	<-p.done
}

// Length-prefixed blocks end with a zero length. A broken pipe is never a
// successful EOF. Backpressure propagates from the consumer to HTTP.
func (p *inputPump) run(ctx context.Context, src io.Reader) {
	defer close(p.done)
	defer p.writer.Close()
	block := make([]byte, 4+(256<<10))
	for {
		if refreshDeadline(ctx, true) != nil {
			return
		}
		n, err := src.Read(block[4:])
		if ctx.Err() != nil || (err != nil && err != io.EOF) || (n == 0 && err == nil) {
			return
		}
		_ = p.writer.SetWriteDeadline(time.Now().Add(90 * time.Second))
		if n > 0 {
			binary.LittleEndian.PutUint32(block, uint32(n))
			if _, e := p.writer.Write(block[:4+n]); e != nil {
				return
			}
		}
		if err == io.EOF {
			_, _ = p.writer.Write([]byte{0, 0, 0, 0})
			return
		}
	}
}
