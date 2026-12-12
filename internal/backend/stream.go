package backend

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/0honus0/nexus-terminal/internal/web"
)

type transferKey struct{}

// A transfer can outlive the server's absolute request timeout. Refresh the
// idle deadline per chunk, without allowing a late refresh after cancellation.
type transfer struct {
	mu         sync.Mutex
	controller *http.ResponseController
}

func (s *Service) transferContext(w http.ResponseWriter, r *http.Request, inst *Instance) (context.Context, func()) {
	if inst == nil {
		return r.Context(), func() {}
	}
	var session <-chan struct{}
	if s.SessionDone != nil {
		session = s.SessionDone(r)
		select {
		case <-session:
			web.Fail(w, 401, "AUTH_REQUIRED")
			return nil, func() {}
		default:
		}
		if session == nil {
			web.Fail(w, 401, "AUTH_REQUIRED")
			return nil, func() {}
		}
	}

	s.mu.Lock()
	paused := inst.pauseSignal
	active := s.active[inst.id] == inst && !inst.paused
	s.mu.Unlock()
	if !active {
		web.Fail(w, 404, "HTTP_NOT_FOUND")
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
}

type chunk struct {
	Data  []byte `json:"data"`
	Done  bool   `json:"done"`
	Error string `json:"error,omitempty"`
}

func (inst *Instance) readUpload(ctx context.Context, input []byte) ([]byte, error) {
	up, _ := ctx.Value(uploadKey{}).(*upload)
	var req struct{ ID string }
	if up == nil || up.inst != inst || json.Unmarshal(input, &req) != nil || req.ID != up.id {
		return nil, errInvalid
	}
	if err := refreshDeadline(ctx, true); err != nil {
		return nil, err
	}
	buf := make([]byte, 256<<10)
	// Reading directly preserves the distinction between the normal end of
	// a shorter chunk and HTTP's unexpected EOF for a truncated body.
	n, err := up.reader.Read(buf)
	done := errors.Is(err, io.EOF)
	if err != nil && !done {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if n == 0 && !done {
		return nil, io.ErrNoProgress
	}
	return json.Marshal(chunk{Data: buf[:n], Done: done})
}

func (inst *Instance) stream(ctx context.Context, id, event string) (chunk, error) {
	in, err := json.Marshal(map[string]string{"id": id, "event": event})
	if err != nil {
		return chunk{}, err
	}
	data, err := inst.service.invoke(ctx, inst, "stream.handle", in)
	if err != nil {
		return chunk{}, err
	}
	var c chunk
	if json.Unmarshal(data, &c) != nil || c.Error != "" || event == "read" && len(c.Data) == 0 && !c.Done {
		return chunk{}, errInvalid
	}
	return c, nil
}

func (inst *Instance) download(ctx context.Context, w http.ResponseWriter, res result) {
	first := true
	for {
		c, err := inst.stream(ctx, res.Stream, "read")
		if err != nil {
			if first {
				web.Fail(w, 502, "PLUGIN_STREAM_FAILED")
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
