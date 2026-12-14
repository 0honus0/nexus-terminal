// Loopback-only test peer. SFTP uses memory, and PTY input is echoed as bytes.
// It does not invoke a shell, a local filesystem handler or a command runner.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

const user = "local-fixture"

var password = "temporary-fixture"

func event(name string) {
	if os.Getenv("NEXUS_TEST_EVENTS") == "1" {
		_ = json.NewEncoder(os.Stdout).Encode(map[string]string{"event": name})
	}
}

const status = `__OS__
PRETTY_NAME="Fixture Linux"
__MODEL__
Nexus Test CPU
__MEMORY__
MemTotal: 1024 kB
MemAvailable: 768 kB
__DISK__
tmpfs 2048 1024 1024 50% /
__CPU__
cpu 10 20 30 140 0 0 0 0
__LOAD__
0.12 0.10 0.09
__ROUTE__
eth0 00000000
__NET__
eth0: 100 1 0 0 0 0 0 0 200 2 0 0 0 0 0 0
`

func must(err error) {
	if err != nil {
		panic(err)
	}
}

// Report whole-directory reads independently of the HTTP page count.
type measuredLister struct{ sftp.FileLister }

func (m measuredLister) Filelist(req *sftp.Request) (sftp.ListerAt, error) {
	if req.Method == "List" && req.Filepath == "/bulk" {
		event("listed")
	}
	return m.FileLister.Filelist(req)
}

func main() {
	if os.Getenv("NEXUS_TEST_EVENTS") == "1" {
		password = rand.Text()
	}
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	must(err)
	defer listener.Close()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	must(err)
	signer, err := ssh.NewSignerFromKey(key)
	must(err)
	config := &ssh.ServerConfig{PasswordCallback: func(c ssh.ConnMetadata, p []byte) (*ssh.Permissions, error) {
		if c.User() == user && string(p) == password {
			return nil, nil
		}
		return nil, errors.New("invalid fixture")
	}}
	config.AddHostKey(signer)
	files := sftp.InMemHandler()
	if os.Getenv("NEXUS_TEST_FILE_PEER") == "1" {
		must(files.FileCmd.Filecmd(sftp.NewRequest("Mkdir", "/bulk")))
		for i := range 4100 {
			must(files.FileCmd.Filecmd(sftp.NewRequest("Mkdir", fmt.Sprintf("/bulk/d%04d", 4099-i))))
		}
		files.FileList = measuredLister{files.FileList}
	}
	must(files.FileCmd.Filecmd(sftp.NewRequest("Mkdir", "/目录")))
	request := sftp.NewRequest("Put", "/readme.txt")
	request.Flags = 2 | 8
	f, err := files.FilePut.Filewrite(request)
	must(err)
	_, err = f.WriteAt([]byte("Nexus"), 0)
	must(err)
	if closer, ok := f.(io.Closer); ok {
		must(closer.Close())
	}
	must(json.NewEncoder(os.Stdout).Encode(map[string]any{
		"host": "127.0.0.1", "port": listener.Addr().(*net.TCPAddr).Port, "username": user, "password": password, "fingerprint": ssh.FingerprintSHA256(signer.PublicKey()),
	}))
	for {
		wire, err := listener.Accept()
		if err != nil {
			return
		}
		go serve(wire, config, files)
	}
}

func serve(wire net.Conn, config *ssh.ServerConfig, files sftp.Handlers) {
	defer wire.Close()
	lifetime := 2 * time.Minute
	if os.Getenv("NEXUS_TEST_FILE_PEER") == "1" {
		lifetime = 65 * time.Minute
	}
	wire.SetDeadline(time.Now().Add(lifetime))
	conn, channels, requests, err := ssh.NewServerConn(wire, config)
	if err != nil {
		return
	}
	event("authenticated")
	defer event("released")
	defer conn.Close()
	go ssh.DiscardRequests(requests)
	for channel := range channels {
		if channel.ChannelType() != "session" {
			channel.Reject(ssh.UnknownChannelType, "invalid")
			continue
		}
		ch, req, err := channel.Accept()
		if err != nil {
			continue
		}
		go session(ch, req, files)
	}
}

func session(ch ssh.Channel, requests <-chan *ssh.Request, files sftp.Handlers) {
	defer ch.Close()
	for req := range requests {
		switch req.Type {
		case "pty-req", "window-change":
			req.Reply(true, nil)
		case "shell":
			req.Reply(true, nil)
			go ssh.DiscardRequests(requests)
			io.WriteString(ch, "fixture$ ")
			io.Copy(ch, ch)
			return
		case "subsystem":
			var sub struct{ Name string }
			if ssh.Unmarshal(req.Payload, &sub) != nil || sub.Name != "sftp" {
				req.Reply(false, nil)
				return
			}
			req.Reply(true, nil)
			go ssh.DiscardRequests(requests)
			srv := sftp.NewRequestServer(ch, files)
			srv.Serve()
			srv.Close()
			return
		case "exec":
			req.Reply(true, nil)
			io.WriteString(ch, status)
			ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{0}))
			return
		default:
			req.Reply(false, nil)
		}
	}
}
