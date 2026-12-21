package httpserver

import (
	"net/http"
	"net/url"
	"strings"
)

// RequestOrigin uses the configured origin or the actual request authority.
func RequestOrigin(r *http.Request, public string) string {
	if public != "" {
		return public
	}
	if r.TLS != nil {
		return "https://" + r.Host
	}
	return "http://" + r.Host
}

// OriginPolicy validates the browser origin without trusting forwarding headers.
// A reverse proxy must preserve Host and use the configured public origin.
type OriginPolicy struct {
	Next            http.Handler
	Public          *url.URL
	ProtectedPrefix string
	Exempt          func(*http.Request) bool
}

func (p OriginPolicy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "same-origin")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Cache-Control", "no-store")
	if p.Exempt != nil && p.Exempt(r) {
		p.Next.ServeHTTP(w, r)
		return
	}
	expected := RequestOrigin(r, "")
	if p.Public != nil && p.Public.Host != "" {
		if !strings.EqualFold(r.Host, p.Public.Host) {
			Fail(w, 403, "HTTP_ORIGIN_DENIED")
			return
		}
		expected = p.Public.String()
	}
	site := r.Header.Get("Sec-Fetch-Site")
	origins := r.Header.Values("Origin")
	if strings.HasPrefix(r.URL.Path, p.ProtectedPrefix) && (site == "cross-site" || site == "same-site" && r.Method != "GET" && r.Method != "HEAD" || len(origins) > 1 || len(origins) == 1 && !strings.EqualFold(origins[0], expected)) {
		Fail(w, 403, "HTTP_ORIGIN_DENIED")
		return
	}
	p.Next.ServeHTTP(w, r)
}
