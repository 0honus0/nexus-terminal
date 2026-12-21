package web

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
)

func TestStreamingGzipLimit(t *testing.T) {
	var data bytes.Buffer
	writer := gzip.NewWriter(&data)
	if _, err := io.WriteString(writer, "hello"); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	files := fstest.MapFS{"test.gz": {Data: data.Bytes()}}
	for _, limit := range []int64{4, 5, 6} {
		t.Run(strconv.FormatInt(limit, 10), func(t *testing.T) {
			f, err := files.Open("test.gz")
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			info, err := f.Stat()
			if err != nil {
				t.Fatal(err)
			}
			response := httptest.NewRecorder()
			defer func() {
				cause := recover()
				if limit < 5 {
					if cause != http.ErrAbortHandler || int64(response.Body.Len()) > limit {
						t.Fatalf("expected aborted stream, cause=%v size=%d", cause, response.Body.Len())
					}
				} else if cause != nil || response.Body.String() != "hello" {
					t.Fatalf("unexpected response, cause=%v body=%q", cause, response.Body.String())
				}
			}()
			ServeGzip(response, httptest.NewRequest("GET", "/test", nil), "test", struct{ fs.File }{f}, info, limit)
		})
	}
}

func TestStaticHandler(t *testing.T) {
	var js bytes.Buffer
	gz := gzip.NewWriter(&js)
	_, _ = io.WriteString(gz, "export default 1")
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	f := StaticHandler{Files: fstest.MapFS{"index.html": {Data: []byte("<html>")}, "assets/app-hash.js.gz": {Data: js.Bytes()}}}
	for _, tt := range []struct {
		path, accept string
		status       int
		body         string
	}{
		{"/login", "", 200, "<html>"}, {"/", "", 200, "<html>"},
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

func TestDecode(t *testing.T) {
	for _, tt := range []struct {
		body, media string
		status      int
	}{
		{"{}", "application/json", 200}, {"{}{}", "application/json", 400}, {"null", "application/json", 400},
		{"{}", "text/plain", 415}, {`{"y":1}`, "application/json", 400}, {`{"x":1234}`, "application/json", 413},
	} {
		req := httptest.NewRequest("POST", "/", strings.NewReader(tt.body))
		req.Header.Set("Content-Type", tt.media)
		w := httptest.NewRecorder()
		var dst struct {
			X int `json:"x"`
		}
		ok := DecodeLimit(w, req, &dst, 9)
		if ok != (tt.status == 200) || w.Code != tt.status {
			t.Fatalf("%s: %d", tt.body, w.Code)
		}
		if !ok {
			var problem struct {
				Type, Code string
				Status     int
			}
			if json.Unmarshal(w.Body.Bytes(), &problem) != nil || problem.Status != tt.status || problem.Type != "about:blank" || problem.Code == "" {
				t.Fatalf("problem: %s", w.Body.String())
			}
		}
	}
}

func TestPublicOrigin(t *testing.T) {
	u, _ := url.Parse("https://desktop.example")
	policy := OriginPolicy{Public: u, Next: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })}
	for _, tt := range []struct {
		host, origin, site string
		status             int
	}{
		{"desktop.example", "https://desktop.example", "same-origin", 204},
		{"desktop.example", "http://desktop.example", "same-origin", 403},
		{"desktop.example", "", "same-site", 403}, {"desktop.example", "null", "", 403},
		{"other.example", "https://desktop.example", "", 403},
	} {
		req := httptest.NewRequest("POST", "http://"+tt.host+"/api/auth/login", nil)
		if tt.origin != "" {
			req.Header.Set("Origin", tt.origin)
		}
		req.Header.Set("Sec-Fetch-Site", tt.site)
		w := httptest.NewRecorder()
		policy.ServeHTTP(w, req)
		if w.Code != tt.status {
			t.Fatalf("host %q origin %q site %q: %d", tt.host, tt.origin, tt.site, w.Code)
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
