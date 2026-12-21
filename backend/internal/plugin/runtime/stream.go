package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/0honus0/nexus-terminal/backend/internal/infra/httpserver"
)

type transferKey struct{}

// A transfer can outlive the server's absolute request timeout. Refresh the
// idle deadline per chunk, without allowing a late refresh after cancellation.
type transfer struct {
	mu         sync.Mutex
	controller *http.ResponseController
	pump       *inputPump
}

func (s *Service) transferContext(w http.ResponseWriter, r *http.Request, inst *Instance) (context.Context, func()) {
	if inst == nil {
		return r.Context(), func() {}
	}
	var session <-chan struct{}
	if s.Auth != nil {
		session = s.Auth.SessionDone(r)
		select {
		case <-session:
			httpserver.Fail(w, 401, "AUTH_REQUIRED")
			return nil, func() {}
		default:
		}
		if session == nil {
			httpserver.Fail(w, 401, "AUTH_REQUIRED")
			return nil, func() {}
		}
	}

	s.mu.Lock()
	paused := inst.pauseSignal
	active := s.active[inst.id] == inst && !inst.paused
	s.mu.Unlock()
	if !active {
		httpserver.Fail(w, 404, "HTTP_NOT_FOUND")
		return nil, func() {}
	}

	t := &transfer{controller: http.NewResponseController(w)}
	ctx, cancel := context.WithCancel(context.WithValue(r.Context(), transferKey{}, t))
	finished, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		select {
		case <-finished:
			return
		case <-ctx.Done():
		case <-session:
		case <-paused:
		case <-inst.done:
		}
		cancel()
		// Context alone cannot wake a blocked request body or socket write.
		t.mu.Lock()
		defer t.mu.Unlock()
		now := time.Now()
		_ = t.controller.SetReadDeadline(now)
		_ = t.controller.SetWriteDeadline(now)
	}()
	return ctx, func() {
		if t.pump != nil {
			t.pump.stop(t)
		}
		close(finished)
		<-stopped // Do not touch the response writer after ServeHTTP returns.
		cancel()
	}
}

func refreshDeadline(ctx context.Context, read bool) error {
	t, _ := ctx.Value(transferKey{}).(*transfer)
	if t == nil {
		return ctx.Err()
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	deadline := time.Now().Add(90 * time.Second)
	var err error
	if read {
		err = t.controller.SetReadDeadline(deadline)
	} else {
		err = t.controller.SetWriteDeadline(deadline)
	}
	if errors.Is(err, http.ErrNotSupported) {
		return nil
	}
	return err
}

type uploadKey struct{}

type upload struct {
	inst   *Instance
	id     string
	reader io.Reader
	// A stream has exactly one reader. Hand-off to a pump is permanent.
	detached bool
	buf      []byte
}

type chunk struct {
	Data []byte
	Done bool
}

type inputKey struct{}
type outputKey struct{}
type output struct {
	owner   *Instance
	data    []byte
	written bool
}

func (inst *Instance) source(ctx context.Context, id string) (*upload, error) {
	up, _ := ctx.Value(uploadKey{}).(*upload)
	if id == "" {
		up, _ = ctx.Value(inputKey{}).(*upload)
	}
	if up == nil || up.inst != inst || up.id != id || up.detached {
		return nil, errInvalid
	}
	return up, nil
}

// The first byte is an EOF flag. The ABI copies the valid prefix synchronously.
func (inst *Instance) readUpload(ctx context.Context, input []byte) ([]byte, error) {
	up, err := inst.source(ctx, string(input))
	if err != nil {
		return nil, err
	}
	if err = refreshDeadline(ctx, true); err != nil {
		return nil, err
	}
	if up.buf == nil {
		up.buf = make([]byte, 1+(256<<10))
	}
	n, err := up.reader.Read(up.buf[1:])
	up.buf[0] = 0
	switch {
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case errors.Is(err, io.EOF):
		up.buf[0] = 1
	case err != nil:
		return nil, err
	case n == 0:
		return nil, io.ErrNoProgress
	}
	return up.buf[:n+1], nil
}

func (inst *Instance) readStream(ctx context.Context, id string) (chunk, error) {
	in, err := json.Marshal(map[string]string{"id": id, "event": "read"})
	if err != nil {
		return chunk{}, err
	}
	out := &output{owner: inst}
	data, err := inst.service.invoke(context.WithValue(ctx, outputKey{}, out), inst, "stream.handle", in)
	if err != nil {
		return chunk{}, err
	}
	var meta struct {
		Done  *bool
		Error string
	}
	if json.Unmarshal(data, &meta) != nil || meta.Done == nil || meta.Error != "" || len(out.data) == 0 && !*meta.Done {
		return chunk{}, errInvalid
	}
	return chunk{Data: out.data, Done: *meta.Done}, nil
}

func (inst *Instance) download(ctx context.Context, w http.ResponseWriter, res result) {
	first := true
	for {
		c, err := inst.readStream(ctx, res.Stream)
		if err != nil {
			if first {
				httpserver.Fail(w, 502, "PLUGIN_STREAM_FAILED")
				return
			}
			// Do not turn a truncated chunked download into a successful response.
			panic(http.ErrAbortHandler)
		}
		if err := refreshDeadline(ctx, false); err != nil {
			panic(http.ErrAbortHandler)
		}
		if first {
			w.WriteHeader(res.Status)
			first = false
		}
		if _, err = w.Write(c.Data); err != nil || c.Done {
			return
		}
	}
}
