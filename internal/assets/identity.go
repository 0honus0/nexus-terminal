package assets

import (
	"compress/gzip"
	"context"
	"encoding/binary"
	"io"
	"os"
	"sync"
)

// Each browser asset is one gzip member smaller than 4 GiB before compression.
// Read its original size without inflating it for HEAD or a conditional request.
func identitySize(file *os.File, size int64) (int64, error) {
	var trailer [4]byte
	if _, err := file.ReadAt(trailer[:], size-4); err != nil {
		return 0, err
	}
	n := int64(binary.LittleEndian.Uint32(trailer[:]))
	if n > maxArchive {
		return 0, errPackage
	}
	return n, nil
}

// identityReader backs the seekable section used by http.ServeContent.
// Sequential reads reuse one decoder. A backward range restarts the stream.
// ServeContent may finish a multipart range on a separate goroutine.
type identityReader struct {
	ctx    context.Context
	file   *os.File
	mu     sync.Mutex
	reader *gzip.Reader
	offset int64
}

func (s *identityReader) ReadAt(p []byte, off int64) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.reader == nil {
		reader, err := gzip.NewReader(s.file)
		if err != nil {
			return 0, err
		}
		s.reader = reader
	} else if off < s.offset {
		if _, err := s.file.Seek(0, io.SeekStart); err != nil {
			return 0, err
		}
		if err := s.reader.Reset(s.file); err != nil {
			return 0, err
		}
		s.offset = 0
	}
	reader := contextReader{s.ctx, s.reader}
	if off > s.offset {
		n, err := io.CopyN(io.Discard, reader, off-s.offset)
		s.offset += n
		if err != nil {
			return 0, err
		}
	}
	n, err := io.ReadFull(reader, p)
	s.offset += int64(n)
	return n, err
}

func (s *identityReader) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.reader != nil {
		s.reader.Close()
	}
}
