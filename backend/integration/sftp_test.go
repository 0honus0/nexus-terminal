package integration_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/google/uuid"
)

func readAttachment(t *testing.T, ctx context.Context, ws *websocket.Conn) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var ack struct{ Type, AttachmentID string }
	must(t, wsjson.Read(ctx, ws, &ack))
	if ack.Type != "attached" || len(ack.AttachmentID) != 36 || uuid.Validate(ack.AttachmentID) != nil {
		t.Fatal("invalid file session attachment")
	}
	return ack.AttachmentID
}

// The fixture has no shell or host filesystem access. Every operation traverses
// the real Rust file manager, Go dependency graph and encrypted credential store.
func TestNativeSFTP(t *testing.T) {
	var f localConnection
	f.start(t, fileManagerID)
	c, h := &f.owner, &f.host
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	var result struct {
		Result struct {
			State, Fingerprint string
			Session            struct{ ID string }
		}
	}
	const sessions = fileManagerPath + "/sessions"
	input := map[string]string{"connectionId": f.id}
	c.call(t, "POST", sessions, encode(t, input), 200, &result)
	if result.Result.State != "confirm-host" || result.Result.Fingerprint != f.pin {
		t.Fatal("missing host key confirmation")
	}
	input["hostKeyFingerprint"] = f.pin
	c.call(t, "POST", sessions, encode(t, input), 200, &result)
	id := result.Result.Session.ID
	f.expectEvent(t, "authenticated")
	if result.Result.State != "opened" || id == "" {
		t.Fatal("no SFTP session")
	}
	origin, err := url.Parse(h.origin)
	must(t, err)
	headers := http.Request{Header: http.Header{"Origin": {h.origin}}}
	for _, cookie := range c.http.Jar.Cookies(origin) {
		headers.AddCookie(cookie)
	}
	ws, _, err := websocket.Dial(ctx, "ws://"+origin.Host+fileManagerPath+"/file-session?sessionId="+id, &websocket.DialOptions{HTTPHeader: headers.Header})
	must(t, err)
	defer ws.CloseNow()
	readAttachment(t, ctx, ws)
	base := sessions + "/" + id
	var listing struct{ Entries []struct{ Name string } }
	c.call(t, "GET", base+"/directory?path=/", "", 200, &listing)
	if len(listing.Entries) != 2 {
		t.Fatal("missing remote files")
	}
	var other device
	other.connect(t, h, false)
	other.call(t, "GET", base+"/directory?path=/", "", 404, nil)
	const filename = "/目录/文件.bin"
	endpoint := h.origin + base + "/file?path=" + url.QueryEscape(filename)
	transfer := func(method, span string, input []byte, want int) ([]byte, http.Header) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(input))
		must(t, err)
		req.Header.Set("Origin", h.origin)
		if method == "PUT" {
			req.Header.Set("Content-Type", "application/octet-stream")
		}
		if span != "" {
			req.Header.Set("Range", span)
		}
		response, err := c.http.Do(req)
		must(t, err)
		defer response.Body.Close()
		data, err := io.ReadAll(response.Body)
		must(t, err)
		if response.StatusCode != want {
			t.Fatalf("%s: expected %d, got %d (%d bytes)", method, want, response.StatusCode, len(data))
		}
		return data, response.Header
	}
	data := bytes.Repeat([]byte{0, 1, 2, 255, 128}, 300001)
	transfer("PUT", "", data, 204)
	transfer("PUT", "", data, 409)
	info, headersOut := transfer("HEAD", "", nil, 200)
	if len(info) != 0 || headersOut.Get("Content-Length") != "1500005" {
		t.Fatal("invalid HEAD")
	}
	part, headersOut := transfer("GET", "bytes=3-8", nil, 206)
	if !bytes.Equal(part, data[3:9]) || headersOut.Get("Content-Range") != "bytes 3-8/1500005" {
		t.Fatal("invalid partial download")
	}
	transfer("GET", "bytes=9000000-", nil, 416)
	all, _ := transfer("GET", "", nil, 200)
	if !bytes.Equal(all, data) {
		t.Fatal("corrupt SFTP round trip")
	}
	c.call(t, "DELETE", base, "", 204, nil)
	f.expectEvent(t, "released")
	c.call(t, "GET", base+"/directory?path=/", "", 404, nil)
}
