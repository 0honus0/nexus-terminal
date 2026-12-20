package integration_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

const (
	marketID   = "@nexus-terminal/marketplace"
	marketBase = "/api/plugins/%40nexus-terminal%2Fmarketplace"
	manager    = marketBase + "/manager"
	pluginID   = "@test/desktop"
)

// Serve deterministic releases from loopback. The first upgrade pauses after
// sending part of the tarball, so the test can kill only the child host.
func repository(t *testing.T, ctx context.Context, started chan<- struct{}) string {
	t.Helper()
	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	var paused atomic.Bool
	var releases []any
	for _, v := range []string{"1.0.0", "2.0.0"} {
		pkg := map[string]any{
			"name": pluginID, "version": v, "type": "module",
			"peerDependencies": map[string]string{"nexus-terminal": ">=0.0.1"},
			"nexus":            map[string]any{"kind": "extension", "entry": map[string]string{"frontend": "index.js"}},
		}
		var b bytes.Buffer
		gz := gzip.NewWriter(&b)
		tw := tar.NewWriter(gz)
		for file, data := range map[string]string{"package.json": encode(t, pkg), "index.js": "export default '" + v + "'"} {
			must(t, tw.WriteHeader(&tar.Header{Name: "package/" + file, Size: int64(len(data)), Mode: 0600}))
			_, err := tw.Write([]byte(data))
			must(t, err)
		}
		must(t, tw.Close())
		must(t, gz.Close())
		data := b.Bytes()
		sum := sha256.Sum256(data)
		path := "/" + v + ".tgz"
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			if v == "2.0.0" && paused.CompareAndSwap(false, true) {
				w.Write(data[:len(data)/2])
				w.(http.Flusher).Flush()
				close(started)
				select {
				case <-r.Context().Done():
				case <-ctx.Done():
				}
				return
			}
			w.Write(data)
		})
		dist := map[string]string{"tarball": server.URL + path, "integrity": "sha256-" + base64.StdEncoding.EncodeToString(sum[:])}
		releases = append(releases, map[string]any{"package": pkg, "distributions": []any{dist}})
	}
	mux.HandleFunc("/catalog", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode([]any{map[string]any{"id": pluginID, "versions": releases}})
	})
	return server.URL + "/catalog"
}

type installOp struct {
	ID, State, Error string
	Committed        bool
}

func TestInterruptedUpgrade(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	started := make(chan struct{})
	repo := repository(t, ctx, started)
	var h hostProcess
	dir := t.TempDir()
	h.start(t, dir)
	var client device
	client.connect(t, &h, true)
	var source struct{ ID string }
	client.call(t, "POST", marketBase+"/repositories", encode(t, map[string]string{"url": repo}), 201, &source)
	install := func(v string, interrupt bool) {
		t.Helper()
		target := map[string]string{"kind": "repository", "repositoryId": source.ID, "pluginId": pluginID, "version": v}
		var plan struct{ Revision string }
		client.call(t, "POST", manager+"/install-plan", encode(t, target), 200, &plan)
		var op installOp
		client.call(t, "POST", manager+"/install", encode(t, map[string]any{"target": target, "revision": plan.Revision}), 202, &op)
		if interrupt {
			select {
			case <-started:
			case <-ctx.Done():
				t.Fatal("download did not start")
			}
			return
		}
		// The subscription sends the latest snapshot even if installation won
		// the race against the WebSocket handshake.
		ws := client.subscribe(t, ctx, marketID, "marketplace.operations")
		defer ws.CloseNow()
		for {
			ops := snapshot[[]installOp](t, ctx, ws, "marketplace.operations")
			for _, item := range ops {
				if item.ID != op.ID {
					continue
				}
				if item.State == "failed" {
					t.Fatalf("installation failed: %s", item.Error)
				}
				if item.State == "succeeded" {
					var confirmed installOp
					client.call(t, "GET", manager+"/operations/"+op.ID, "", 200, &confirmed)
					if confirmed != item || !item.Committed {
						t.Fatalf("unconfirmed installation: %+v", confirmed)
					}
					return
				}
			}
		}
	}
	checkVersion := func(v string) {
		t.Helper()
		var installed struct {
			Items []struct {
				PluginID, Version string
				Enabled           bool
				Issue             *string
			}
		}
		client.call(t, "GET", manager+"/plugins", "", 200, &installed)
		if len(installed.Items) != 1 {
			t.Fatalf("unexpected plugin list: %+v", installed)
		}
		item := installed.Items[0]
		if item.PluginID != pluginID || item.Version != v || !item.Enabled || item.Issue != nil {
			t.Fatalf("unexpected installation: %+v", item)
		}
		ws := client.subscribe(t, ctx, marketID, "marketplace.frontends")
		defer ws.CloseNow()
		frontends := snapshot[[]struct{ Version, EntryURL string }](t, ctx, ws, "marketplace.frontends")
		if len(frontends) != 1 || frontends[0].Version != v || frontends[0].EntryURL == "" {
			t.Fatalf("wrong frontend: %+v", frontends)
		}
		var js string
		client.call(t, "GET", frontends[0].EntryURL, "", 200, &js)
		if js != "export default '"+v+"'" {
			t.Fatalf("wrong frontend content for %s", v)
		}
		files, err := os.ReadDir(filepath.Join(dir, "packages"))
		must(t, err)
		if len(files) != 1 {
			t.Fatalf("expected one installed directory, found %v", files)
		}
	}
	var attempts struct {
		Items []struct {
			State  string
			Target struct{ Version, PluginID string }
		}
	}
	install("1.0.0", false)
	checkVersion("1.0.0")
	install("2.0.0", true)
	h.crash(t)
	h.start(t, dir)
	checkVersion("1.0.0")
	client.call(t, "GET", manager+"/install-attempts", "", 200, &attempts)
	if len(attempts.Items) != 1 || attempts.Items[0].State != "interrupted" || attempts.Items[0].Target.Version != "2.0.0" || attempts.Items[0].Target.PluginID != pluginID {
		t.Fatalf("missing interrupted upgrade: %+v", attempts)
	}
	install("2.0.0", false)
	checkVersion("2.0.0")
	client.call(t, "GET", manager+"/install-attempts", "", 200, &attempts)
	if len(attempts.Items) != 0 {
		t.Fatal("retry did not clear interruption")
	}
}
