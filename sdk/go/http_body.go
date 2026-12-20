package nexus

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
)

// Reader returns the ordered binary or streamed request body for this invocation.
// Inline JSON is already available in Body.
func (r Request) Reader() io.Reader {
	if r.reader != nil {
		return r.reader
	}
	return bytes.NewReader(nil)
}

type requestReader struct {
	host    Storage
	id      string
	pending []byte
	done    bool
	failure error
}

func (r *requestReader) Read(buf []byte) (int, error) {
	if len(buf) == 0 {
		return 0, nil
	}
	if r.failure != nil {
		return 0, r.failure
	}
	if len(r.pending) == 0 {
		if r.done {
			return 0, io.EOF
		}
		data, done, err := readUpload(r.host, r.id)
		if err != nil {
			r.failure = err
			return 0, err
		}
		r.pending, r.done = data, done
	}
	n := copy(buf, r.pending)
	r.pending = r.pending[n:]
	if r.done && len(r.pending) == 0 {
		return n, io.EOF
	}
	return n, nil
}

func readUpload(s Storage, id string) ([]byte, bool, error) {
	raw, err := binaryCall(s, "stream.pull", []byte(id))
	if err != nil {
		return nil, false, err
	}
	if len(raw) == 0 || raw[0] > 1 || len(raw) == 1 && raw[0] == 0 {
		return nil, false, errStorage
	}
	return raw[1:], raw[0] == 1, nil
}

// ResponseForwarder runs with a fresh invocation on each turn. Next forwards
// one RPC block using CallStream and returns true at the end of the response.
type ResponseForwarder interface {
	Next(Storage) (bool, error)
	io.Closer
}

func (r Response) closeSources() {
	if r.Stream != nil {
		_ = r.Stream.Close()
	}
	if r.Forward != nil {
		_ = r.Forward.Close()
	}
}

type responseBody struct {
	reader  io.ReadCloser
	forward ResponseForwarder
	buf     []byte
}

func (r *responseBody) Close() error {
	if r.forward != nil {
		return r.forward.Close()
	}
	return r.reader.Close()
}

func (b *backend) responseBody(resp Response) []byte {
	id := rand.Text()
	raw, err := json.Marshal(struct {
		Response
		ID string `json:"stream"`
	}{resp, id})
	if err != nil || len(raw) > 4<<20 {
		resp.closeSources()
		return nil
	}
	if b.bodies == nil {
		b.bodies = make(map[string]*responseBody)
	}
	b.bodies[id] = &responseBody{reader: resp.Stream, forward: resp.Forward}
	return raw
}

func (b *backend) closeBody(id string) {
	if reader := b.bodies[id]; reader != nil {
		delete(b.bodies, id)
		_ = reader.Close()
	}
}

func (b *backend) closeBodies() {
	for id := range b.bodies {
		b.closeBody(id)
	}
}

func (b *backend) readResponse(host Storage, id, event string) []byte {
	if event == "close" {
		b.closeBody(id)
		return []byte(`{"done":true}`)
	}
	reader := b.bodies[id]
	if event != "read" || reader == nil {
		return nil
	}
	if reader.forward != nil {
		done, err := reader.forward.Next(host)
		if done || err != nil {
			b.closeBody(id)
		}
		return streamReply(done, err)
	}
	if reader.buf == nil {
		reader.buf = make([]byte, 256<<10)
	}
	data := reader.buf
	n, err := reader.reader.Read(data)
	done := errors.Is(err, io.EOF)
	if err != nil || n <= 0 || n > len(data) {
		b.closeBody(id)
	}
	if err != nil && !done || n == 0 && !done || n < 0 || n > len(data) {
		return []byte(`{"done":true,"error":"HTTP_BODY_READ"}`)
	}
	if n > 0 {
		if err := RPCOutput(host, data[:n]); err != nil {
			b.closeBody(id)
			return streamReply(true, err)
		}
	}
	return streamReply(done, nil)
}

func streamReply(done bool, err error) []byte {
	if err != nil {
		return []byte(`{"done":true,"error":"HTTP_BODY_READ"}`)
	}
	if done {
		return []byte(`{"done":true}`)
	}
	return []byte(`{"done":false}`)
}
