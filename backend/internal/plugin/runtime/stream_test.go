package runtime

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type truncatedReader struct{}

func (truncatedReader) Read(buf []byte) (int, error) {
	return copy(buf, "partial"), io.ErrUnexpectedEOF
}

func TestUploadEndOfBody(t *testing.T) {
	inst := &Instance{}
	req := []byte("test")
	up := &upload{id: "test", inst: inst, reader: truncatedReader{}}
	ctx := context.WithValue(t.Context(), uploadKey{}, up)
	if _, err := inst.readUpload(ctx, req); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("truncated upload reported as complete: %v", err)
	}
	up.reader = strings.NewReader("small")
	for _, want := range []struct {
		text string
		done bool
	}{{"small", false}, {"", true}} {
		raw, err := inst.readUpload(ctx, req)
		var got chunk
		if err != nil || decodeChunk(raw, &got) != nil || string(got.Data) != want.text || got.Done != want.done {
			t.Fatalf("unexpected upload chunk: %s, %v", raw, err)
		}
	}
}

type uploadReader func([]byte) (int, error)

func (read uploadReader) Read(buf []byte) (int, error) { return read(buf) }

func TestUploadReusesBufferOnlyWithinRequest(t *testing.T) {
	inst := new(Instance)
	var previous *byte
	for range 2 {
		var first *byte
		up := &upload{id: "test", inst: inst, reader: uploadReader(func(buf []byte) (int, error) {
			if first == nil {
				first = &buf[0]
				if first == previous {
					t.Fatal("requests shared a read buffer")
				}
				return copy(buf, "long first block"), nil
			}
			if first != &buf[0] {
				t.Fatal("allocated a new buffer for a short read")
			}
			return copy(buf, "end"), io.EOF
		})}
		ctx := context.WithValue(t.Context(), uploadKey{}, up)
		for _, want := range []string{"long first block", "end"} {
			raw, err := inst.readUpload(ctx, []byte("test"))
			var c chunk
			if err != nil || decodeChunk(raw, &c) != nil || string(c.Data) != want || c.Done != (want == "end") {
				t.Fatalf("unexpected chunk %q: %v", raw, err)
			}
		}
		previous = first
	}
}

func BenchmarkReadUpload(b *testing.B) {
	for _, size := range []int{16 << 10, 64 << 10, 256 << 10} {
		b.Run(fmt.Sprintf("%dKiB", size>>10), func(b *testing.B) {
			inst := new(Instance)
			data := make([]byte, size)
			up := &upload{id: "test", inst: inst, reader: uploadReader(func(buf []byte) (int, error) { return copy(buf, data), nil })}
			ctx := context.WithValue(b.Context(), uploadKey{}, up)
			req := []byte("test")
			b.SetBytes(int64(size))
			b.ReportAllocs()
			for b.Loop() {
				if _, err := inst.readUpload(ctx, req); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

type waitingReader struct {
	io.Reader
	entered chan struct{}
}

func (r waitingReader) Read(data []byte) (int, error) {
	close(r.entered)
	return r.Reader.Read(data)
}

// A client that sends headers and then stalls must not hold the native slot
// while the marketplace is waiting to drain it.
func TestTransferInterruptsBlockedUpload(t *testing.T) {
	for _, reason := range []string{"pause", "session", "shutdown"} {
		t.Run(reason, func(t *testing.T) {
			inst := &Instance{id: "fixture", slot: make(chan struct{}, 1), done: make(chan struct{}), pauseSignal: make(chan struct{})}
			session := make(chan struct{})
			s := Service{active: map[string]*Instance{inst.id: inst}, SessionDone: func(*http.Request) <-chan struct{} { return session }}
			entered := make(chan struct{})
			result := make(chan error, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				ctx, finish := s.transferContext(w, r, inst)
				defer finish()
				if ctx == nil {
					return
				}
				inst.slot <- struct{}{}
				defer func() { <-inst.slot }()
				up := &upload{id: "local", inst: inst, reader: waitingReader{r.Body, entered}}
				ctx = context.WithValue(ctx, uploadKey{}, up)
				_, err := inst.readUpload(ctx, []byte("local"))
				if err == nil || ctx.Err() == nil {
					result <- errors.New("read finished without cancellation")
					return
				}
				result <- nil
			}))
			defer server.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			var d net.Dialer
			conn, err := d.DialContext(ctx, "tcp", server.Listener.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			if _, err = io.WriteString(conn, "POST / HTTP/1.1\r\nHost: local\r\nContent-Length: 64\r\n\r\n"); err != nil {
				t.Fatal(err)
			}
			select {
			case <-entered:
			case <-ctx.Done():
				t.Fatal("upload did not start")
			}
			switch reason {
			case "pause":
				drained := make(chan struct{})
				go func() {
					resume := s.Pause(inst.id)
					resume()
					close(drained)
				}()
				select {
				case <-drained:
				case <-ctx.Done():
					t.Fatal("pause waited for the stalled client")
				}
			case "session":
				close(session)
			case "shutdown":
				close(inst.done)
			}
			select {
			case err := <-result:
				if err != nil {
					t.Fatal(err)
				}
			case <-ctx.Done():
				t.Fatal("upload read did not return")
			}
		})
	}
}

type transferRecorder struct {
	*httptest.ResponseRecorder
	writes chan time.Time
}

func (w transferRecorder) SetWriteDeadline(at time.Time) error {
	w.writes <- at
	return nil
}

func TestTransferWriteDeadline(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		inst := &Instance{id: "fixture", done: make(chan struct{})}
		session := make(chan struct{})
		s := Service{active: map[string]*Instance{inst.id: inst}, SessionDone: func(*http.Request) <-chan struct{} { return session }}
		w := transferRecorder{httptest.NewRecorder(), make(chan time.Time, 4)}
		ctx, finish := s.transferContext(w, httptest.NewRequest("GET", "/", nil), inst)
		if err := refreshDeadline(ctx, false); err != nil {
			t.Fatal(err)
		}
		if deadline := <-w.writes; !deadline.After(time.Now()) {
			t.Fatal("no write window")
		}
		if !cancelled {
			finish()
			close(session)
			if len(w.writes) != 0 {
				t.Fatal("touched the writer after handler returned")
			}
			continue
		}
		close(session)
		select {
		case deadline := <-w.writes:
			if deadline.After(time.Now()) {
				t.Fatal("write not interrupted")
			}
		case <-time.After(time.Second):
			t.Fatal("blocked download did not expire")
		}
		if !errors.Is(refreshDeadline(ctx, false), context.Canceled) {
			t.Fatal("revived write after cancellation")
		}
		finish()
	}
}

func TestJSONUpload(t *testing.T) {
	for _, tc := range []struct {
		name            string
		length          int
		chunked, stream bool
		status          int
	}{
		{"inline threshold", 1 << 20, false, true, 200},
		{"inline chunked", 1 << 20, true, true, 200},
		{"stream", (1 << 20) + 1, false, true, 200},
		{"stream chunked", (4 << 20) + 7, true, true, 200},
		{"no streaming support", (1 << 20) + 1, true, false, 413},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := `{"x":"` + strings.Repeat("x", tc.length-8) + `"}`
			r := httptest.NewRequest("POST", "/", strings.NewReader(data))
			r.Header.Set("Content-Type", "application/json; charset=utf-8")
			if tc.chunked {
				r.ContentLength = -1
			}
			inst := &Instance{methods: map[string]bool{"stream.handle": tc.stream}}
			w := httptest.NewRecorder()
			var req request
			ctx := req.readBody(t.Context(), w, r, inst)
			if w.Code != tc.status || (ctx == nil) != (tc.status != 200) {
				t.Fatalf("unexpected admission status %d", w.Code)
			}
			if ctx == nil {
				return
			}
			if len(data) <= 1<<20 {
				if string(req.Body) != data || req.Upload != "" {
					t.Fatal("inline JSON changed")
				}
				return
			}
			if req.Upload == "" || req.Body != nil {
				t.Fatal("expected an upload")
			}
			id := []byte(req.Upload)
			if _, err := new(Instance).readUpload(ctx, id); err == nil {
				t.Fatal("foreign upload")
			}
			var got strings.Builder
			for {
				raw, err := inst.readUpload(ctx, id)
				var c chunk
				if err != nil || decodeChunk(raw, &c) != nil {
					t.Fatalf("bad chunk: %v", err)
				}
				got.Write(c.Data)
				if c.Done {
					break
				}
			}
			if got.String() != data {
				t.Fatal("lost or repeated bytes")
			}
		})
	}
}

func decodeChunk(raw []byte, c *chunk) error {
	if len(raw) < 1 || raw[0] > 1 {
		return errInvalid
	}
	c.Done = raw[0] == 1
	c.Data = raw[1:]
	return nil
}
