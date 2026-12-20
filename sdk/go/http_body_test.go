package nexus

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"testing"
)

type binaryFixture struct {
	Storage
	bytes.Buffer
}

func (f *binaryFixture) Binary(method string, input []byte) ([]byte, error) {
	if method == "stream.push" {
		f.Write(input)
		return nil, nil
	}
	if method == "stream.pull" && string(input) == "x" {
		return []byte{1, 97, 98, 99}, nil
	}
	return nil, errStorage
}

type bodyFixture struct {
	data   []byte
	err    error
	closes int
}

func (b *bodyFixture) Read(buf []byte) (int, error) { return copy(buf, b.data), b.err }
func (b *bodyFixture) Close() error                 { b.closes++; return nil }

func TestHTTPResponses(t *testing.T) {
	for _, test := range []struct {
		name string
		data string
		err  error
		want string
	}{
		{"last bytes", "hello", io.EOF, "hello"},
		{"empty", "", io.EOF, ""},
		{"stalled", "", nil, "error"},
		{"failed", "partial", io.ErrUnexpectedEOF, "error"},
	} {
		t.Run(test.name, func(t *testing.T) {
			source := &bodyFixture{data: []byte(test.data), err: test.err}
			b := backend{handle: func(Storage, Request) Response { return Response{Status: 200, Stream: source} }}
			var reply struct{ Stream string }
			if err := json.Unmarshal(b.dispatch("http.handle", []byte(`{"method":"GET","path":"/"}`)), &reply); err != nil || reply.Stream == "" {
				t.Fatal(err)
			}
			host := &binaryFixture{}
			var part struct {
				Error string
				Done  bool
			}
			if err := json.Unmarshal(b.readResponse(host, reply.Stream, "read"), &part); err != nil {
				t.Fatal(err)
			}
			if !part.Done || (test.want == "error") != (part.Error != "") || part.Error == "" && host.String() != test.want {
				t.Fatalf("%+v", part)
			}
			b.readResponse(host, reply.Stream, "close")
			if source.closes != 1 || len(b.bodies) != 0 {
				t.Fatal(source.closes)
			}
		})
	}
}
func TestResponseReleaseAndIsolation(t *testing.T) {
	host := &binaryFixture{}
	var b backend
	open := func(source io.ReadCloser) string {
		var reply struct{ Stream string }
		if err := json.Unmarshal(b.responseBody(Response{Status: 200, Stream: source}), &reply); err != nil {
			t.Fatal(err)
		}
		return reply.Stream
	}
	a, other := &bodyFixture{data: []byte("a")}, &bodyFixture{data: []byte("b")}
	id, next := open(a), open(other)
	b.readResponse(host, id, "read")
	first := &b.bodies[id].buf[0]
	b.readResponse(host, id, "read")
	b.readResponse(host, next, "read")
	if first != &b.bodies[id].buf[0] || first == &b.bodies[next].buf[0] {
		t.Fatal("buffer ownership")
	}
	b.readResponse(host, id, "close")
	if a.closes != 1 || other.closes != 0 {
		t.Fatal("early release")
	}
	b.handle = func(Storage, Request) Response { return Response{Status: 200, Body: "x", Stream: a} }
	if b.dispatch("http.handle", []byte(`{"method":"GET","path":"/"}`)) != nil || a.closes != 2 {
		t.Fatal("ambiguous response accepted")
	}
	b.dispatch("plugin.stop", nil)
	if other.closes != 1 || len(b.bodies) != 0 {
		t.Fatal("unreleased response")
	}
}
func TestHTTPReaders(t *testing.T) {
	reader := &requestReader{host: &binaryFixture{}, id: "x"}
	var buf [2]byte
	if n, err := reader.Read(buf[:]); n != 2 || err != nil || string(buf[:]) != "ab" {
		t.Fatal(n, err)
	}
	if n, err := reader.Read(buf[:]); n != 1 || !errors.Is(err, io.EOF) || buf[0] != 'c' {
		t.Fatal(n, err)
	}
	if n, err := reader.Read(buf[:]); n != 0 || !errors.Is(err, io.EOF) {
		t.Fatal(n, err)
	}
	b := backend{handle: func(_ Storage, req Request) Response {
		got, err := io.ReadAll(req.Reader())
		if err != nil || len(got) != 0 {
			t.Fatal(err, got)
		}
		return Response{Status: 204}
	}}
	b.dispatch("http.handle", []byte(`{"method":"PUT","path":"/"}`))
}
