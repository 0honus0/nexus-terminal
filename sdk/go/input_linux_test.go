package nexus

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os"
	"testing"
)

func TestPipeTermination(t *testing.T) {
	for _, complete := range []bool{false, true} {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		payload := []byte{2, 0, 0, 0, 0, 255, 1, 0, 0, 0, 3}
		if complete {
			payload = append(payload, 0, 0, 0, 0)
		}
		if _, err = w.Write(payload); err != nil {
			t.Fatal(err)
		}
		w.Close()
		body := &pipeReader{file: r}
		got, err := io.ReadAll(body)
		body.Close()
		if !bytes.Equal(got, []byte{0, 255, 3}) || complete && err != nil || !complete && !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatal(got, err)
		}
	}
}

type rpcFixture struct {
	Storage
	t *testing.T
}

func (f rpcFixture) Binary(method string, wire []byte) ([]byte, error) {
	size := binary.LittleEndian.Uint32(wire)
	var meta struct {
		Method, Upload string
		Forward        bool
	}
	if method != "plugin.stream" || json.Unmarshal(wire[4:4+size], &meta) != nil || meta.Method != "read" {
		f.t.Fatal(method, meta)
	}
	block := wire[4+size:]
	if meta.Forward && (meta.Upload != "local" || len(block) != 0) {
		f.t.Fatal(meta)
	}
	head := []byte(`{"status":200,"body":"done"}`)
	return append(append(binary.LittleEndian.AppendUint32(nil, uint32(len(head))), head...), block...), nil
}
func TestRPCStream(t *testing.T) {
	f := rpcFixture{t: t}
	for _, opt := range []StreamOptions{{Block: []byte{255, 0, 2}}, {Request: &Request{upload: "local"}, Forward: true}} {
		reply, got, err := CallStream(f, "provider", "read", nil, opt)
		if err != nil || reply.Body != "done" || !bytes.Equal(got, opt.Block) {
			t.Fatal(reply, got, err)
		}
	}
}
