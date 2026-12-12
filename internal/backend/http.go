package backend

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/0honus0/nexus-terminal/internal/web"
	"github.com/google/uuid"
)

const cleanupPath = "/api/plugins/%40nexus-terminal%2Fmarketplace/manager/cleanup"

func (s *Service) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET "+cleanupPath, func(w http.ResponseWriter, r *http.Request) { web.JSON(w, s.cleanup()) })
	mux.HandleFunc("/api/plugins/{pluginID}/{path...}", s.serve)
}

type request struct {
	Method  string            `json:"method"`
	Path    string            `json:"path"`
	Query   map[string]string `json:"query"`
	Body    json.RawMessage   `json:"body"`
	Origin  string            `json:"origin"`
	Session string            `json:"session"`
	Headers map[string]string `json:"headers"`
	Upload  string            `json:"upload,omitempty"`
	Data    []byte            `json:"data,omitempty"`
}

func (s *Service) Origin(r *http.Request) string {
	if s.PublicOrigin != "" {
		return s.PublicOrigin
	}
	if r.TLS != nil {
		return "https://" + r.Host
	}
	return "http://" + r.Host
}

func (s *Service) metadata(r *http.Request) (origin, session string) {
	if s.SessionID != nil {
		session = s.SessionID(r)
	}
	return s.Origin(r), session
}

func parseQuery(raw string) (map[string]string, error) {
	query, err := url.ParseQuery(raw)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(query))
	for name, values := range query {
		if len(values) != 1 || !utf8.ValidString(name) || !utf8.ValidString(values[0]) {
			return nil, errInvalid
		}
		out[name] = values[0]
	}
	return out, nil
}

func (s *Service) serve(w http.ResponseWriter, r *http.Request) {
	if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		s.serveSocket(w, r)
		return
	}
	id := r.PathValue("pluginID")
	query, err := parseQuery(r.URL.RawQuery)
	req := request{Method: r.Method, Path: "/" + r.PathValue("path"), Query: query, Headers: map[string]string{}}
	if err != nil || !utf8.ValidString(req.Path) || strings.ContainsRune(req.Path, 0) {
		web.Fail(w, 400, "HTTP_INVALID_REQUEST")
		return
	}
	if strings.HasPrefix(req.Path, "/auth/") {
		web.Fail(w, 404, "HTTP_NOT_FOUND")
		return
	}
	switch r.Method {
	case "HEAD", "GET", "POST", "PUT", "PATCH", "DELETE":
	default:
		web.Fail(w, 405, "HTTP_METHOD_NOT_ALLOWED")
		return
	}
	req.Origin, req.Session = s.metadata(r)
	for name, values := range r.Header {
		key := strings.ToLower(name)
		switch key {
		case "content-type", "if-match", "if-range", "range", "content-range", "if-none-match":
		default:
			continue
		}
		if len(values) == 1 {
			req.Headers[key] = values[0]
		}
	}
	if r.ContentLength >= 0 {
		req.Headers["content-length"] = strconv.FormatInt(r.ContentLength, 10)
	}
	inst := s.instance(id)
	ctx, finish := s.transferContext(w, r, inst)
	defer finish()
	if ctx == nil {
		return
	}
	ctx = req.readBody(ctx, w, r, inst)
	if ctx == nil {
		return
	}
	var input bytes.Buffer
	encoder := json.NewEncoder(&input)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(req); err != nil {
		web.Fail(w, 400, "HTTP_INVALID_REQUEST")
		return
	}
	data, err := s.handleHTTP(ctx, inst, input.Bytes())
	if errors.Is(err, errUnavailable) {
		web.Fail(w, 404, "HTTP_NOT_FOUND")
		return
	}
	if err != nil {
		web.Fail(w, 500, "PLUGIN_CALL_FAILED")
		return
	}
	if inst.authMethods && s.RefreshAuth != nil && r.Method != "GET" && r.Method != "HEAD" {
		s.RefreshAuth(context.WithoutCancel(ctx))
	}
	respond(ctx, w, inst, r.Method, data)
}

// Keep small JSON objects inline even when a proxy sends a chunked request.
// A streaming plugin consumes larger objects through the same request-scoped
// upload handle as a binary body. The plugin then validates its JSON schema.
func (req *request) readBody(ctx context.Context, w http.ResponseWriter, r *http.Request, inst *Instance) context.Context {
	const inline = 1 << 20
	if r.ContentLength == 0 {
		return ctx
	}
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	var reader io.Reader = r.Body
	if media == "application/json" {
		stream := inst != nil && inst.methods["stream.handle"]
		length := r.ContentLength
		if stream && length < 0 {
			prefix, err := io.ReadAll(io.LimitReader(reader, inline+1))
			if err != nil {
				web.Fail(w, 400, "HTTP_INVALID_REQUEST")
				return nil
			}
			length = int64(len(prefix))
			reader = io.MultiReader(bytes.NewReader(prefix), reader)
		}
		if !stream || length <= inline {
			body := r.WithContext(ctx)
			body.Body = io.NopCloser(reader)
			if !web.Decode(w, body, &req.Body) {
				return nil
			}
			return ctx
		}
	} else if r.ContentLength > 0 && r.ContentLength <= inline {
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, inline))
		if err != nil {
			web.Fail(w, 400, "HTTP_INVALID_REQUEST")
			return nil
		}
		req.Data = data
		return ctx
	}
	req.Upload = uuid.NewString()
	return context.WithValue(ctx, uploadKey{}, &upload{inst: inst, id: req.Upload, reader: reader})
}

var codePattern = regexp.MustCompile("^[A-Z][A-Z0-9_]{0,127}$")

func writeResult(w http.ResponseWriter, data []byte) {
	respond(context.Background(), w, nil, "GET", data)
}

type result struct {
	Status  int
	Body    json.RawMessage
	Data    []byte
	Stream  string
	Headers map[string]string
}

func respond(ctx context.Context, w http.ResponseWriter, inst *Instance, method string, data []byte) {
	var res result
	if !utf8.Valid(data) || json.Unmarshal(data, &res) != nil {
		web.Fail(w, 502, "PLUGIN_RESPONSE_INVALID")
		return
	}
	if res.Stream != "" && inst != nil {
		defer inst.queueClose("stream.handle", map[string]string{"id": res.Stream, "event": "close"})
	}
	if ctx.Err() != nil {
		return
	}
	for name, value := range res.Headers {
		if strings.ContainsAny(value, "\r\n\x00") {
			continue
		}
		switch strings.ToLower(name) {
		case "content-disposition", "content-range", "accept-ranges", "etag", "last-modified":
		case "content-type":
			media, _, _ := mime.ParseMediaType(value)
			switch media {
			case "image/png", "image/jpeg", "image/webp", "image/gif", "image/avif", "application/json", "text/plain", "application/zip", "application/octet-stream":
			default:
				value = "application/octet-stream"
			}
		case "content-length":
			if _, err := strconv.ParseUint(value, 10, 63); err != nil || res.Status >= 400 {
				continue
			}
		case "cache-control":
			if value != "no-store" {
				continue
			}
		default:
			continue
		}
		w.Header().Set(name, value)
	}
	switch {
	case res.Status == 204 || res.Status == 205 || (method == "HEAD" && res.Status >= 200 && res.Status < 300):
		w.WriteHeader(res.Status)
		return
	case res.Status >= 200 && res.Status < 300:
		if res.Stream != "" && inst != nil && inst.methods["stream.handle"] {
			if w.Header().Get("Content-Type") == "" {
				w.Header().Set("Content-Type", "application/octet-stream")
			}
			inst.download(ctx, w, res)
			return
		}
		if res.Data != nil {
			if w.Header().Get("Content-Type") == "" {
				w.Header().Set("Content-Type", "application/octet-stream")
			}
			w.WriteHeader(res.Status)
			_, _ = w.Write(res.Data)
			return
		}
		if len(res.Body) > 0 && res.Stream == "" {
			web.JSONStatus(w, res.Status, res.Body)
			return
		}
	case res.Status >= 400 && res.Status < 600:
		var problem struct{ Code string }
		if json.Unmarshal(res.Body, &problem) == nil && codePattern.MatchString(problem.Code) {
			web.Fail(w, res.Status, problem.Code)
			return
		}
	}
	web.Fail(w, 502, "PLUGIN_RESPONSE_INVALID")
}
