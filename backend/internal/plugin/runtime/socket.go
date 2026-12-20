package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/0honus0/nexus-terminal/backend/internal/platform/web"
	"github.com/coder/websocket"
	"github.com/google/uuid"
)

const (
	// The desktop protocol permits 2 MiB messages. Base64 plus the envelope
	// must fit in one 4 MiB native call.
	socketReadLimit                         = 2 << 20
	socketBusy                              = 4 * time.Millisecond
	socketIdle                              = 64 * time.Millisecond
	socketMaxPollDelay                      = time.Second
	socketExpired      websocket.StatusCode = 4001
)

type socketFrame struct {
	Data   []byte `json:"data,omitempty"`
	Binary bool   `json:"binary,omitempty"`
}

type socketRequest struct {
	ID      string               `json:"id"`
	Event   string               `json:"event"`
	Path    string               `json:"path"`
	Session string               `json:"session"`
	Origin  string               `json:"origin"`
	Query   map[string]string    `json:"query"`
	Code    websocket.StatusCode `json:"code,omitempty"`
	socketFrame
}

type socketResponse struct {
	Frames      []socketFrame        `json:"frames"`
	Close       websocket.StatusCode `json:"close"`
	PollAfterMS int64                `json:"pollAfterMs,omitempty"`
}

// Only an empty poll may defer the next poll. Bound the hint before
// converting milliseconds to a duration to avoid integer overflow.
func (out socketResponse) pollDelay(previous time.Duration) time.Duration {
	if len(out.Frames) != 0 {
		return socketBusy
	}
	if out.PollAfterMS > 0 {
		ms := min(out.PollAfterMS, socketMaxPollDelay.Milliseconds())
		return max(socketBusy, time.Duration(ms)*time.Millisecond)
	}
	return min(socketIdle, previous*2)
}

// One socket remains bound to one plugin instance, including its close event.
type pluginSocket struct {
	inst        *Instance
	conn        *websocket.Conn
	sessionDone <-chan struct{}
	paused      <-chan struct{}
	meta        socketRequest
	incoming    chan socketFrame
	processed   chan struct{}
}

func (s *Service) serveSocket(w http.ResponseWriter, r *http.Request) {
	origin, session := s.metadata(r)
	origins := r.Header.Values("Origin")
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" || len(origins) > 1 || len(origins) == 1 && !strings.EqualFold(origins[0], origin) {
		web.Fail(w, 403, "HTTP_ORIGIN_DENIED")
		return
	}
	path := "/" + r.PathValue("path")
	query, err := parseQuery(r.URL.RawQuery)
	if err != nil || !utf8.ValidString(path) || strings.ContainsRune(path, 0) {
		web.Fail(w, 400, "HTTP_INVALID_REQUEST")
		return
	}
	inst := s.instance(r.PathValue("pluginID"))
	if inst == nil || !inst.methods["ws.handle"] {
		web.Fail(w, 404, "HTTP_NOT_FOUND")
		return
	}
	var done <-chan struct{}
	if s.SessionDone != nil {
		done = s.SessionDone(r)
	}
	if done == nil {
		web.Fail(w, 401, "AUTH_REQUIRED")
		return
	}
	select {
	case <-done:
		web.Fail(w, 401, "AUTH_REQUIRED")
		return
	case <-inst.done:
		web.Fail(w, 404, "HTTP_NOT_FOUND")
		return
	default:
	}

	// Close clears active under the same lock before waiting for all upgrades.
	s.mu.Lock()
	if s.active[inst.id] != inst || inst.paused {
		s.mu.Unlock()
		web.Fail(w, 404, "HTTP_NOT_FOUND")
		return
	}
	paused := inst.pauseSignal
	s.sockets.Add(1)
	s.mu.Unlock()
	defer s.sockets.Done()

	// Negotiate the first subprotocol offered by the browser SDK.
	var opts websocket.AcceptOptions
	if first, _, _ := strings.Cut(r.Header.Get("Sec-WebSocket-Protocol"), ","); first != "" {
		opts.Subprotocols = []string{strings.TrimSpace(first)}
	}
	conn, err := websocket.Accept(w, r, &opts)
	if err != nil {
		return
	}
	conn.SetReadLimit(socketReadLimit)
	socket := pluginSocket{
		inst: inst, conn: conn, sessionDone: done, paused: paused,
		meta: socketRequest{ID: uuid.NewString(), Path: path, Session: session, Origin: origin, Query: query},
	}
	socket.run()
}

func (p *pluginSocket) stopped() websocket.StatusCode {
	select {
	case <-p.sessionDone:
		return socketExpired
	case <-p.paused:
		return websocket.StatusGoingAway
	case <-p.inst.done:
		return websocket.StatusGoingAway
	default:
		return 0
	}
}

func (p *pluginSocket) run() {
	// An upgraded connection outlives the HTTP request. Revocation also
	// interrupts a pending slot acquisition and cancels host callbacks.
	ctx, cancel := context.WithCancelCause(context.Background())
	p.incoming = make(chan socketFrame)
	p.processed = make(chan struct{})
	var workers sync.WaitGroup
	workers.Go(func() {
		select {
		case <-ctx.Done():
		case <-p.sessionDone:
			cancel(websocket.CloseError{Code: socketExpired})
		case <-p.paused:
			cancel(websocket.CloseError{Code: websocket.StatusGoingAway})
		case <-p.inst.done:
			cancel(websocket.CloseError{Code: websocket.StatusGoingAway})
		}
	})
	workers.Go(func() { cancel(p.read(ctx)) })
	workers.Go(func() { cancel(p.heartbeat(ctx)) })
	code := p.exchange(ctx)
	if cause := context.Cause(ctx); cause != nil {
		code = websocket.CloseStatus(cause)
		if code < 0 {
			code = websocket.StatusAbnormalClosure
		}
	}
	// A late result may observe revocation before the cancellation worker runs.
	// Use the same close code whichever goroutine won the race.
	if stopped := p.stopped(); stopped != 0 {
		code = stopped
	}
	cancel(nil)
	if code != websocket.StatusAbnormalClosure {
		p.conn.Close(code, "")
	}
	p.conn.CloseNow()
	workers.Wait()

	// A detached client can no longer deliver frames but the plugin still
	// needs to distinguish an ordinary close from a resumable disconnect.
	req := p.meta
	req.Event, req.Code = "close", code
	p.inst.queueClose("ws.handle", req)
}

func (p *pluginSocket) read(ctx context.Context) error {
	for {
		// Let Close send the final status before closing this blocked read.
		kind, data, err := p.conn.Read(context.Background())
		if err != nil {
			return err
		}
		if kind == websocket.MessageText && !utf8.Valid(data) {
			return websocket.CloseError{Code: websocket.StatusInvalidFramePayloadData}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case p.incoming <- socketFrame{Data: data, Binary: kind == websocket.MessageBinary}:
		}
		// An immediately following peer close must not cancel the final input
		// before ws.handle receives it.
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-p.processed:
		}
	}
}

func (p *pluginSocket) heartbeat(ctx context.Context) error {
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
			if ctx.Err() != nil {
				return ctx.Err()
			}
			// As with application writes, lifetime cancellation must not
			// close the socket in the middle of writing a ping.
			deadline, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			err := p.conn.Ping(deadline)
			cancel()
			if err != nil {
				return err
			}
		}
	}
}

func (p *pluginSocket) call(ctx context.Context, req socketRequest) (socketResponse, error) {
	input, err := json.Marshal(req)
	if err != nil {
		return socketResponse{}, err
	}
	if p.meta.Session != "" {
		ctx = context.WithValue(ctx, accountKey{}, true)
	}
	data, err := p.inst.service.invoke(ctx, p.inst, "ws.handle", input)
	if err != nil {
		return socketResponse{}, err
	}
	var response *socketResponse
	if json.Unmarshal(data, &response) != nil || response == nil {
		return socketResponse{}, errInvalid
	}
	return *response, nil
}

// Inbound frames use an unbuffered handoff. Output is fully written before
// pulling another batch, so a slow client cannot build a second output queue.
func (p *pluginSocket) exchange(ctx context.Context) websocket.StatusCode {
	delay := socketBusy
	timer := time.NewTimer(delay)
	defer timer.Stop()
	req := p.meta
	req.Event = "open"
	for {
		if ctx.Err() != nil || p.stopped() != 0 {
			return websocket.StatusGoingAway
		}
		out, err := p.call(ctx, req)
		if errors.Is(err, errUnavailable) {
			return websocket.StatusGoingAway
		}
		if err != nil {
			return websocket.StatusInternalError
		}
		if len(out.Frames) > 0 {
			if err := p.send(ctx, out.Frames); err != nil {
				return websocket.StatusInternalError
			}
		}
		if out.Close != 0 {
			return out.Close
		}
		if req.Event == "poll" {
			delay = out.pollDelay(delay)
			timer.Reset(delay)
		} else if delay > socketBusy {
			// Wake an idle channel on input. Never keep deferring a pending
			// poll during a burst of input.
			delay = socketBusy
			timer.Reset(delay)
		}

		if req.Event == "message" {
			select {
			case p.processed <- struct{}{}:
			case <-ctx.Done():
				return websocket.StatusGoingAway
			}
		}
		req = p.meta
		select {
		case <-ctx.Done():
			return websocket.StatusGoingAway
		case req.socketFrame = <-p.incoming:
			req.Event = "message"
		case <-timer.C:
			req.Event = "poll"
		}
	}
}

func (p *pluginSocket) send(ctx context.Context, frames []socketFrame) error {
	// coder/websocket aborts the underlying transport if a Write context
	// expires before Write returns, even if the peer already saw the frame.
	// Let an admitted write finish under its own deadline so revocation can
	// still deliver a close frame. Do not admit another frame after cancel.
	deadline, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, f := range frames {
		if p.stopped() != 0 || ctx.Err() != nil {
			return errUnavailable
		}
		if err := deadline.Err(); err != nil {
			return err
		}
		kind := websocket.MessageText
		if f.Binary {
			kind = websocket.MessageBinary
		} else if !utf8.Valid(f.Data) {
			return errInvalid
		}
		if err := p.conn.Write(deadline, kind, f.Data); err != nil {
			return err
		}
	}
	return nil
}
