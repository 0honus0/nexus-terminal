package httpserver

import (
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
)

// StaticHandler serves only the public build tree. Missing modules must return 404,
// never the HTML shell, so dynamic import can report the failed asset.
type StaticHandler struct {
	Files      fs.FS
	IndexRoute func(string) bool
}

func (f StaticHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.NotFound(w, r)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/")
	if name == "" || f.IndexRoute != nil && f.IndexRoute(r.URL.Path) {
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
	if compressed {
		// Production bundles contain a single gzip member per file.
		ServeGzip(w, r, name, file, stat, 1<<32-1)
		return
	}
	if reader, ok := file.(io.ReadSeeker); ok {
		http.ServeContent(w, r, name, stat.ModTime(), reader)
		return
	}
	h.Set("Content-Length", strconv.FormatInt(stat.Size(), 10))
	if r.Method != http.MethodHead {
		_, _ = io.Copy(w, file)
	}
}
