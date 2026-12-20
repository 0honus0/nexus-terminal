package nexus

import (
	"encoding/binary"
	"io"
	"os"
)

// TakeInput moves the unread HTTP body (nil request for RPC) into an owned,
// interruptible pipe. A worker must Close it before returning its final result.
// The worker never needs to retain Storage or invoke host callbacks.
func TakeInput(s Storage, request *Request) (io.ReadCloser, error) {
	var id string
	if request != nil {
		id = request.upload
		if id == "" {
			return nil, errStorage
		}
	}
	raw, err := binaryCall(s, "stream.pipe", []byte(id))
	if err != nil || len(raw) != 4 {
		return nil, errStorage
	}
	file := os.NewFile(uintptr(binary.LittleEndian.Uint32(raw)), "plugin-input")
	if file == nil {
		return nil, errStorage
	}
	return &pipeReader{file: file}, nil
}

type pipeReader struct {
	file *os.File
	left uint32
	err  error
}

func (p *pipeReader) Close() error { return p.file.Close() }

func (p *pipeReader) Read(buf []byte) (int, error) {
	if len(buf) == 0 {
		return 0, nil
	}
	if p.err != nil {
		return 0, p.err
	}
	if p.left == 0 {
		if err := binary.Read(p.file, binary.LittleEndian, &p.left); err != nil || p.left > 256<<10 {
			p.err = io.ErrUnexpectedEOF
			return 0, p.err
		}
		if p.left == 0 {
			p.err = io.EOF
			return 0, p.err
		}
	}
	n, err := p.file.Read(buf[:min(len(buf), int(p.left))])
	p.left -= uint32(n)
	if err == io.EOF {
		err = io.ErrUnexpectedEOF
	}
	p.err = err
	return n, err
}
