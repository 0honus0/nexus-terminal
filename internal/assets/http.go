package assets

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"path"
	"path/filepath"
	"strings"

	"github.com/0honus0/nexus-terminal/internal/web"
)

const frontendBase = "/api/marketplace/frontends/"

// Use an explicit allowlist even on images without an OS MIME database.
var types = map[string]string{
	".js": "text/javascript; charset=utf-8", ".mjs": "text/javascript; charset=utf-8",
	".css": "text/css; charset=utf-8", ".json": "application/json",
	".wasm": "application/wasm", ".bcmap": "application/octet-stream", ".pfb": "application/x-font-type1",
	".woff": "font/woff", ".woff2": "font/woff2", ".ttf": "font/ttf", ".otf": "font/otf",
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".webp": "image/webp",
	".avif": "image/avif", ".gif": "image/gif", ".ico": "image/x-icon", ".svg": "image/svg+xml",
	".mp3": "audio/mpeg", ".ogg": "audio/ogg", ".mp4": "video/mp4", ".webm": "video/webm",
}

func contentType(name string) string { return types[strings.ToLower(path.Ext(name))] }

// Let ServeContent compute the length of the stored file and check HTTP
// preconditions before advertising a gzip body, especially for 304 and 412.
type gzipResponse struct{ http.ResponseWriter }

func (w gzipResponse) WriteHeader(status int) {
	if status == http.StatusOK {
		w.Header().Set("Content-Encoding", "gzip")
	}
	w.ResponseWriter.WriteHeader(status)
}

func (s *Store) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET "+frontendBase+"{pluginID}/{revision}/{asset...}", s.ServeHTTP)
}

// ServeHTTP expects the pluginID, revision and asset path variables set by Register.
func (s *Store) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	item := s.active[r.PathValue("pluginID")]
	s.mu.Unlock()

	name := r.PathValue("asset")
	mime := contentType(name)
	if item == nil || item.revision != r.PathValue("revision") || !validPath(name) || mime == "" || (item.singleFile != "" && name != item.singleFile) {
		web.Fail(w, 404, "MARKETPLACE_FRONTEND_NOT_FOUND")
		return
	}
	stored := browserPath(name)
	file, err := item.root.Open(filepath.FromSlash(stored))
	if err != nil {
		web.Fail(w, 404, "MARKETPLACE_FRONTEND_NOT_FOUND")
		return
	}
	defer file.Close()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	defer context.AfterFunc(item.ctx, cancel)()
	defer context.AfterFunc(ctx, func() { file.Close() })()
	if r.Context().Err() != nil {
		return
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || item.ctx.Err() != nil {
		web.Fail(w, 404, "MARKETPLACE_FRONTEND_NOT_FOUND")
		return
	}
	csp := "sandbox; default-src 'none'"
	if item.singleFile == "" && !strings.Contains(name, "/") && strings.HasSuffix(name, ".wasm.worker.mjs") {
		csp += "; script-src 'wasm-unsafe-eval'"
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("Content-Security-Policy", csp)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	var content io.ReadSeeker = file
	variant := name
	if stored != name {
		w.Header().Set("Vary", "Accept-Encoding")
		// Byte ranges refer to the original resource. Send whole gzip members
		// only, so clients never receive a fragment they cannot decode.
		if r.Header.Get("Range") == "" && web.AcceptsGzip(r.Header) {
			variant = stored
			w = gzipResponse{w}
		} else {
			size, err := identitySize(file, info.Size())
			if err != nil {
				web.Fail(w, 500, "HTTP_INTERNAL_ERROR")
				return
			}
			reader := &identityReader{ctx: ctx, file: file}
			defer reader.close()
			content = io.NewSectionReader(reader, 0, size)
		}
	}
	w.Header().Set("ETag", fmt.Sprintf(`"%x"`, sha256.Sum256([]byte(item.revision+"/"+variant))))
	http.ServeContent(w, r, name, info.ModTime(), content)
}
