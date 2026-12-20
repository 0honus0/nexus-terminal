package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// Run as root on a Linux test machine with OpenSSH, rsync, GNU tar and
// coreutils, gzip, bzip2 and Info-ZIP installed. Export NEXUS_TEST_CATALOG
// pointing to a local package build. Fetch Go dependencies before isolation.
//
//	NEXUS_TEST_DIRECT=1 GOPROXY=off unshare --net --mount --propagation private sh -ec 'ip link set lo up; go test -count=1 -run ^TestNativeDirect ./backend/integration'
//
// The host and the disposable chroot peers share no user data.
const peerUID = 61001

type directPeer struct {
	root                          string
	Port                          int
	Password, Fingerprint, Public string
}

func buildDirectPeer(t *testing.T) string {
	t.Helper()
	if os.Getenv("NEXUS_TEST_DIRECT") != "1" {
		t.Skip("set NEXUS_TEST_DIRECT=1 inside a loopback-only Linux network namespace")
	}
	ifaces, err := net.Interfaces()
	must(t, err)
	if os.Geteuid() != 0 || len(ifaces) != 1 || ifaces[0].Flags&(net.FlagUp|net.FlagLoopback) != net.FlagUp|net.FlagLoopback {
		t.Fatal("requires private loopback and chroot permissions")
	}
	binary := filepath.Join(t.TempDir(), "peer")
	build := exec.CommandContext(t.Context(), "go", "build", "-mod=readonly", "-buildvcs=false", "-o", binary, "./direct")
	build.Dir = "testdata/ssh"
	build.Env = append(os.Environ(), "CGO_ENABLED=0", "GOPROXY=off")
	if log, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build test peer: %v %s", err, log)
	}
	return binary
}

func peerCopy(t *testing.T, src, dst string) {
	t.Helper()
	if _, err := os.Stat(dst); err == nil {
		return
	}
	data, err := os.ReadFile(src)
	must(t, err)
	must(t, os.MkdirAll(filepath.Dir(dst), 0755))
	must(t, os.WriteFile(dst, data, 0755))
}

func peerTool(t *testing.T, root, name string) {
	t.Helper()
	src := name
	if name == "rsync" && os.Getenv("NEXUS_TEST_RSYNC") != "" {
		src = os.Getenv("NEXUS_TEST_RSYNC")
	}
	src, err := exec.LookPath(src)
	must(t, err)
	dst := filepath.Join(root, "usr/bin", name)
	if name == "sh" {
		dst = filepath.Join(root, "bin/sh")
	}
	peerCopy(t, src, dst)
	deps := exec.CommandContext(t.Context(), "ldd", src)
	out, err := deps.CombinedOutput()
	if err != nil {
		t.Fatalf("expected system binary for %s: %v", name, err)
	}
	for line := range strings.SplitSeq(string(out), "\n") {
		if strings.Contains(line, "not found") {
			t.Fatalf("missing shared library for %s", name)
		}
		for _, field := range strings.Fields(line) {
			if filepath.IsAbs(field) {
				path := filepath.Join(root, "lib", filepath.Base(field))
				if !strings.Contains(line, "=>") {
					path = filepath.Join(root, field)
				}
				peerCopy(t, field, path)
			}
		}
	}
}

func mountPeerDevice(t *testing.T, root, name string) {
	t.Helper()
	device := filepath.Join(root, "dev", name)
	must(t, os.WriteFile(device, nil, 0600))
	must(t, syscall.Mount("/dev/"+name, device, "", syscall.MS_BIND, ""))
	t.Cleanup(func() {
		if err := syscall.Unmount(device, syscall.MNT_DETACH); err != nil {
			t.Error(err)
		}
	})
}

func launchDirectPeer(t *testing.T, binary, role, public string) *directPeer {
	t.Helper()
	root := t.TempDir()
	must(t, os.Chmod(root, 0755))
	for _, name := range []string{"etc", "dev", "fixture", "fixture/.ssh", "tmp"} {
		path := filepath.Join(root, name)
		must(t, os.MkdirAll(path, 0755))
		if name != "etc" && name != "dev" {
			must(t, os.Chown(path, peerUID, peerUID))
		}
	}
	must(t, os.Chmod(filepath.Join(root, "fixture/.ssh"), 0700))
	must(t, os.WriteFile(filepath.Join(root, "etc/passwd"), []byte("fixture:x:61001:61001::/fixture:/bin/sh\n"), 0644))
	must(t, os.WriteFile(filepath.Join(root, "etc/group"), []byte("fixture:x:61001:\n"), 0644))
	// OpenSSH reads an empty /dev/null as config. Use the real device in
	// the private mount namespace so redirected probe output stays discarded.
	mountPeerDevice(t, root, "null")
	peerCopy(t, binary, filepath.Join(root, "peer"))
	tools := []string{"sh", "rsync"}
	switch role {
	case "source":
		tools = append(tools, "ssh", "scp", "cp")
	case "target":
		tools = append(tools, "scp")
	case "archive":
		tools = []string{"sh", "tar", "gzip", "bzip2", "zip", "unzip", "mkdir", "cp", "rm", "stty", "dd"}
		peerCopy(t, "/usr/lib/locale/C.utf8/LC_CTYPE", filepath.Join(root, "usr/lib/locale/C.utf8/LC_CTYPE"))
		mountPeerDevice(t, root, "tty")
		pts := filepath.Join(root, "dev/pts")
		must(t, os.Mkdir(pts, 0755))
		must(t, syscall.Mount("devpts", pts, "devpts", syscall.MS_NOSUID|syscall.MS_NOEXEC, "newinstance,ptmxmode=0666,mode=0600"))
		t.Cleanup(func() {
			if err := syscall.Unmount(pts, syscall.MNT_DETACH); err != nil {
				t.Error(err)
			}
		})
		must(t, os.Symlink("pts/ptmx", filepath.Join(root, "dev/ptmx")))
	default:
		t.Fatal("unknown peer role")
	}
	for _, name := range tools {
		peerTool(t, root, name)
	}
	cmd := exec.CommandContext(t.Context(), "/peer")
	cmd.Dir = "/fixture"
	cmd.Env = []string{"NEXUS_ISOLATED_PEER=1", "ROLE=" + role, "SOURCE_PUBLIC=" + public, "PATH=/usr/bin:/bin", "HOME=/fixture"}
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Chroot: root, Credential: &syscall.Credential{Uid: peerUID, Gid: peerUID}, Pdeathsig: syscall.SIGKILL, Setpgid: true,
	}
	stdout, err := cmd.StdoutPipe()
	must(t, err)
	cmd.Stderr = os.Stderr
	must(t, cmd.Start())
	t.Cleanup(func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); _ = cmd.Wait() })
	p := &directPeer{root: root}
	must(t, json.NewDecoder(stdout).Decode(p))
	return p
}

func (p *directPeer) open(t *testing.T, c *device, name string) string {
	t.Helper()
	var credential, connection struct{ ID string }
	c.call(t, "POST", credentialsPath, encode(t, map[string]any{"credential": map[string]string{
		"name": name, "type": "password", "username": "fixture", "password": p.Password,
	}}), 201, &credential)
	c.call(t, "POST", connectionsPath+"/connections", encode(t, map[string]any{"connection": map[string]any{
		"name": name, "type": "ssh", "host": "127.0.0.1", "port": p.Port, "tags": []string{}, "credentialId": credential.ID,
	}}), 201, &connection)
	var opened struct {
		Result struct {
			State   string
			Session struct{ ID string }
		}
	}
	c.call(t, "POST", fileManagerPath+"/sessions", encode(t, map[string]string{
		"connectionId": connection.ID, "hostKeyFingerprint": p.Fingerprint,
	}), 200, &opened)
	if opened.Result.State != "opened" || opened.Result.Session.ID == "" {
		t.Fatalf("failed to open %s: %s", name, opened.Result.State)
	}
	return opened.Result.Session.ID
}

func transferSocket(t *testing.T, ctx context.Context, c *device, route string) *websocket.Conn {
	t.Helper()
	origin, err := url.Parse(c.host.origin)
	must(t, err)
	req := http.Request{Header: http.Header{"Origin": {c.host.origin}}}
	for _, cookie := range c.http.Jar.Cookies(origin) {
		req.AddCookie(cookie)
	}
	ws, _, err := websocket.Dial(ctx, "ws://"+origin.Host+fileManagerPath+route, &websocket.DialOptions{HTTPHeader: req.Header})
	must(t, err)
	t.Cleanup(func() { ws.CloseNow() })
	return ws
}

type transferResult struct {
	ID, State, Method string
	Bytes             int
	Fallback          bool
	Error             struct{ Code string }
}

func waitTransfer(t *testing.T, ctx context.Context, ws *websocket.Conn, id string) transferResult {
	t.Helper()
	for {
		var frame struct{ Tasks []transferResult }
		must(t, wsjson.Read(ctx, ws, &frame))
		for _, task := range frame.Tasks {
			if task.ID == id && (task.State == "completed" || task.State == "failed" || task.State == "unknown" || task.State == "canceled" || task.State == "skipped") {
				return task
			}
		}
	}
}

func startFileManager(t *testing.T) *device {
	t.Helper()
	repo := packageRepository(t)
	var host hostProcess
	host.start(t, t.TempDir())
	var owner device
	owner.connect(t, &host, true)
	var source struct{ ID string }
	owner.call(t, "POST", marketBase+"/repositories", encode(t, map[string]string{"url": repo}), 201, &source)
	installPackage(t, &owner, source.ID, fileManagerID)
	return &owner
}

// Compare the fixture's entire output tree. Staging names are private to the
// implementation and may change without changing what should be published.
func checkPeerOutput(t *testing.T, root string, expected []string) {
	t.Helper()
	allowed := map[string]bool{".": true}
	for _, name := range expected {
		if !filepath.IsLocal(name) {
			t.Fatalf("expected a relative fixture path, got %q", name)
		}
		for path := filepath.Clean(name); path != "."; path = filepath.Dir(path) {
			allowed[path] = true
		}
	}
	must(t, filepath.WalkDir(root, func(path string, _ os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if !allowed[name] {
			t.Errorf("unexpected output %q", name)
		}
		delete(allowed, name)
		return nil
	}))
	for name := range allowed {
		t.Errorf("missing expected fixture output %q", name)
	}
}

func TestNativeDirect(t *testing.T) {
	binary := buildDirectPeer(t)
	src := launchDirectPeer(t, binary, "source", "")
	dst := launchDirectPeer(t, binary, "target", src.Public)
	owner := startFileManager(t)
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	monitor := transferSocket(t, ctx, owner, "/transfers")
	from := src.open(t, owner, "source")
	to := dst.open(t, owner, "target")
	for _, id := range []string{from, to} {
		readAttachment(t, ctx, transferSocket(t, ctx, owner, "/file-session?sessionId="+id))
	}
	data := bytes.Repeat([]byte{0, 1, 2, 3, 255}, 120001)
	transfer := func(target, dir, name, method string, moving bool) transferResult {
		t.Helper()
		var task transferResult
		owner.call(t, "POST", fileManagerPath+"/sessions/"+target+"/files/transfer", encode(t, map[string]any{
			"sourceSessionId": from, "paths": []string{"/fixture/" + name}, "destination": dir, "method": method, "move": moving,
		}), 202, &task)
		return waitTransfer(t, ctx, monitor, task.ID)
	}

	const file = "plain ' 测试.bin"
	const tree = "tree ' 测试"
	const leaf = "nested/second.bin"
	root := filepath.Join(src.root, "fixture")
	must(t, os.MkdirAll(filepath.Join(root, tree, "nested"), 0755))
	must(t, os.WriteFile(filepath.Join(root, file), data, 0644))
	must(t, os.WriteFile(filepath.Join(root, tree, "first.bin"), data, 0644))
	must(t, os.WriteFile(filepath.Join(root, tree, leaf), []byte("second"), 0644))
	must(t, os.Symlink(leaf, filepath.Join(root, tree, "link")))
	for _, test := range []struct {
		peer                             *directPeer
		session, dir, name, method, tool string
	}{
		{src, from, "/tmp", file, "local", "cp"},
		{src, from, "/tmp", tree, "local", "cp"},
		{dst, to, "/fixture", tree, "rsync", "rsync"},
	} {
		result := transfer(test.session, test.dir, test.name, "auto", false)
		if result.State != "completed" || result.Method != test.method || result.Fallback {
			t.Fatalf("copy %q via %s: %+v", test.name, test.tool, result)
		}
		if test.method == "rsync" && result.Bytes < len(data) {
			t.Fatalf("missing directory progress from rsync: %+v", result)
		}
		marker := filepath.Join(test.peer.root, "fixture", "seen-"+test.tool)
		info, err := os.Stat(marker)
		must(t, err)
		if info.Size() != 1 {
			t.Fatalf("copy %q invoked %s %d times, want 1", test.name, test.tool, info.Size())
		}
		must(t, os.Remove(marker))
		out := filepath.Join(test.peer.root, test.dir, test.name)
		files := map[string][]byte{out: data}
		if test.name == tree {
			files = map[string][]byte{filepath.Join(out, "first.bin"): data, filepath.Join(out, leaf): []byte("second")}
			link, err := os.Readlink(filepath.Join(out, "link"))
			must(t, err)
			if link != leaf {
				t.Fatalf("%s copied link to %q, want %q", test.tool, link, leaf)
			}
		}
		for path, want := range files {
			got, err := os.ReadFile(path)
			must(t, err)
			if !bytes.Equal(got, want) {
				t.Fatalf("%s corrupted %s", test.tool, path)
			}
		}
	}

	// A move must verify all staged descendants, including the relative
	// link, before deleting anything on the source.
	for _, dir := range []string{tree, filepath.Join(tree, "nested")} {
		must(t, os.Chown(filepath.Join(root, dir), peerUID, peerUID))
	}
	moved := transfer(to, "/tmp", tree, "auto", true)
	if moved.State != "completed" || moved.Method != "rsync" || moved.Fallback {
		t.Fatalf("directory move: %+v", moved)
	}
	if _, err := os.Stat(filepath.Join(root, tree)); !os.IsNotExist(err) {
		t.Fatalf("source directory not removed: %v", err)
	}
	link, err := os.Readlink(filepath.Join(dst.root, "tmp", tree, "link"))
	must(t, err)
	if link != leaf {
		t.Fatalf("moved link points to %q", link)
	}
	got, err := os.ReadFile(filepath.Join(dst.root, "tmp", tree, link))
	must(t, err)
	if string(got) != "second" {
		t.Fatal("moved directory lost its nested file")
	}
	must(t, os.Remove(filepath.Join(dst.root, "fixture/seen-rsync")))

	for _, explicit := range []bool{true, false} {
		name, method := "explicit.bin", "sftp"
		cp := filepath.Join(src.root, "usr/bin/cp")
		if !explicit {
			name, method = "no-cp.bin", "auto"
			must(t, os.Rename(cp, cp+".disabled"))
		}
		must(t, os.WriteFile(filepath.Join(root, name), data, 0644))
		result := transfer(from, "/tmp", name, method, false)
		if !explicit {
			must(t, os.Rename(cp+".disabled", cp))
		}
		if result.State != "completed" || result.Method != "sftp" || result.Fallback == explicit {
			t.Fatalf("same-server relay (%s): %+v", method, result)
		}
		if _, err := os.Stat(filepath.Join(root, "seen-cp")); !os.IsNotExist(err) {
			t.Fatalf("relay also invoked cp: %v", err)
		}
		got, err := os.ReadFile(filepath.Join(src.root, "tmp", name))
		must(t, err)
		if !bytes.Equal(got, data) {
			t.Fatal("same-server relay lost data")
		}
	}

	run := func(name, method string, moving bool) transferResult {
		t.Helper()
		mode := os.FileMode(0644)
		if name == "keep.bin" {
			// This root-owned source is unreadable by the synthetic peer.
			mode = 0600
		}
		must(t, os.WriteFile(filepath.Join(src.root, "fixture", name), data, mode))
		return transfer(to, "/fixture", name, method, moving)
	}
	treeOutput := []string{tree + "/first.bin", tree + "/" + leaf, tree + "/link"}
	targetOutput := append(treeOutput, ".ssh", "seen-rsync", "seen-scp")
	for _, test := range []struct{ method, expected string }{
		{"scp", "scp"}, {"rsync", "rsync"}, {"auto", "rsync"}, {"auto", "scp"},
	} {
		method, expected := test.method, test.expected
		name := "file '" + method + " " + expected + " 测试.bin"
		targetOutput = append(targetOutput, name)
		marker := filepath.Join(dst.root, "fixture", "seen-"+expected)
		if method == "auto" {
			must(t, os.Remove(marker))
		}
		rsync := filepath.Join(src.root, "usr/bin/rsync")
		withoutRsync := method == "auto" && expected == "scp"
		if withoutRsync {
			must(t, os.Rename(rsync, rsync+".disabled"))
		}
		task := run(name, method, method == "rsync")
		if withoutRsync {
			must(t, os.Rename(rsync+".disabled", rsync))
		}
		if task.State != "completed" || task.Method != expected || task.Fallback || task.Bytes != len(data) {
			t.Fatalf("%s transfer via %s: %+v", method, expected, task)
		}
		got, err := os.ReadFile(filepath.Join(dst.root, "fixture", name))
		must(t, err)
		if !bytes.Equal(data, got) {
			t.Fatalf("%s corrupt", method)
		}
		_, err = os.Stat(marker)
		must(t, err)
		_, err = os.Stat(filepath.Join(src.root, "fixture", name))
		if (method == "rsync") != os.IsNotExist(err) {
			t.Fatalf("unexpected %s source status %v", method, err)
		}
	}
	failed := run("keep.bin", "scp", true)
	if failed.State != "failed" || failed.Fallback {
		t.Fatalf("unexpected forced failure: %+v", failed)
	}
	_, err = os.Stat(filepath.Join(src.root, "fixture/keep.bin"))
	must(t, err)
	if _, err = os.Stat(filepath.Join(dst.root, "fixture/keep.bin")); !os.IsNotExist(err) {
		t.Fatal("published failed move")
	}
	// Without the fixture's key no copy has been dispatched. A relay is safe.
	must(t, os.Remove(filepath.Join(src.root, "fixture/.ssh/id_ed25519")))
	for _, method := range []string{"auto", "scp", "rsync"} {
		name := "fallback-" + method + ".bin"
		targetOutput = append(targetOutput, name)
		fallback := run(name, method, false)
		if fallback.State != "completed" || !fallback.Fallback || fallback.Method != "sftp" {
			t.Fatalf("missing %s fallback: %+v", method, fallback)
		}
		got, err := os.ReadFile(filepath.Join(dst.root, "fixture", name))
		must(t, err)
		if !bytes.Equal(data, got) {
			t.Fatal("corrupt fallback")
		}
	}
	checkPeerOutput(t, filepath.Join(dst.root, "fixture"), targetOutput)
	checkPeerOutput(t, filepath.Join(dst.root, "tmp"), treeOutput)
	checkPeerOutput(t, filepath.Join(src.root, "tmp"), append(treeOutput, file, "explicit.bin", "no-cp.bin"))
}
