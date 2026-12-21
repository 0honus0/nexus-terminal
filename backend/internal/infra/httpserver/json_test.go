package httpserver

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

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
