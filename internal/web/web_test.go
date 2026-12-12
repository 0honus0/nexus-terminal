package web

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
)

func TestFrontend(t *testing.T) {
	var js bytes.Buffer
	gz := gzip.NewWriter(&js)
	_, _ = io.WriteString(gz, "export default 1")
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	f := Frontend{Files: fstest.MapFS{"index.html": {Data: []byte("<html>")}, "assets/app-hash.js.gz": {Data: js.Bytes()}}}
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
