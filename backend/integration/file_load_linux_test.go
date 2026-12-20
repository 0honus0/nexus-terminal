package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// Report the isolated host, excluding the peer, the HTTP clients and this
// driver. Clock ticks are Linux process user+system time, not wall time.
func (h *hostProcess) sampleLoad(t *testing.T, phase string) int64 {
	t.Helper()
	base := fmt.Sprintf("/proc/%d/", h.cmd.Process.Pid)
	status, err := os.ReadFile(base + "status")
	must(t, err)
	var rss, peak int64
	for _, line := range strings.Split(string(status), "\n") {
		switch {
		case strings.HasPrefix(line, "VmRSS:"):
			_, err = fmt.Sscanf(line, "VmRSS: %d kB", &rss)
			must(t, err)
		case strings.HasPrefix(line, "VmHWM:"):
			_, err = fmt.Sscanf(line, "VmHWM: %d kB", &peak)
			must(t, err)
		}
	}
	fds, err := os.ReadDir(base + "fd")
	must(t, err)
	stat, err := os.ReadFile(base + "stat")
	must(t, err)
	fields := strings.Fields(string(stat[bytes.LastIndexByte(stat, ')')+1:]))
	user, err := strconv.ParseInt(fields[11], 10, 64)
	must(t, err)
	system, err := strconv.ParseInt(fields[12], 10, 64)
	must(t, err)
	t.Logf("%s rss_KiB=%d peak_KiB=%d fds=%d cpu_ticks=%d", phase, rss, peak, len(fds), user+system)
	return user + system
}

// NEXUS_TEST_FILE_LOAD=2m extends the ordinary regression to a timed run.
// The terminal and its pinned panel share an endpoint, with separate SSH
// transports so closing or reconnecting the panel leaves the terminal alive.
func TestNativeFileLoad(t *testing.T) {
	var duration time.Duration
	if value := os.Getenv("NEXUS_TEST_FILE_LOAD"); value != "" {
		var err error
		duration, err = time.ParseDuration(value)
		must(t, err)
		if duration <= 0 || duration > time.Hour {
			t.Fatal("expected a duration up to 1h")
		}
	}
	t.Setenv("NEXUS_TEST_FILE_PEER", "1")
	var f localConnection
	f.host.lifetime = duration + 3*time.Minute
	f.start(t, "@nexus-terminal/workspace", fileManagerID)
	c, h := &f.owner, &f.host
	ctx, cancel := context.WithTimeout(t.Context(), f.host.lifetime)
	defer cancel()
	h.sampleLoad(t, "installed")
	var created struct {
		Result struct {
			Session struct {
				ID       string
				Endpoint json.RawMessage
			}
		}
	}
	c.call(t, "POST", workspacePath+"/sessions", encode(t, map[string]string{"connectionId": f.id, "hostKeyFingerprint": f.pin}), 200, &created)
	f.expectEvent(t, "authenticated")
	session := created.Result.Session
	if session.ID == "" || len(session.Endpoint) == 0 {
		t.Fatal("missing terminal endpoint")
	}
	origin, err := url.Parse(h.origin)
	must(t, err)
	header := http.Request{Header: http.Header{"Origin": {h.origin}}}
	for _, cookie := range c.http.Jar.Cookies(origin) {
		header.AddCookie(cookie)
	}
	term, _, err := websocket.Dial(ctx, "ws://"+origin.Host+workspacePath+"/terminal?sessionId="+session.ID, &websocket.DialOptions{HTTPHeader: header.Header})
	must(t, err)
	defer term.CloseNow()
	var initial struct {
		Type, Data string
		Generation int
	}
	must(t, wsjson.Read(ctx, term, &initial))
	if initial.Type != "snapshot" {
		t.Fatal("missing terminal snapshot")
	}
	// Keep servicing transport pings while an upload is paced or blocked.
	// The reader exits on socket shutdown even if the test aborts.
	type frame struct {
		kind websocket.MessageType
		data []byte
		err  error
	}
	output := make(chan frame)
	go func() {
		defer close(output)
		for {
			kind, data, err := term.Read(ctx)
			select {
			case output <- frame{kind, data, err}:
			case <-ctx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()
	echo := func(value string) {
		t.Helper()
		must(t, wsjson.Write(ctx, term, map[string]any{"type": "input", "data": value, "generation": initial.Generation}))
		got := initial.Data
		initial.Data = ""
		for !strings.HasSuffix(got, value) {
			msg := <-output
			must(t, msg.err)
			if msg.kind != websocket.MessageBinary {
				t.Fatal("terminal stopped during file I/O")
			}
			got += string(msg.data)
		}
	}
	echo("ready")
	var opened struct {
		Result struct {
			Session struct{ ID string }
		}
	}
	c.call(t, "POST", fileManagerPath+"/terminal-sessions", encode(t, map[string]any{"connectionId": f.id, "endpoint": session.Endpoint}), 200, &opened)
	id := opened.Result.Session.ID
	if id == "" {
		t.Fatal("missing pinned session")
	}
	f.expectEvent(t, "authenticated")
	route := "/file-session?sessionId=" + id
	attach := func(replaces string) (*websocket.Conn, string) {
		t.Helper()
		path := route
		if replaces != "" {
			path += "&replaces=" + url.QueryEscape(replaces)
		}
		ws := transferSocket(t, ctx, c, path)
		attachment := readAttachment(t, ctx, ws)
		if attachment == replaces {
			t.Fatal("attachment ID did not rotate")
		}
		return ws, attachment
	}
	panel, attachment := attach("")
	panel.CloseRead(ctx)
	base := fileManagerPath + "/sessions/" + id
	var other device
	other.connect(t, h, false)
	other.call(t, "GET", base+"/directory?path=/", "", 404, nil)
	h.sampleLoad(t, "attached")
	readBulkDirectory(t, c, base, &f)
	testParallelUpload(t, ctx, c, base)

	// Cancel midway through a bounded upload. The unfinished destination
	// must never be published, and the same session must remain usable.
	file := h.origin + base + "/file?path=/"
	cancelUpload(t, ctx, c, file+"unfinished")
	c.call(t, "HEAD", base+"/file?path=/unfinished", "", 404, nil)
	history := func(label string) int {
		t.Helper()
		start := time.Now()
		ws := transferSocket(t, ctx, c, "/transfers")
		ws.SetReadLimit(4 << 20)
		defer ws.CloseNow()
		var total, size int
		for {
			_, raw, err := ws.Read(ctx)
			must(t, err)
			var page struct {
				Type  string
				Tasks []json.RawMessage
				More  bool
			}
			must(t, json.Unmarshal(raw, &page))
			if page.Type != "snapshot" {
				t.Fatal("missing history snapshot")
			}
			size += len(raw)
			total += len(page.Tasks)
			if !page.More {
				break
			}
		}
		t.Logf("%s history_tasks=%d snapshot_bytes=%d elapsed=%v", label, total, size, time.Since(start))
		if duration > 0 {
			before := h.sampleLoad(t, label)
			began := time.Now()
			// A timed observation of an idle observer, never a sequencing barrier.
			select {
			case <-time.After(3 * time.Second):
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			t.Logf("%s idle_ticks=%d elapsed=%v", label, h.sampleLoad(t, label)-before, time.Since(began))
		}
		return total
	}
	const historyPath = fileManagerPath + "/transfers/history"
	c.call(t, "DELETE", historyPath, "", 204, nil)
	if history("before") != 0 {
		t.Fatal("history not empty")
	}
	data := bytes.Repeat([]byte{0, 1, 255, 128}, 1<<20)
	transfer := func(method, path string) error {
		req, err := http.NewRequestWithContext(ctx, method, file+path, nil)
		if err != nil {
			return err
		}
		req.Header.Set("Origin", h.origin)
		want := 200
		if method == "PUT" {
			req.Header.Set("Content-Type", "application/octet-stream")
			req.Body = io.NopCloser(bytes.NewReader(data))
			req.ContentLength = int64(len(data))
			want = 204
		}
		res, err := c.http.Do(req)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode != want {
			return fmt.Errorf("%s %s status %d", method, path, res.StatusCode)
		}
		got, err := io.ReadAll(res.Body)
		if err == nil && method == "GET" && !bytes.Equal(got, data) {
			return errors.New("corrupt transfer")
		}
		return err
	}
	must(t, transfer("PUT", "source"))
	start := time.Now()
	rounds := 0
	var slowest time.Duration
	for {
		rounds++
		var group sync.WaitGroup
		for method, path := range map[string]string{"PUT": "target&overwrite=true", "GET": "source&download=true"} {
			group.Go(func() {
				if err := transfer(method, path); err != nil {
					t.Error(err)
				}
			})
		}
		began := time.Now()
		echo(fmt.Sprintf("sample-%d.", rounds))
		slowest = max(slowest, time.Since(began))
		group.Wait()
		if t.Failed() {
			return
		}
		if time.Since(start) >= duration {
			break
		}
	}
	elapsed := time.Since(start)
	t.Logf("parallel_pairs=%d transferred_MiB=%d elapsed=%v MiB_per_second=%.2f max_echo=%v", rounds, rounds*8, elapsed, float64(rounds*8)/elapsed.Seconds(), slowest)
	h.sampleLoad(t, "transferred")
	must(t, transfer("GET", "target"))
	if n := history("after"); n != 2*rounds+1 {
		t.Fatalf("history count %d want %d", n, 2*rounds+1)
	}
	c.call(t, "DELETE", historyPath, "", 204, nil)
	// An opt-in timed run also checks a single transfer that outlives
	// the host's 90 second absolute request deadline.
	if duration >= 90*time.Second {
		pacedUpload(t, ctx, c, file+"paced", data, echo)
		must(t, transfer("GET", "paced"))
	}
	// Non-normal disconnection retains the session for reattachment.
	must(t, panel.Close(websocket.StatusGoingAway, ""))
	// The browser refreshes the live session list before reattaching.
	// A WebSocket close receipt alone does not acknowledge plugin cleanup.
	var live struct{ Items []struct{ ID string } }
	c.call(t, "GET", fileManagerPath+"/sessions", "", 200, &live)
	if len(live.Items) != 1 || live.Items[0].ID != id {
		t.Fatal("panel disconnect lost the resumable file session")
	}
	panel, attachment = attach(attachment)
	rejected := func(path string) {
		t.Helper()
		readCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		ws := transferSocket(t, readCtx, c, path)
		if _, _, err := ws.Read(readCtx); websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
			t.Fatalf("expected a rejected attachment, got %v", err)
		}
	}
	rejected(route)
	// Force overlap on every round. The old socket's normal close must
	// never release a session that has already acknowledged its successor.
	var replaced string
	for range 32 {
		previous := panel
		replaced = attachment
		panel, attachment = attach(replaced)
		// A stale poll can already have closed the old socket with 1008.
		if err := previous.Close(websocket.StatusNormalClosure, ""); websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
			must(t, err)
		}
	}
	rejected(route + "&replaces=" + url.QueryEscape(replaced))
	must(t, transfer("GET", "target"))
	must(t, panel.Close(websocket.StatusNormalClosure, ""))
	f.expectEvent(t, "released")
	c.call(t, "GET", base+"/directory?path=/", "", 404, nil)
	echo("still-active")
	c.call(t, "DELETE", workspacePath+"/sessions/"+session.ID, "", 204, nil)
	f.expectEvent(t, "released")
	h.sampleLoad(t, "released")
}

func readBulkDirectory(t *testing.T, c *device, base string, f *localConnection) {
	t.Helper()
	began := time.Now()
	before := f.listings.Load()
	pages, total := 0, 0
	cursor := ""
	for {
		var reply struct {
			Entries   []struct{ Name string }
			Truncated bool
			Cursor    string
		}
		query := url.Values{"path": {"/bulk"}, "offset": {strconv.Itoa(total)}}
		if cursor != "" {
			query.Set("cursor", cursor)
		}
		c.call(t, "GET", base+"/directory?"+query.Encode(), "", 200, &reply)
		if reply.Truncated != (reply.Cursor != "") || reply.Truncated && cursor != "" && reply.Cursor != cursor {
			t.Fatal("invalid directory cursor")
		}
		cursor = reply.Cursor
		pages++
		if len(reply.Entries) == 0 {
			t.Fatal("pagination stalled")
		}
		for _, e := range reply.Entries {
			if e.Name != fmt.Sprintf("d%04d", total) {
				t.Fatalf("entry %d got %q", total, e.Name)
			}
			total++
		}
		if !reply.Truncated {
			break
		}
	}
	enumerations := f.listings.Load() - before
	if total != 4100 || pages != 5 || enumerations != 1 {
		t.Fatalf("received %d entries in %d pages with %d remote enumerations", total, pages, enumerations)
	}
	t.Logf("directory_entries=%d pages=%d remote_enumerations=%d elapsed=%v", total, pages, enumerations, time.Since(began))
}

func cancelUpload(t *testing.T, ctx context.Context, c *device, path string) {
	t.Helper()
	const task = "12121212-1234-4321-8234-121212121212"
	observed, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	monitor := transferSocket(t, observed, c, "/transfers")
	defer monitor.CloseNow()
	path += "&taskId=" + task
	ctx, abort := context.WithCancel(ctx)
	defer abort()
	reader, writer := io.Pipe()
	defer writer.Close()
	req, err := http.NewRequestWithContext(ctx, "PUT", path, reader)
	must(t, err)
	req.Header.Set("Origin", c.host.origin)
	req.Header.Set("Content-Type", "application/octet-stream")
	req.ContentLength = 2 << 20
	done := make(chan error, 1)
	go func() {
		res, err := c.http.Do(req)
		if res != nil {
			res.Body.Close()
		}
		done <- err
	}()
	_, err = writer.Write(make([]byte, 512<<10))
	must(t, err)
	// The HTTP client can finish before native cancellation drains.
	// Observe admission and the terminal state on the independent socket.
	for active := false; !active; {
		var event struct{ Tasks []transferResult }
		must(t, wsjson.Read(observed, monitor, &event))
		for _, job := range event.Tasks {
			if job.ID == task {
				active = true
			}
		}
	}
	abort()
	writer.CloseWithError(context.Canceled)
	// The HTTP transport can return the canceled context or report
	// the connection it closed while aborting the in-flight request.
	if err := <-done; !errors.Is(err, context.Canceled) && !errors.Is(err, net.ErrClosed) {
		t.Fatalf("upload cancellation: %v", err)
	}
	if job := waitTransfer(t, observed, monitor, task); job.State != "failed" && job.State != "canceled" {
		t.Fatal(job)
	}

}

// Pace the source itself. No timeout or delay is used to infer successful
// delivery. The caller verifies the entire uploaded file byte for byte.
func pacedUpload(t *testing.T, ctx context.Context, c *device, path string, data []byte, echo func(string)) {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	reader, writer := io.Pipe()
	defer writer.Close()
	req, err := http.NewRequestWithContext(ctx, "PUT", path, reader)
	must(t, err)
	req.Header.Set("Origin", c.host.origin)
	req.Header.Set("Content-Type", "application/octet-stream")
	req.ContentLength = int64(len(data))
	done := make(chan error, 1)
	go func() {
		client := http.Client{Jar: c.http.Jar, Transport: c.http.Transport}
		res, err := client.Do(req)
		if res != nil {
			res.Body.Close()
			if res.StatusCode != 204 {
				err = fmt.Errorf("paced upload status %d", res.StatusCode)
			}
		}
		done <- err
	}()
	start := time.Now()
	const chunk = 256 << 10
	for offset := 0; offset < len(data); offset += chunk {
		_, err := writer.Write(data[offset : offset+chunk])
		must(t, err)
		if offset+chunk < len(data) {
			select {
			case <-time.After(6200 * time.Millisecond):
				echo(fmt.Sprintf("paced-%d.", offset))
			case err := <-done:
				t.Fatalf("upload ended early: %v", err)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
		}
	}
	writer.Close()
	must(t, <-done)
	t.Logf("paced_upload_bytes=%d elapsed=%v", len(data), time.Since(start))
}

// Exercise the public HTTP contract against the local SSH peer, including
// concurrent out-of-order writes and a ranged read crossing a part boundary.
func testParallelUpload(t *testing.T, ctx context.Context, c *device, base string) {
	t.Helper()
	const task = "20000000-1111-4222-8333-444444444444"
	const part = 512 << 10
	parts := [][]byte{bytes.Repeat([]byte{1}, part), bytes.Repeat([]byte{2}, part), []byte("tail")}
	uploads := base + "/uploads"
	start := uploads + "?path=/parts&taskId=" + task + "&batchId=" + task + "&conflict=prompt&partSize=524288&size=1048580"
	c.call(t, "POST", start, "", 204, nil)
	path := uploads + "/" + task
	c.call(t, "POST", path+"/complete", "", 400, nil)
	c.call(t, "HEAD", base+"/file?path=/parts", "", 404, nil)
	send := func(method, path string, body []byte, want int) error {
		req, err := http.NewRequestWithContext(ctx, method, c.host.origin+path, bytes.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Origin", c.host.origin)
		req.Header.Set("Content-Type", "application/octet-stream")
		res, err := c.http.Do(req)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode != want {
			data, _ := io.ReadAll(io.LimitReader(res.Body, 512))
			return fmt.Errorf("%s: %d %s", path, res.StatusCode, data)
		}
		return nil
	}
	var group sync.WaitGroup
	for _, i := range []int{2, 0, 1} {
		group.Go(func() {
			if err := send("PUT", path+"/parts/"+strconv.Itoa(i), parts[i], 204); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	must(t, send("PUT", path+"/parts/2", parts[2], 204))
	must(t, send("PUT", path+"/parts/2", []byte("xxxx"), 409))
	c.call(t, "POST", path+"/complete", "", 204, nil)
	req, err := http.NewRequestWithContext(ctx, "GET", c.host.origin+base+"/file?path=/parts", nil)
	must(t, err)
	req.Header.Set("Range", "bytes=524286-524289")
	res, err := c.http.Do(req)
	must(t, err)
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	must(t, err)
	if res.StatusCode != 206 || res.Header.Get("Content-Range") != "bytes 524286-524289/1048580" || !bytes.Equal(data, []byte{1, 1, 2, 2}) {
		t.Fatal("invalid partial download", res.StatusCode, len(data))
	}
	var full string
	c.call(t, "GET", base+"/file?path=/parts", "", 200, &full)
	if full != string(bytes.Join(parts, nil)) {
		t.Fatal("out of order upload corrupted")
	}
}
