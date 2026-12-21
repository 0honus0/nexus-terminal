package assets

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"path"
	"path/filepath"
	"strings"

	"github.com/0honus0/nexus-terminal/backend/internal/infra/httpserver"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/catalog"
)

const FrontendBase = "/api/registry/frontends/"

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

// ServeFrontend expects pluginID, revision and asset path variables.
// A false result leaves the response untouched for the caller's missing-asset handling.
func (s *Store) ServeFrontend(w http.ResponseWriter, r *http.Request) bool {
	s.mu.Lock()
	item := s.active[r.PathValue("pluginID")]
	s.mu.Unlock()

	name := r.PathValue("asset")
	mime := contentType(name)
	if item == nil || item.revision != r.PathValue("revision") || !catalog.ValidPackagePath(name) || mime == "" || (item.singleFile != "" && name != item.singleFile) {
		return false
	}
	stored := browserPath(name)
	file, err := item.root.Open(filepath.FromSlash(stored))
	if err != nil {
		return false
	}
	defer file.Close()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	defer context.AfterFunc(item.ctx, cancel)()
	defer context.AfterFunc(ctx, func() { file.Close() })()
	if r.Context().Err() != nil {
		return true
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || item.ctx.Err() != nil {
		return false
	}
	csp := "sandbox; default-src 'none'"
	if item.singleFile == "" && !strings.Contains(name, "/") && strings.HasSuffix(name, ".wasm.worker.mjs") {
		csp += "; script-src 'wasm-unsafe-eval'"
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("Content-Security-Policy", csp)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	variant := name
	if stored != name && httpserver.UseGzip(r) {
		variant = stored
	}
	w.Header().Set("ETag", fmt.Sprintf(`"%x"`, sha256.Sum256([]byte(item.revision+"/"+variant))))
	if stored != name {
		httpserver.ServeGzip(w, r.WithContext(ctx), name, file, info, maxArchive)
		return true
	}
	http.ServeContent(w, r, name, info.ModTime(), file)
	return true
}
