package httpserver

import (
	"compress/gzip"
	"context"
	"encoding/binary"
	"io"
	"io/fs"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// ServeGzip serves a single gzip member stored by the bundler or plugin installer.
// A byte range always addresses uncompressed bytes. The caller owns the file.
func ServeGzip(w http.ResponseWriter, r *http.Request, name string, file fs.File, info fs.FileInfo, maxSize int64) {
	h := w.Header()
	h.Set("Vary", "Accept-Encoding")
	source, seekable := file.(io.ReaderAt)
	if UseGzip(r) {
		if seekable {
			http.ServeContent(gzipResponse{w}, r, name, info.ModTime(), io.NewSectionReader(source, 0, info.Size()))
			return
		}
		h.Set("Content-Encoding", "gzip")
		h.Set("Content-Length", strconv.FormatInt(info.Size(), 10))
		if r.Method != http.MethodHead {
			_, _ = io.Copy(w, file)
		}
		return
	}
	// Host.StaticFiles accepts arbitrary fs.FS implementations. Embedded files
	// and installed packages are seekable, but custom files may only stream.
	if !seekable {
		reader, err := gzip.NewReader(file)
		if err != nil {
			Fail(w, 500, "HTTP_INTERNAL_ERROR")
			return
		}
		defer reader.Close()
		if r.Method != http.MethodHead {
			// A streaming file has no addressable ISIZE. Stop at the same
			// limit as seekable files and verify EOF so an oversized or
			// corrupt response cannot be cached as a complete asset.
			if _, err := io.Copy(w, io.LimitReader(reader, maxSize)); err != nil {
				panic(http.ErrAbortHandler)
			}
			var extra [1]byte
			if _, err := io.ReadFull(reader, extra[:]); err != io.EOF {
				panic(http.ErrAbortHandler)
			}
		}
		return
	}
	// Read ISIZE without inflating the asset for a HEAD or conditional request.
	if info.Size() < 4 {
		Fail(w, 500, "HTTP_INTERNAL_ERROR")
		return
	}
	var trailer [4]byte
	_, err := source.ReadAt(trailer[:], info.Size()-4)
	size := int64(binary.LittleEndian.Uint32(trailer[:]))
	if err != nil || size > maxSize {
		Fail(w, 500, "HTTP_INTERNAL_ERROR")
		return
	}
	// ServeContent commits the response status before the first ReadAt.
	// Validate the gzip header before it can send a cacheable success.
	section := io.NewSectionReader(source, 0, info.Size())
	decoder, err := gzip.NewReader(section)
	if err != nil {
		Fail(w, 500, "HTTP_INTERNAL_ERROR")
		return
	}
	reader := &identityReader{ctx: r.Context(), file: section, reader: decoder}
	defer reader.close()
	http.ServeContent(w, r, name, info.ModTime(), io.NewSectionReader(reader, 0, size))
}

// Let ServeContent compute the length of the stored file and check HTTP
// preconditions before advertising a gzip body, especially for 304 and 412.
type gzipResponse struct{ http.ResponseWriter }

func (w gzipResponse) WriteHeader(status int) {
	if status == http.StatusOK {
		w.Header().Set("Content-Encoding", "gzip")
	}
	w.ResponseWriter.WriteHeader(status)
}

// identityReader backs the seekable section used by http.ServeContent.
// Sequential reads reuse one decoder. A backward range restarts the stream.
// ServeContent may finish a multipart range on a separate goroutine.
type identityReader struct {
	ctx    context.Context
	file   *io.SectionReader
	mu     sync.Mutex
	reader *gzip.Reader
	offset int64
}

func (s *identityReader) ReadAt(p []byte, off int64) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.file == nil {
		return 0, fs.ErrClosed
	}
	if off < s.offset {
		if _, err := s.file.Seek(0, io.SeekStart); err != nil {
			return 0, err
		}
		if err := s.reader.Reset(s.file); err != nil {
			return 0, err
		}
		s.offset = 0
	}

	if off > s.offset {
		n, err := io.CopyN(io.Discard, s, off-s.offset)
		s.offset += n
		if err != nil {
			return 0, err
		}
	}
	n, err := io.ReadFull(s, p)
	s.offset += int64(n)
	return n, err
}

// Called only by ReadAt under the mutex, including while skipping to a range.
func (s *identityReader) Read(p []byte) (int, error) {
	if err := s.ctx.Err(); err != nil {
		return 0, err
	}
	return s.reader.Read(p)
}

func (s *identityReader) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.file = nil
	s.reader.Close()
}

// UseGzip selects encoded bytes only for whole responses. An explicit
// quality for gzip takes precedence over the wildcard.
func UseGzip(r *http.Request) bool {
	if r.Header.Get("Range") != "" {
		return false
	}
	wildcard := false
	for _, value := range r.Header.Values("Accept-Encoding") {
		for item := range strings.SplitSeq(value, ",") {
			name, param, has := strings.Cut(strings.TrimSpace(item), ";")
			name = strings.TrimSpace(name)
			if !strings.EqualFold(name, "gzip") && name != "*" {
				continue
			}
			allowed := true
			if has {
				key, value, _ := strings.Cut(strings.TrimSpace(param), "=")
				q, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
				allowed = strings.EqualFold(strings.TrimSpace(key), "q") && err == nil && q > 0 && q <= 1
			}
			if name != "*" {
				return allowed
			}
			wildcard = allowed
		}
	}
	return wildcard
}
