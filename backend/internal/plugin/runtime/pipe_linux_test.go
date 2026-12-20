package runtime

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"
)

func TestInputPipeOwnershipAndCompletion(t *testing.T) {
	for _, broken := range []bool{false, true} {
		owner := &Instance{}
		tfer := &transfer{controller: http.NewResponseController(httptest.NewRecorder())}
		ctx := context.WithValue(t.Context(), transferKey{}, tfer)
		data := bytes.Repeat([]byte{0, 4, 255}, 200000)
		u := &upload{inst: owner, reader: bytes.NewReader(data)}
		if broken {
			u.reader = truncatedReader{}
		}
		ctx = context.WithValue(ctx, inputKey{}, u)
		if _, err := new(Instance).pipe(ctx, nil); err == nil {
			t.Fatal("foreign owner")
		}
		raw, err := owner.pipe(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		file := os.NewFile(uintptr(binary.LittleEndian.Uint32(raw)), "test")
		defer file.Close()
		if _, err := owner.readUpload(ctx, nil); err == nil {
			t.Fatal("second consumer")
		}
		var out bytes.Buffer
		for {
			var size uint32
			err := binary.Read(file, binary.LittleEndian, &size)
			if broken && err == io.EOF {
				break
			}
			if err != nil || broken {
				t.Fatal("invalid termination", size, err)
			}
			if size == 0 {
				break
			}
			if _, err := io.CopyN(&out, file, int64(size)); err != nil {
				t.Fatal(err)
			}
		}
		tfer.pump.stop(tfer)
		if !broken && !bytes.Equal(out.Bytes(), data) {
			t.Fatal("changed bytes")
		}
	}
}
func TestInputPipeStopUnblocksBackpressure(t *testing.T) {
	inst := &Instance{}
	tfer := &transfer{controller: http.NewResponseController(httptest.NewRecorder())}
	ctx := context.WithValue(t.Context(), transferKey{}, tfer)
	reading := make(chan struct{})
	u := &upload{inst: inst, reader: uploadReader(func(b []byte) (int, error) {
		select {
		case <-reading:
		default:
			close(reading)
		}
		return len(b), nil
	})}
	ctx = context.WithValue(ctx, inputKey{}, u)
	raw, err := inst.pipe(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer os.NewFile(uintptr(binary.LittleEndian.Uint32(raw)), "test").Close()
	<-reading
	go tfer.pump.stop(tfer)
	select {
	case <-tfer.pump.done:
	case <-time.After(time.Second):
		t.Fatal("blocked writer leaked")
	}
}

func TestBinaryHandoffScope(t *testing.T) {
	inst := &Instance{}
	tr := &transfer{controller: http.NewResponseController(httptest.NewRecorder())}
	ctx := context.WithValue(t.Context(), transferKey{}, tr)
	ctx = context.WithValue(ctx, uploadKey{}, &upload{inst: inst, id: "body", reader: bytes.NewReader([]byte("data"))})
	for _, meta := range []string{
		`{"upload":"body","forward":true}`,
		`{"upload":"body","pluginId":"undeclared","method":"content.write"}`,
	} {
		data := binary.LittleEndian.AppendUint32(nil, uint32(len(meta)))
		if _, err := inst.binaryRPC(ctx, append(data, meta...)); err == nil {
			t.Fatal("unexpected handoff")
		}
	}
	if _, err := inst.readUpload(ctx, []byte("body")); err != nil {
		t.Fatal(err)
	}
	if _, err := inst.pipe(ctx, []byte("body")); err == nil {
		t.Fatal("partial handoff")
	}
	if _, err := inst.binaryRPC(ctx, []byte{255, 255, 255, 255}); err == nil {
		t.Fatal("invalid frame size")
	}
	out := &output{owner: inst}
	inst.request = context.WithValue(ctx, outputKey{}, out)
	if _, err := inst.callback("stream.push", []byte{1, 0, 255}); err != nil {
		t.Fatal(err)
	}
	if _, err := inst.callback("stream.push", []byte("again")); err == nil {
		t.Fatal("two outputs")
	}
	if _, err := (&Instance{request: inst.request}).callback("stream.push", []byte("foreign")); err == nil {
		t.Fatal("foreign output")
	}
	if !bytes.Equal(out.data, []byte{1, 0, 255}) {
		t.Fatal(out.data)
	}
}
