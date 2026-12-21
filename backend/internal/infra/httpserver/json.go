// Package httpserver implements the browser HTTP contract shared by host modules.
package httpserver

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"unicode/utf8"
)

func JSON(w http.ResponseWriter, value any) {
	JSONStatus(w, http.StatusOK, value)
}

func JSONStatus(w http.ResponseWriter, status int, value any) {
	data, err := json.Marshal(value)
	if err != nil {
		slog.Error("HTTP_RESPONSE_INVALID")
		Fail(w, 500, "HTTP_INTERNAL_ERROR")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

func Fail(w http.ResponseWriter, status int, code string) {
	FailWithDetails(w, status, code, nil)
}

// FailWithDetails attaches only explicitly selected, user-visible recovery data.
func FailWithDetails(w http.ResponseWriter, status int, code string, details any) {
	h := w.Header()
	h.Del("Content-Length")
	h.Del("Content-Encoding")
	h.Set("Content-Type", "application/problem+json; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(struct {
		Type    string `json:"type"`
		Status  int    `json:"status"`
		Code    string `json:"code"`
		Details any    `json:"details,omitempty"`
	}{"about:blank", status, code, details})
}

func Decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	return DecodeLimit(w, r, dst, 1<<20)
}

// DecodeLimit accepts one JSON object. A false return means the error is already sent.
func DecodeLimit(w http.ResponseWriter, r *http.Request, dst any, limit int64) bool {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		Fail(w, 415, "HTTP_UNSUPPORTED_MEDIA_TYPE")
		return false
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	var large *http.MaxBytesError
	if errors.As(err, &large) {
		Fail(w, 413, "HTTP_PAYLOAD_TOO_LARGE")
		return false
	}
	raw = bytes.TrimSpace(raw)
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err != nil || len(raw) == 0 || raw[0] != '{' || !utf8.Valid(raw) || dec.Decode(dst) != nil || dec.Decode(new(any)) != io.EOF {
		Fail(w, 400, "HTTP_INVALID_REQUEST")
		return false
	}
	return true
}
