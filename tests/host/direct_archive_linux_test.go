package host_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Exercise the packaged file manager, remote tools and SSH plugins through
// the host's real HTTP and WebSocket endpoints. Only the SSH peer is a fixture.
func TestNativeDirectArchives(t *testing.T) {
	peer := launchDirectPeer(t, buildDirectPeer(t), "archive", "")
	owner := startFileManager(t)
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	monitor := transferSocket(t, ctx, owner, "/transfers")
	session := peer.open(t, owner, "archive")
	readAttachment(t, ctx, transferSocket(t, ctx, owner, "/file-session?sessionId="+session))
	base := fileManagerPath + "/sessions/" + session + "/files/"
	root := filepath.Join(peer.root, "fixture")
	data := bytes.Repeat([]byte{0, 1, 2, 3, 255}, 81001)
	const name = "source ' 测试.txt"
	const tree = "nested dir"
	const leaf = tree + "/子目录/entry.bin"
	must(t, os.MkdirAll(filepath.Dir(filepath.Join(root, leaf)), 0755))
	must(t, os.WriteFile(filepath.Join(root, leaf), data, 0644))
	must(t, os.WriteFile(filepath.Join(root, name), data, 0644))
	run := func(t *testing.T, action string, options map[string]any, password, code string) {
		t.Helper()
		if password != "" {
			options["password"] = password
		} else {
			delete(options, "password")
		}
		var task transferResult
		owner.call(t, "POST", base+action, encode(t, options), 202, &task)
		result := waitTransfer(t, ctx, monitor, task.ID)
		expected := "completed"
		if code != "" {
			expected = "failed"
		}
		if action == "extract" && code == "" && result.State == "completed" && result.Bytes != 2*len(data) {
			t.Fatalf("expected extracted byte count %d, got %d", 2*len(data), result.Bytes)
		}
		if result.State != expected || result.Error.Code != code {
			t.Fatalf("%s: %+v; want %s %s", action, result, expected, code)
		}
	}
	expected := []string{".ssh", name, leaf}
	for _, test := range []struct{ title, format, password string }{
		{"zip", "zip", ""},
		{"gzip", "tar.gz", ""},
		{"bzip", "tar.bz2", ""},
		{"encrypted", "zip", rand.Text() + " ' " + rand.Text()},
	} {
		t.Run(test.title, func(t *testing.T) {
			out := "/fixture/out-" + test.title
			expected = append(expected, "example-"+test.title+"."+test.format, "out-"+test.title+"/"+name, "out-"+test.title+"/"+leaf)
			dir := filepath.Join(peer.root, out)
			must(t, os.Mkdir(dir, 0755))
			must(t, os.Chown(dir, peerUID, peerUID))
			archive := "/fixture/example-" + test.title + "." + test.format
			run(t, "compress", map[string]any{
				"format": test.format, "paths": []string{"/fixture/" + name, "/fixture/" + tree},
				"destination": archive, "overwrite": false,
			}, test.password, "")
			extract := map[string]any{"format": test.format, "archive": archive, "destination": out, "overwrite": false}
			expected = append(expected, "seen-archive")
			_, err := os.Stat(filepath.Join(root, "seen-archive"))
			must(t, err)
			if test.password != "" {
				expected = append(expected, "seen-tty")
				_, err := os.Stat(filepath.Join(root, "seen-tty"))
				must(t, err)
				run(t, "extract", extract, "", "REMOTE_TOOLS_ARCHIVE_PASSWORD_REQUIRED")
				run(t, "extract", extract, rand.Text(), "REMOTE_TOOLS_ARCHIVE_PASSWORD_INVALID")
				entries, err := os.ReadDir(dir)
				must(t, err)
				if len(entries) != 0 {
					t.Fatal("failed extraction published files")
				}
			}
			run(t, "extract", extract, test.password, "")
			if test.title == "zip" {
				edited := []byte("keep changes")
				target := filepath.Join(dir, leaf)
				must(t, os.WriteFile(target, edited, 0600))
				run(t, "extract", extract, "", "WORKSPACE_FILE_EXISTS")
				got, err := os.ReadFile(target)
				must(t, err)
				if !bytes.Equal(edited, got) {
					t.Fatal("overwrote local edits without asking")
				}
				extract["overwrite"] = true
				run(t, "extract", extract, "", "")
			}
			for _, file := range []string{name, leaf} {
				got, err := os.ReadFile(filepath.Join(dir, file))
				must(t, err)
				if !bytes.Equal(data, got) {
					t.Fatal("corrupt archive output")
				}
			}
		})
	}
	t.Run("missing-tool", func(t *testing.T) {
		expected = append(expected, "seen-archive")
		must(t, os.Remove(filepath.Join(peer.root, "usr/bin/zip")))
		run(t, "compress", map[string]any{
			"format": "zip", "paths": []string{"/fixture/" + name}, "destination": "/fixture/missing.zip",
		}, "", "REMOTE_TOOLS_ARCHIVE_TOOL_MISSING")
		if _, err := os.Stat(filepath.Join(root, "missing.zip")); !os.IsNotExist(err) {
			t.Fatal("archive published despite missing tool")
		}
	})
	checkPeerOutput(t, root, expected)
}
