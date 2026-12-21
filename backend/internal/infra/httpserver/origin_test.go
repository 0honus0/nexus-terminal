package httpserver

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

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
