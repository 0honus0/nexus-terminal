package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/0honus0/nexus-terminal/backend/internal/plugin/catalog"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

const (
	connectionsPath = "/api/plugins/%40nexus-terminal%2Fconnections"
	credentialsPath = "/api/plugins/%40nexus-terminal%2Fcredentials/credentials"
	workspacePath   = "/api/plugins/%40nexus-terminal%2Fworkspace"
)

// All host keys, account data and SSH transports exist only for this fixture.
// The SSH server only echoes test bytes; it never starts a command or shell.
type localConnection struct {
	dir, password, pin, credentialID, id string
	profile                              map[string]any
	host                                 hostProcess
	owner                                device
	events                               chan string
	listings                             atomic.Int64
}

func (f *localConnection) start(t *testing.T, plugins ...string) {
	t.Helper()
	repo := packageRepository(t)
	f.dir = t.TempDir()
	f.host.start(t, f.dir)
	f.owner.connect(t, &f.host, true)
	var source catalog.Repository
	f.owner.call(t, "POST", marketBase+"/repositories", encode(t, map[string]string{"url": repo}), 201, &source)
	for _, plugin := range plugins {
		installPackage(t, &f.owner, source.ID, plugin)
	}

	peerPath := filepath.Join(t.TempDir(), "peer")
	build := exec.CommandContext(t.Context(), "go", "build", "-mod=readonly", "-buildvcs=false", "-o", peerPath, "./server")
	build.Dir = filepath.Join("testdata", "ssh")
	if log, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building test peer: %v %s", err, log)
	}
	peer := exec.CommandContext(t.Context(), peerPath)
	peer.Env = append(os.Environ(), "NEXUS_TEST_EVENTS=1")
	stdout, err := peer.StdoutPipe()
	must(t, err)
	must(t, peer.Start())
	t.Cleanup(func() { _ = peer.Process.Kill(); _ = peer.Wait() })
	decoder := json.NewDecoder(stdout)
	var config struct {
		Host, Username, Password, Fingerprint string
		Port                                  int
	}
	must(t, decoder.Decode(&config))
	if config.Host != "127.0.0.1" || config.Password == "" || config.Fingerprint == "" {
		t.Fatal("unexpected local test peer")
	}
	f.password, f.pin = config.Password, config.Fingerprint
	f.events = make(chan string, 16)
	go func() {
		defer close(f.events)
		for {
			var message struct{ Event string }
			if decoder.Decode(&message) != nil {
				return
			}
			if message.Event == "listed" {
				f.listings.Add(1)
				continue
			}
			select {
			case f.events <- message.Event:
			case <-t.Context().Done():
				return
			}
		}
	}()
	var credential map[string]any
	f.owner.call(t, "POST", credentialsPath, encode(t, map[string]any{"credential": map[string]string{
		"name": "Loopback", "type": "password", "username": config.Username, "password": f.password,
	}}), 201, &credential)
	f.credentialID, _ = credential["id"].(string)
	if f.credentialID == "" || credential["name"] != "Loopback" || credential["type"] != "password" || credential["username"] != config.Username ||
		credential["hasPassphrase"] != false || credential["createdAt"] == nil || credential["updatedAt"] == nil || strings.Contains(encode(t, credential), f.password) {
		t.Fatal("invalid credential metadata")
	}
	for key := range credential {
		switch key {
		case "id", "name", "type", "username", "hasPassphrase", "createdAt", "updatedAt":
		default:
			t.Fatal("unexpected field in credential metadata")
		}
	}
	f.profile = map[string]any{"name": "Loopback", "type": "ssh", "host": "127.0.0.1", "port": config.Port, "tags": []string{"QA", "ｑａ"}, "credentialId": f.credentialID}
	var saved struct {
		ID   string
		Tags []string
	}
	f.owner.call(t, "POST", connectionsPath+"/connections", encode(t, map[string]any{"connection": f.profile}), 201, &saved)
	if saved.ID == "" || len(saved.Tags) != 1 {
		t.Fatal("invalid connection metadata")
	}
	f.id = saved.ID
}

func (f *localConnection) expectEvent(t *testing.T, want string) {
	t.Helper()
	select {
	case event := <-f.events:
		if event != want {
			t.Fatalf("got event %q want %q", event, want)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("missing SSH event %q", want)
	}
}

func TestNativeConnections(t *testing.T) {
	var f localConnection
	f.start(t, "@nexus-terminal/workspace")
	c := &f.owner
	var problem struct{ Code string }
	c.call(t, "DELETE", credentialsPath+"/"+f.credentialID, "", 409, &problem)
	if problem.Code != "CREDENTIALS_IN_USE" {
		t.Fatal("missing credential reference")
	}
	input := map[string]any{"connectionId": f.id}
	var challenge struct {
		Result struct {
			State, Fingerprint string
		}
	}
	c.call(t, "POST", workspacePath+"/sessions/test", encode(t, input), 200, &challenge)
	if challenge.Result.State != "confirm-host" || challenge.Result.Fingerprint != f.pin || len(f.events) != 0 {
		t.Fatal("host verification did not precede authentication")
	}
	f.host.crash(t)
	for _, file := range []string{"host.sqlite", "host.sqlite-wal"} {
		data, err := os.ReadFile(filepath.Join(f.dir, file))
		if err != nil && file == "host.sqlite-wal" && os.IsNotExist(err) {
			continue
		}
		must(t, err)
		if bytes.Contains(data, []byte(f.password)) {
			t.Fatal("credential stored as plaintext")
		}
	}
	f.host.start(t, f.dir)
	c.connect(t, &f.host, false)
	input["hostKeyFingerprint"] = f.pin
	var response struct{ Result struct{ State string } }
	c.call(t, "POST", workspacePath+"/sessions/test", encode(t, input), 200, &response)
	if response.Result.State != "tested" {
		t.Fatal("saved credentials did not survive restart")
	}
	f.expectEvent(t, "authenticated")
	f.expectEvent(t, "released")
	var list struct{ Items []struct{ ID string } }
	c.call(t, "GET", workspacePath+"/sessions", "", 200, &list)
	if len(list.Items) != 0 {
		t.Fatal("test created a session")
	}
	input["rememberTarget"] = true
	c.call(t, "POST", workspacePath+"/sessions/test", encode(t, input), 200, &response)
	f.expectEvent(t, "authenticated")
	f.expectEvent(t, "released")
	c.call(t, "POST", workspacePath+"/sessions/test", encode(t, map[string]string{"connectionId": f.id}), 200, &response)
	if response.Result.State != "tested" {
		t.Fatal("saved trust was not reused")
	}
	f.expectEvent(t, "authenticated")
	f.expectEvent(t, "released")
	c.call(t, "PATCH", credentialsPath+"/"+f.credentialID, encode(t, map[string]any{"patch": map[string]string{"type": "privateKey", "privateKey": "opaque fixture", "passphrase": "unused"}}), 200, nil)
	c.call(t, "POST", workspacePath+"/sessions/test", encode(t, input), 502, &problem)
	if problem.Code != "SSH_PRIVATE_KEY_REQUIRED" {
		t.Fatal("expected a private key error only at SSH login", problem.Code)
	}
	c.call(t, "DELETE", connectionsPath+"/connections/"+f.id, "", 204, nil)
	c.call(t, "DELETE", credentialsPath+"/"+f.credentialID, "", 204, nil)
}

func TestNativeWorkspaceConnection(t *testing.T) {
	var f localConnection
	f.start(t, "@nexus-terminal/workspace")
	c := &f.owner
	const endpoint = workspacePath + "/sessions"
	input := map[string]string{"connectionId": f.id}
	var challenge struct {
		Result struct{ State, Fingerprint string }
	}
	c.call(t, "POST", endpoint, encode(t, input), 200, &challenge)
	if challenge.Result.State != "confirm-host" || challenge.Result.Fingerprint != f.pin || len(f.events) != 0 {
		t.Fatal("missing workspace trust challenge")
	}
	input["hostKeyFingerprint"] = f.pin
	var opened struct {
		Result struct {
			State   string
			Session struct{ ID string }
		}
	}
	c.call(t, "POST", endpoint, encode(t, input), 200, &opened)
	id := opened.Result.Session.ID
	if opened.Result.State != "created" || id == "" {
		t.Fatal("workspace session not created")
	}
	var list struct{ Items []struct{ ID string } }
	c.call(t, "GET", endpoint, "", 200, &list)
	if len(list.Items) != 1 || list.Items[0].ID != id {
		t.Fatal("session missing from list")
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	origin, err := url.Parse(f.host.origin)
	must(t, err)
	req := http.Request{Header: http.Header{"Origin": {f.host.origin}}}
	for _, cookie := range c.http.Jar.Cookies(origin) {
		req.AddCookie(cookie)
	}
	ws, _, err := websocket.Dial(ctx, "ws://"+origin.Host+workspacePath+"/terminal?sessionId="+id, &websocket.DialOptions{HTTPHeader: req.Header})
	must(t, err)
	defer ws.CloseNow()
	var initial struct {
		Type       string
		Generation int
		Data       string
	}
	must(t, wsjson.Read(ctx, ws, &initial))
	if initial.Type != "snapshot" {
		t.Fatal("missing initial terminal state")
	}
	// Hold a second connection before its SSH banner. The original
	// terminal must still accept input and return output during this wait.
	slow, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	must(t, err)
	defer slow.Close()
	f.profile["port"] = slow.Addr().(*net.TCPAddr).Port
	f.profile["name"] = "Delayed"
	var other struct{ ID string }
	c.call(t, "POST", connectionsPath+"/connections", encode(t, map[string]any{"connection": f.profile}), 201, &other)
	delayed, abort := context.WithCancel(ctx)
	defer abort()
	wait := make(chan error, 1)
	payload := encode(t, map[string]string{"connectionId": other.ID})
	go func() { wait <- c.request(delayed, "POST", endpoint, payload, 200, nil) }()
	must(t, slow.SetDeadline(time.Now().Add(4*time.Second)))
	peer, err := slow.Accept()
	must(t, err)
	defer peer.Close()
	// A different connection can be written before the handshake returns.
	// Use the original deadline rather than hiding serialization with a retry.
	extra := map[string]any{"name": "Independent", "type": "ssh", "host": "127.0.0.1", "port": 22}
	must(t, c.request(ctx, "POST", connectionsPath+"/connections", encode(t, map[string]any{"connection": extra}), 201, nil))
	const text = "你好，Nexus"
	must(t, wsjson.Write(ctx, ws, map[string]any{"type": "input", "generation": initial.Generation, "data": text}))
	got := []byte(initial.Data)
	const expected = "fixture$ " + text
	for len(got) < len(expected) {
		kind, data, err := ws.Read(ctx)
		must(t, err)
		if kind != websocket.MessageBinary {
			t.Fatal("expected terminal bytes")
		}
		got = append(got, data...)
	}
	if string(got) != expected {
		t.Fatal("terminal echo changed")
	}
	abort()
	if err := <-wait; err == nil {
		t.Fatal("stalled handshake unexpectedly completed")
	}
	must(t, peer.SetReadDeadline(time.Now().Add(3*time.Second)))
	_, err = io.Copy(io.Discard, peer)
	must(t, err)
	c.call(t, "DELETE", endpoint+"/"+id, "", 204, nil)
	f.expectEvent(t, "authenticated")
	f.expectEvent(t, "released")
	c.call(t, "GET", endpoint, "", 200, &list)
	if len(list.Items) != 0 {
		t.Fatal("session not released")
	}
}

// Hold a connection test before its server banner. A completed catalog write and a
// real disable/reset must both be independent of the outstanding request.
func TestNativeConnectionHandshakeLifecycle(t *testing.T) {
	var f localConnection
	f.start(t, "@nexus-terminal/workspace")
	c := &f.owner
	slow, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	must(t, err)
	defer slow.Close()
	draft := map[string]any{"name": "Pending", "type": "ssh", "host": "127.0.0.1", "port": slow.Addr().(*net.TCPAddr).Port, "credentialId": f.credentialID}
	var pending struct{ ID string }
	c.call(t, "POST", connectionsPath+"/connections", encode(t, map[string]any{"connection": draft}), 201, &pending)
	input := encode(t, map[string]any{"connectionId": pending.ID})
	done := make(chan error, 1)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	go func() { done <- c.request(ctx, "POST", workspacePath+"/sessions/test", input, 200, nil) }()
	must(t, slow.SetDeadline(time.Now().Add(4*time.Second)))
	peer, err := slow.Accept()
	must(t, err)
	defer peer.Close()
	f.profile["name"] = "Saved during test"
	path := connectionsPath + "/connections/" + f.id
	must(t, c.request(ctx, "PUT", path, encode(t, map[string]any{"connection": f.profile}), 200, nil))
	select {
	case <-done:
		t.Fatal("test exited before disable")
	default:
	}
	const record = manager + "/plugins/%40nexus-terminal%2Fssh-tools"
	var impact struct{ Revision string }
	c.call(t, "GET", record+"/runtime-impact", "", 200, &impact)
	nativeOperation(t, c, "PATCH", record, map[string]any{"enabled": false, "impactRevision": impact.Revision}, "")
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("disabled test completed")
		}
	case <-ctx.Done():
		t.Fatal("disable did not retire the test")
	}
	must(t, peer.SetReadDeadline(time.Now().Add(3*time.Second)))
	_, err = io.Copy(io.Discard, peer)
	must(t, err)
	nativeOperation(t, c, "PATCH", record, map[string]bool{"enabled": true}, "")
	var got struct{ Name string }
	c.call(t, "GET", path, "", 200, &got)
	if got.Name != f.profile["name"] {
		t.Fatal("catalog edit lost across disable")
	}
}
