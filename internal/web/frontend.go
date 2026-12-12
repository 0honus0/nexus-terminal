package web

import (
	"compress/gzip"
	"encoding/binary"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
)

// Frontend serves only the public build tree. Missing modules must return 404,
// never the HTML shell, so dynamic import can report the failed asset.
type Frontend struct {
	Files fs.FS
}

func (f Frontend) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.NotFound(w, r)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/")
	if name == "" || name == "login" || strings.HasPrefix(name, "login/") {
		name = "index.html"
	}
	if f.Files == nil || !fs.ValidPath(name) || strings.HasSuffix(name, ".gz") || strings.Contains(name, "\\") {
		http.NotFound(w, r)
		return
	}
	file, err := f.Files.Open(name)
	compressed := false
	if err != nil {
		file, err = f.Files.Open(name + ".gz")
		compressed = true
	}
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer file.Close()
	stat, err := file.Stat()
	if err != nil || !stat.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Cache-Control", "no-cache")
	if strings.HasPrefix(name, "assets/") {
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	contentType := mime.TypeByExtension(path.Ext(name))
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	h.Set("Content-Type", contentType)
	if !compressed {
		if reader, ok := file.(io.ReadSeeker); ok {
			http.ServeContent(w, r, name, stat.ModTime(), reader)
			return
		}
		h.Set("Content-Length", strconv.FormatInt(stat.Size(), 10))
	} else {
		h.Set("Vary", "Accept-Encoding")
		if AcceptsGzip(r.Header) {
			h.Set("Content-Encoding", "gzip")
			h.Set("Content-Length", strconv.FormatInt(stat.Size(), 10))
		} else {
			reader, err := gzip.NewReader(file)
			if err != nil {
				Fail(w, 500, "HTTP_INTERNAL_ERROR")
				return
			}
			defer reader.Close()
			// bundle.mjs emits a single gzip member for each asset. Its ISIZE
			// trailer gives the identity length without buffering inflated JS.
			if source, ok := file.(io.ReaderAt); ok && stat.Size() >= 4 {
				var size [4]byte
				if _, err := source.ReadAt(size[:], stat.Size()-4); err == nil {
					h.Set("Content-Length", strconv.FormatUint(uint64(binary.LittleEndian.Uint32(size[:])), 10))
				}
			}
			if r.Method != "HEAD" {
				_, _ = io.Copy(w, reader)
			}
			return
		}
	}
	if r.Method != "HEAD" {
		_, _ = io.Copy(w, file)
	}
}

// AcceptsGzip reports whether a precompressed asset can be sent as gzip.
// An explicit quality for gzip takes precedence over the wildcard.
func AcceptsGzip(header http.Header) bool {
	wildcard := false
	for _, value := range header.Values("Accept-Encoding") {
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
