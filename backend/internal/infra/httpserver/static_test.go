package httpserver

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
)

func TestStaticHandler(t *testing.T) {
	var js bytes.Buffer
	gz := gzip.NewWriter(&js)
	_, _ = io.WriteString(gz, "export default 1")
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	f := StaticHandler{IndexRoute: func(path string) bool { return path == "/entry" }, Files: fstest.MapFS{"index.html": {Data: []byte("<html>")}, "assets/app-hash.js.gz": {Data: js.Bytes()}}}
	for _, tt := range []struct {
		path, accept string
		status       int
		body         string
	}{
		{"/entry", "", 200, "<html>"}, {"/login", "", 404, ""}, {"/", "", 200, "<html>"},
		{"/assets/app-hash.js", "br, gzip", 200, js.String()},
		{"/assets/app-hash.js", "gzip;q=0", 200, "export default 1"},
		{"/assets/missing.js", "", 404, ""}, {"/assets/app-hash.js.gz", "", 404, ""}, {"/assets/../index.html", "", 404, ""},
	} {
		req := httptest.NewRequest("GET", tt.path, nil)
		req.Header.Set("Accept-Encoding", tt.accept)
		w := httptest.NewRecorder()
		f.ServeHTTP(w, req)
		if w.Code != tt.status || tt.status == 200 && w.Body.String() != tt.body {
			t.Fatalf("%q with %q: %d %q", tt.path, tt.accept, w.Code, w.Body)
		}
		if tt.status == 200 && (w.Header().Get("ETag") != "" || !strings.HasPrefix(tt.path, "/assets/") && w.Header().Get("Cache-Control") != "no-cache") {
			t.Fatalf("unexpected desktop cache policy: %v", w.Header())
		}
		if tt.status == 200 && strings.HasPrefix(tt.path, "/assets/") {
			if w.Header().Get("Content-Length") != strconv.Itoa(len(tt.body)) {
				t.Fatalf("%s: %v", tt.path, w.Header())
			}
			if !strings.Contains(w.Header().Get("Cache-Control"), "immutable") || w.Header().Get("Vary") != "Accept-Encoding" || !strings.Contains(w.Header().Get("Content-Type"), "javascript") {
				t.Fatal(w.Header())
			}
		}
	}
}

func TestStaticHandlerInvalidGzipHeader(t *testing.T) {
	f := StaticHandler{Files: fstest.MapFS{"assets/app.js.gz": {Data: []byte("not a gzip member with a trailer\x02\x00\x00\x00")}}}
	w := httptest.NewRecorder()
	f.ServeHTTP(w, httptest.NewRequest("GET", "/assets/app.js", nil))
	if w.Code != http.StatusInternalServerError || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("invalid compressed module served as a cacheable asset: %d %v", w.Code, w.Header())
	}
}

func TestStaticHandlerCompressedRanges(t *testing.T) {
	const source = "0123456789abcdef"
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	_, _ = io.WriteString(gz, source)
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	f := StaticHandler{Files: fstest.MapFS{"assets/app.js.gz": {Data: buf.Bytes()}}}
	for _, tc := range []struct {
		method, interval string
		status           int
		length, body     string
	}{
		{"GET", "bytes=3-6", 206, "4", "3456"},
		{"GET", "bytes=-2", 206, "2", "ef"},
		{"HEAD", "bytes=1-3", 206, "3", ""},
		{"GET", "bytes=100-", 416, "", ""},
	} {
		req := httptest.NewRequest(tc.method, "/assets/app.js", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		req.Header.Set("Range", tc.interval)
		w := httptest.NewRecorder()
		f.ServeHTTP(w, req)
		if w.Code != tc.status || w.Header().Get("Content-Encoding") != "" || w.Header().Get("Vary") != "Accept-Encoding" || tc.status == 206 && (w.Header().Get("Content-Length") != tc.length || w.Body.String() != tc.body) {
			t.Fatalf("%s %s returned %d %v %q", tc.method, tc.interval, w.Code, w.Header(), w.Body.String())
		}
	}
}
