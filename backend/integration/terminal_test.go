package integration_test

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func TestNativeWorkspaceSuspend(t *testing.T) {
	var f localConnection
	f.start(t, "@nexus-terminal/workspace")
	c := &f.owner
	const sessions = workspacePath + "/sessions"
	var opened struct {
		Result struct{ Session struct{ ID string } }
	}
	c.call(t, "POST", sessions, encode(t, map[string]string{"connectionId": f.id, "hostKeyFingerprint": f.pin}), 200, &opened)
	id := opened.Result.Session.ID
	if id == "" {
		t.Fatal("session missing")
	}
	f.expectEvent(t, "authenticated")
	base := sessions + "/" + id
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	origin, err := url.Parse(f.host.origin)
	must(t, err)
	req := http.Request{Header: http.Header{"Origin": {f.host.origin}}}
	for _, cookie := range c.http.Jar.Cookies(origin) {
		req.AddCookie(cookie)
	}
	dial := func(path string) *websocket.Conn {
		t.Helper()
		ws, _, err := websocket.Dial(ctx, "ws://"+origin.Host+workspacePath+path, &websocket.DialOptions{HTTPHeader: req.Header})
		must(t, err)
		ws.SetReadLimit(128 << 10)
		t.Cleanup(func() { ws.CloseNow() })
		return ws
	}

	terminal := "/terminal?sessionId=" + id
	ws := dial(terminal)
	type snapshotFrame struct {
		Type, Data, AttachmentID       string
		Generation, Offset, Cols, Rows int
		Incomplete                     bool
		Tail                           []struct {
			Data       string
			Cols, Rows int
		}
	}
	var initial snapshotFrame
	must(t, wsjson.Read(ctx, ws, &initial))
	if initial.Type != "snapshot" {
		t.Fatal("missing snapshot")
	}
	status := dial("/status?sessionId=" + id)
	var sample struct {
		Type   string
		Sample struct{ OSName string }
	}
	must(t, wsjson.Read(ctx, status, &sample))
	if sample.Type != "sample" || sample.Sample.OSName != "Fixture Linux" {
		t.Fatalf("unexpected status: %+v", sample)
	}
	var list struct {
		Items []struct{ ID, AttachmentID string }
	}
	c.call(t, "GET", sessions, "", 200, &list)
	if len(list.Items) != 1 || list.Items[0].ID != id || list.Items[0].AttachmentID == "" {
		t.Fatal("session attachment missing")
	}
	attachment := list.Items[0].AttachmentID
	var marked struct{ OutputLogID string }
	c.call(t, "PATCH", base+"/mark", encode(t, map[string]any{"attachmentId": attachment, "marked": true}), 200, &marked)
	if marked.OutputLogID == "" {
		t.Fatal("log missing")
	}

	// Wait for the entire UTF-8 stream to be echoed and recover all captured
	// bytes before suspending, regardless of how the transport split them.
	chunk := strings.Repeat("世界", 3000)
	for range 2 {
		must(t, wsjson.Write(ctx, ws, map[string]any{"type": "input", "data": chunk, "generation": initial.Generation}))
	}
	want := "fixture$ " + chunk + chunk
	got := []byte(initial.Data)
	for len(got) < len(want) {
		kind, data, err := ws.Read(ctx)
		must(t, err)
		if kind != websocket.MessageBinary {
			t.Fatal("expected terminal output")
		}
		got = append(got, data...)
	}
	if string(got) != want {
		t.Fatal("terminal echo changed")
	}
	ticket := encode(t, map[string]string{"attachmentId": attachment})
	var suspended struct{ State string }
	c.call(t, "POST", base+"/suspend", ticket, 200, &suspended)
	if suspended.State != "suspended" {
		t.Fatal("session not suspended")
	}
	type historyPage struct {
		Data   string
		Before *int64
	}
	var newest historyPage
	query := "?logId=" + marked.OutputLogID
	c.call(t, "GET", base+"/history"+query, "", 200, &newest)
	history := newest.Data
	for newest.Before != nil {
		before := *newest.Before
		newest = historyPage{}
		c.call(t, "GET", base+"/history"+query+"&before="+strconv.FormatInt(before, 10), "", 200, &newest)
		if newest.Before != nil && *newest.Before >= before {
			t.Fatal("history cursor did not advance")
		}
		history = newest.Data + history
	}
	if history != want {
		t.Fatal("history pages lost or duplicated output")
	}
	var raw string
	c.call(t, "GET", base+"/history/export"+query, "", 200, &raw)
	if raw != want {
		t.Fatal("export changed the output")
	}
	resumed := dial(terminal + "&resume=1")
	var restored snapshotFrame
	must(t, wsjson.Read(ctx, resumed, &restored))
	if restored.Type != "snapshot" || restored.Data != want {
		t.Fatal("resume snapshot changed the output")
	}
	// A late release by the previous attachment must leave the new one intact.
	c.call(t, "POST", base+"/release", ticket, 409, nil)
	if restored.AttachmentID == "" || restored.AttachmentID == attachment || restored.Offset != len(want) {
		t.Fatal("unexpected replay owner or byte position")
	}
	// Transfer the rendered screen, then change grids and append live bytes.
	// A checkpoint never enters SSH input or the retained log.
	screen := "\x1b[H" + want
	must(t, wsjson.Write(ctx, resumed, map[string]any{
		"type": "checkpoint", "attachmentId": restored.AttachmentID, "generation": restored.Generation,
		"offset": restored.Offset, "cols": restored.Cols, "rows": restored.Rows, "data": screen,
	}))
	must(t, wsjson.Write(ctx, resumed, map[string]any{"type": "resize", "cols": 55, "rows": 18, "generation": restored.Generation}))
	const delta = "新设备"
	must(t, wsjson.Write(ctx, resumed, map[string]any{"type": "input", "generation": restored.Generation, "data": delta}))
	var echoed []byte
	for len(echoed) < len(delta) {
		kind, data, err := resumed.Read(ctx)
		must(t, err)
		if kind != websocket.MessageBinary {
			t.Fatal("unexpected control message while waiting for live bytes")
		}
		echoed = append(echoed, data...)
	}
	if string(echoed) != delta {
		t.Fatal("checkpoint leaked into shell input")
	}
	ticket = encode(t, map[string]string{"attachmentId": restored.AttachmentID})
	c.call(t, "POST", base+"/suspend", ticket, 200, &suspended)
	next := dial(terminal + "&resume=1")
	var device snapshotFrame
	must(t, wsjson.Read(ctx, next, &device))
	if device.Type != "snapshot" || device.AttachmentID == restored.AttachmentID || device.Data != screen ||
		device.Incomplete || device.Offset != len(want)+len(delta) || len(device.Tail) != 2 ||
		device.Tail[0].Data != "" || device.Tail[0].Cols != restored.Cols || device.Tail[0].Rows != restored.Rows ||
		device.Tail[1].Data != delta || device.Tail[1].Cols != 55 || device.Tail[1].Rows != 18 {
		t.Fatal("resumed screen and incremental grid do not match")
	}
	c.call(t, "GET", base+"/history/export"+query, "", 200, &raw)
	if raw != want+delta {
		t.Fatal("checkpoint replaced or duplicated retained history")
	}
	c.call(t, "DELETE", base, "", 204, nil)
	f.expectEvent(t, "released")
}
