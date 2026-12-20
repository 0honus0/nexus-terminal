// This test peer runs as a synthetic UID in an empty, disposable chroot on
// a network with only loopback. The source owns a one-use client key. The
// destination accepts that key for direct uploads and no system credentials.
package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/sys/unix"
)

func must(err error) {
	if err != nil {
		panic(err)
	}
}

func main() {
	if os.Getuid() != 61001 || os.Getenv("NEXUS_ISOLATED_PEER") != "1" {
		panic("expected isolated fixture")
	}
	interfaces, err := net.Interfaces()
	must(err)
	if len(interfaces) != 1 || interfaces[0].Flags&net.FlagLoopback == 0 {
		panic("expected private loopback")
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	must(err)
	defer listener.Close()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	must(err)
	host, err := ssh.NewSignerFromKey(key)
	must(err)
	password := rand.Text()
	denied := errors.New("fixture authentication failed")
	cfg := &ssh.ServerConfig{PasswordCallback: func(c ssh.ConnMetadata, p []byte) (*ssh.Permissions, error) {
		if c.User() == "fixture" && string(p) == password {
			return nil, nil
		}
		return nil, denied
	}}
	cfg.AddHostKey(host)
	peerKey := os.Getenv("SOURCE_PUBLIC")
	source := os.Getenv("ROLE") == "source"
	if source {
		pub, private, err := ed25519.GenerateKey(rand.Reader)
		must(err)
		block, err := ssh.MarshalPrivateKey(private, "direct-fixture")
		must(err)
		must(os.WriteFile("/fixture/.ssh/id_ed25519", pem.EncodeToMemory(block), 0600))
		client, err := ssh.NewPublicKey(pub)
		must(err)
		peerKey = base64.StdEncoding.EncodeToString(client.Marshal())
	} else if os.Getenv("ROLE") == "target" {
		expected, err := base64.StdEncoding.DecodeString(peerKey)
		must(err)
		cfg.PublicKeyCallback = func(c ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if c.User() == "fixture" && bytes.Equal(expected, key.Marshal()) {
				return &ssh.Permissions{Extensions: map[string]string{"direct": "yes"}}, nil
			}
			return nil, denied
		}
	}
	must(json.NewEncoder(os.Stdout).Encode(map[string]any{
		"port": listener.Addr().(*net.TCPAddr).Port, "fingerprint": ssh.FingerprintSHA256(host.PublicKey()),
		"password": password, "public": peerKey,
	}))
	for {
		wire, err := listener.Accept()
		if err != nil {
			return
		}
		go serve(wire, cfg, source)
	}
}

func serve(wire net.Conn, cfg *ssh.ServerConfig, source bool) {
	defer wire.Close()
	wire.SetDeadline(time.Now().Add(time.Minute))
	conn, channels, requests, err := ssh.NewServerConn(wire, cfg)
	if err != nil {
		return
	}
	defer conn.Close()
	go ssh.DiscardRequests(requests)
	direct := conn.Permissions != nil && conn.Permissions.Extensions["direct"] == "yes"
	for incoming := range channels {
		if incoming.ChannelType() != "session" {
			incoming.Reject(ssh.UnknownChannelType, "unsupported")
			continue
		}
		ch, requests, err := incoming.Accept()
		if err == nil {
			go session(ch, requests, source, direct)
		}
	}
}

func session(ch ssh.Channel, requests <-chan *ssh.Request, source, direct bool) {
	defer ch.Close()
	tty := false
	for req := range requests {
		if req.Type == "pty-req" && os.Getenv("ROLE") == "archive" {
			tty = true
			req.Reply(true, nil)
			continue
		}
		var arg struct{ Value string }
		if ssh.Unmarshal(req.Payload, &arg) != nil {
			req.Reply(false, nil)
			continue
		}
		switch {
		case req.Type == "subsystem" && arg.Value == "sftp":
			req.Reply(true, nil)
			go ssh.DiscardRequests(requests)

			srv, err := sftp.NewServer(ch)
			if err != nil {
				return
			}
			defer srv.Close()
			srv.Serve()
			ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{0}))
			return
		case req.Type == "exec" && allowed(arg.Value, source, direct):
			req.Reply(true, nil)
			go ssh.DiscardRequests(requests)
			code := execute(ch, arg.Value, tty)
			ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{code}))
			return
		default:
			req.Reply(false, nil)
		}
	}
}

func allowed(command string, source, direct bool) bool {
	if source {
		if strings.HasPrefix(command, "command -v cp >/dev/null && test -d ") || strings.HasPrefix(command, "exec cp -a -- ") {
			return true
		}
		return strings.Contains(command, "127.0.0.1") && strings.Contains(command, "StrictHostKeyChecking=yes") &&
			strings.Contains(command, "UserKnownHostsFile=/tmp/") &&
			(strings.HasPrefix(command, "command -v ") || strings.HasPrefix(command, "rsync -s --version") ||
				strings.HasPrefix(command, "exec rsync ") || strings.HasPrefix(command, "LC_ALL=C exec rsync ") || strings.HasPrefix(command, "exec scp "))
	}
	if os.Getenv("ROLE") == "archive" {
		return strings.HasPrefix(command, "sh -c 'umask 077") || strings.HasPrefix(command, "export LC_ALL=C.UTF-8; unset ZIPOPT UNZIP UNZIPOPT ZIP; umask 077; ")
	}
	return direct && (strings.HasPrefix(command, "test -d ") || strings.HasPrefix(command, "rsync --server ") || strings.HasPrefix(command, "scp "))
}

// One byte per invocation lets the test distinguish a tree copy from a
// separate transfer for every file, without recording paths or command lines.
func mark(name string) {
	f, err := os.OpenFile("/fixture/seen-"+name, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	must(err)
	_, err = f.Write([]byte{1})
	must(err)
	must(f.Close())
}

func execute(ch ssh.Channel, command string, tty bool) uint32 {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", command)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=/fixture", "USER=fixture", "LC_ALL=C", "LD_LIBRARY_PATH=/lib"}
	if tty {
		return runTTY(cmd, ch)
	}
	cmd.Stdout = ch
	cmd.Stderr = ch.Stderr()
	if strings.HasPrefix(command, "exec cp -a -- ") {
		mark("cp")
	} else if strings.HasPrefix(command, "rsync --server ") || strings.HasPrefix(command, "scp ") || os.Getenv("ROLE") == "archive" {
		name := "archive"
		if strings.HasPrefix(command, "rsync ") {
			name = "rsync"
		}
		if strings.HasPrefix(command, "scp ") {
			name = "scp"
		}
		mark(name)
		stdin, err := cmd.StdinPipe()
		if err != nil {
			return 1
		}
		go func() { io.Copy(stdin, ch); stdin.Close() }()
	}
	return exitCode(cmd.Run())
}

func exitCode(err error) uint32 {
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() >= 0 {
		return uint32(exit.ExitCode())
	}
	if err != nil {
		return 1
	}
	return 0
}

// A separate devpts instance keeps the fixture's interactive ZIP prompts
// independent of the machine's terminals. Input echo is always disabled.
func runTTY(cmd *exec.Cmd, ch ssh.Channel) uint32 {
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY|unix.O_NONBLOCK, 0)
	must(err)
	defer master.Close()
	fd := int(master.Fd())
	must(unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0))
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	must(err)
	slave, err := os.OpenFile("/dev/pts/"+strconv.Itoa(n), os.O_RDWR|unix.O_NOCTTY, 0)
	must(err)
	defer slave.Close()
	term, err := unix.IoctlGetTermios(int(slave.Fd()), unix.TCGETS)
	must(err)
	term.Lflag &^= unix.ECHO
	must(unix.IoctlSetTermios(int(slave.Fd()), unix.TCSETS, term))
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Pdeathsig: syscall.SIGKILL}
	if cmd.Start() != nil {
		return 1
	}
	slave.Close()
	must(os.WriteFile("/fixture/seen-tty", nil, 0600))
	// Closing the SSH channel hangs up the PTY, including a utility waiting
	// for another answer after rejecting a password.
	go func() {
		io.Copy(master, ch)
		master.Close()
	}()
	io.Copy(ch, master)
	return exitCode(cmd.Wait())
}
