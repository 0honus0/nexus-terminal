package assets

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/0honus0/nexus-terminal/internal/plugin/catalog"
)

func manifest() catalog.Manifest {
	return catalog.Manifest{
		Name: "@test/theme", Version: "1.0.0", Type: "module",
		PeerDependencies: map[string]string{"nexus-terminal": ">=0.0.1"},
		Nexus:            catalog.Nexus{Kind: "application", Entry: catalog.Entry{Frontend: "./dist/main.mjs"}},
	}
}

func bundle(t *testing.T, pkg catalog.Manifest, extra ...tar.Header) []byte {
	t.Helper()
	return bundleEntry(t, pkg, "export default {}", extra...)
}

func bundleEntry(t *testing.T, pkg catalog.Manifest, source string, extra ...tar.Header) []byte {
	t.Helper()
	data, err := json.Marshal(pkg)
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	gzipOut := gzip.NewWriter(&b)
	tarOut := tar.NewWriter(gzipOut)
	files := map[string]string{
		"package.json":   string(data),
		"dist/theme.css": "body{}", "dist/fonts/face.woff2": "font",
		"dist/unlisted.html": "none", "dist/test.wasm.worker.mjs": "export {}",
		"other.json": "{}", "README.md": "metadata",
	}
	if entry := pkg.FrontendPath(); entry != "" {
		files[entry] = source
	}
	if backend := pkg.Nexus.Entry.Backend; backend != "" {
		files[backend] = "test-library"
		files["native/private.js"] = "private"
		files["dist/other.so"] = "other"
	}
	for name, raw := range files {
		if err := tarOut.WriteHeader(&tar.Header{Name: "package/" + name, Size: int64(len(raw)), Mode: 0644}); err != nil {
			t.Fatal(err)
		}
		if _, err := tarOut.Write([]byte(raw)); err != nil {
			t.Fatal(err)
		}
	}
	for _, header := range extra {
		if err := tarOut.WriteHeader(&header); err != nil {
			t.Fatal(err)
		}
	}
	if err := tarOut.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gzipOut.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func distribution(t *testing.T, data []byte) catalog.Distribution {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(data)
	}))
	t.Cleanup(server.Close)
	sum := sha512.Sum512(data)
	return catalog.Distribution{Tarball: server.URL, Integrity: "sha512-" + base64.StdEncoding.EncodeToString(sum[:])}
}

func TestBundleLifecycle(t *testing.T) {
	store := Store{Directory: t.TempDir()}
	if err := store.Init(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	mux := http.NewServeMux()
	store.Register(mux)
	pkg := manifest()
	key, err := store.Prepare(t.Context(), pkg, distribution(t, bundle(t, pkg)))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".download", "README.md", "other.json", "dist/unlisted.html"} {
		if _, err := os.Stat(filepath.Join(store.Directory, key, name)); !os.IsNotExist(err) {
			t.Errorf("unexpected file %s: %v", name, err)
		}
	}
	first, err := store.Stage(key, pkg)
	if err != nil {
		t.Fatal(err)
	}
	store.Activate(pkg.Name, first)
	entry := first.URL()
	if !strings.HasPrefix(entry, frontendBase+"%40test%2Ftheme/") {
		t.Fatalf("entry=%s err=%v", entry, err)
	}
	fetch := func(method, url, etag string, code int) *httptest.ResponseRecorder {
		t.Helper()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, url, nil)
		if etag != "" {
			req.Header.Set("If-None-Match", etag)
		}
		mux.ServeHTTP(rec, req)
		if rec.Code != code {
			t.Fatalf("%s %s: %d want %d", method, url, rec.Code, code)
		}
		return rec
	}
	res := fetch("GET", entry, "", 200)
	tag := res.Header().Get("ETag")
	if tag == "" || res.Header().Get("Cache-Control") != "private, no-cache" || res.Body.String() != "export default {}" {
		t.Fatal("entry headers or body", res.Header(), res.Body.String())
	}
	fetch("GET", entry, tag, 304)
	if head := fetch("HEAD", entry, "", 200); head.Body.Len() != 0 {
		t.Fatal("unexpected HEAD body")
	}
	root := path.Dir(entry) + "/"
	fetch("GET", root+"theme.css", "", 200)
	fetch("GET", root+"fonts/face.woff2", "", 200)
	worker := fetch("GET", root+"test.wasm.worker.mjs", "", 200)
	if !strings.Contains(worker.Header().Get("Content-Security-Policy"), "wasm-unsafe-eval") {
		t.Fatal(worker.Header())
	}
	for _, bad := range []string{"unlisted.html", "%2e%2e/package.json", "%2Eprivate.css", "other.json", "gone.css"} {
		fetch("GET", root+bad, "", 404)
	}
	if store.Remove(key) == nil {
		t.Fatal("removed active bundle")
	}
	rollback, err := store.Stage(key, pkg)
	if err != nil {
		t.Fatal(err)
	}
	fetch("GET", rollback.URL(), "", 404)
	rollback.Close()
	fetch("GET", entry, "", 200)
	second, err := store.Stage(key, pkg)
	if err != nil {
		t.Fatal(err)
	}
	next := second.URL()
	store.Activate(pkg.Name, second)
	if next == entry {
		t.Fatalf("reload=%s err=%v", next, err)
	}
	fetch("GET", entry, tag, 404)
	fetch("GET", next, "", 200)
	store.Activate(pkg.Name, nil)
	fetch("GET", next, "", 404)
	if err := store.Remove(key); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Stage(key, pkg); err == nil {
		t.Fatal("re-activated deleted package")
	}
}

func TestRootLevelEntryAndCollection(t *testing.T) {
	store := Store{Directory: t.TempDir()}
	if err := store.Init(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	pkg := manifest()
	pkg.Nexus.Entry.Frontend = "index.js"
	key, err := store.Prepare(t.Context(), pkg, distribution(t, bundle(t, pkg)))
	if err != nil {
		t.Fatal(err)
	}
	stale, stage := uuid.NewString(), stagingPrefix+uuid.NewString()
	for _, name := range []string{stale, stage, "unmanaged"} {
		if err := os.Mkdir(filepath.Join(store.Directory, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Collect(t.Context(), []string{key}); err != nil {
		t.Fatal(err)
	}
	if err := store.Remove("unmanaged"); err == nil {
		t.Fatal("unmanaged bundle removed")
	}
	files, err := os.ReadDir(store.Directory)
	if err != nil || len(files) != 2 {
		t.Fatal(files, err)
	}
	item, err := store.Stage(key, pkg)
	if err != nil {
		t.Fatal(err)
	}
	store.Activate(pkg.Name, item)
	url := item.URL()
	mux := http.NewServeMux()
	store.Register(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", path.Dir(url)+"/package.json", nil))
	if rec.Code != 404 {
		t.Fatal("exposed package metadata", rec.Code)
	}
}

func TestInvalidBundlesLeaveNoFiles(t *testing.T) {
	store := Store{Directory: t.TempDir()}
	if err := store.Init(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	pkg := manifest()
	other := pkg
	other.Version = "1.0.1"
	backend := pkg
	backend.Nexus.Entry.Backend = "node.js"
	tests := []struct {
		name string
		data []byte
		want error
	}{
		{"integrity", bundle(t, pkg), errPackage},
		{"empty-entry", bundleEntry(t, pkg, ""), errFrontend},
		{"archive", []byte("not a package"), errPackage},
		{"manifest", bundle(t, other), errIdentity},
		{"backend", bundle(t, backend), errPackage},
		{"path", bundle(t, pkg, tar.Header{Name: "package/../outside"}), errPackage},
		{"link", bundle(t, pkg, tar.Header{Name: "package/dist/link.js", Typeflag: tar.TypeSymlink, Linkname: "main.mjs"}), errPackage},
		{"duplicate", bundle(t, pkg, tar.Header{Name: "package/dist/main.mjs"}), errPackage},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dist := distribution(t, tc.data)
			if tc.name == "integrity" {
				dist.Integrity = "sha512-" + base64.StdEncoding.EncodeToString(make([]byte, 64))
			}
			if _, err := store.Prepare(t.Context(), pkg, dist); !errors.Is(err, tc.want) {
				t.Fatalf("got %v want %v", err, tc.want)
			}
			if files, err := os.ReadDir(store.Directory); err != nil || len(files) != 0 {
				t.Fatal(files, err)
			}
		})
	}
}

func TestCloseCancelsPreparation(t *testing.T) {
	store := Store{Directory: t.TempDir()}
	if err := store.Init(t.Context()); err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	}))
	defer server.Close()
	done := make(chan error, 1)
	go func() {
		_, err := store.Prepare(t.Context(), manifest(), catalog.Distribution{Tarball: server.URL, Integrity: "sha256-" + base64.StdEncoding.EncodeToString(make([]byte, 32))})
		done <- err
	}()
	select {
	case <-started:
	case err := <-done:
		t.Fatal(err)
	}
	store.Close()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if files, err := os.ReadDir(store.Directory); err != nil || len(files) != 0 {
		t.Fatal(files, err)
	}
}

func TestPackageLimits(t *testing.T) {
	store := Store{Directory: t.TempDir()}
	if err := store.Init(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	pkg := manifest()
	headers := make([]tar.Header, maxFiles)
	for i := range headers {
		headers[i] = tar.Header{Name: "package/unused/", Typeflag: tar.TypeDir}
	}
	archive := distribution(t, bundle(t, pkg, headers...))
	if _, err := store.Prepare(t.Context(), pkg, archive); !errors.Is(err, errPackage) {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(maxDownload+1))
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	archive.Tarball = server.URL
	if _, err := store.Prepare(t.Context(), pkg, archive); !errors.Is(err, errPackage) {
		t.Fatal(err)
	}
}

func TestNativeInstall(t *testing.T) {
	for _, frontend := range []string{"", "dist/main.mjs"} {
		t.Run("frontend="+frontend, func(t *testing.T) {
			pkg := manifest()
			pkg.Nexus.Entry = catalog.Entry{Backend: "native/backend.so", Frontend: frontend}
			store := Store{Directory: t.TempDir()}
			if err := store.Init(t.Context()); err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			dist := distribution(t, bundle(t, pkg))
			if _, err := store.Prepare(t.Context(), pkg, dist); !errors.Is(err, errPackage) {
				t.Fatalf("missing platform: %v", err)
			}
			dist.Platform = &catalog.Platform{OS: "linux", Arch: runtime.GOARCH, Libc: "glibc", ABI: "1"}
			key, err := store.Prepare(t.Context(), pkg, dist)
			if !pkg.Supported() {
				if !errors.Is(err, errPackage) {
					t.Fatalf("unsupported host accepted %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			source, err := store.BackendSource(key, pkg)
			library := source.Path
			if source.SHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte("test-library"))) {
				t.Fatalf("wrong native digest: %v", source)
			}
			if err != nil || !filepath.IsAbs(library) {
				t.Fatalf("path=%s err=%v", library, err)
			}
			raw, err := os.ReadFile(library)
			if err != nil || string(raw) != "test-library" {
				t.Fatal(err, string(raw))
			}
			for _, name := range []string{"native/private.js", "dist/other.so"} {
				if _, err := os.Stat(filepath.Join(store.Directory, key, name)); !os.IsNotExist(err) {
					t.Errorf("unexpected file %s: %v", name, err)
				}
			}
			item, err := store.Stage(key, pkg)
			if frontend == "" {
				if !errors.Is(err, errFrontend) {
					t.Fatal(err)
				}
				if _, err := os.Stat(filepath.Join(store.Directory, key, "dist")); !os.IsNotExist(err) {
					t.Fatal("unexpected frontend files")
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				store.Activate(pkg.Name, item)
				mux := http.NewServeMux()
				store.Register(mux)
				for name, code := range map[string]int{"main.mjs": 200, "native/backend.so": 404, "backend.so": 404, "other.so": 404, "private.js": 404, "%2E%2E/native/backend.so": 404} {
					rec := httptest.NewRecorder()
					mux.ServeHTTP(rec, httptest.NewRequest("GET", path.Dir(item.URL())+"/"+name, nil))
					if rec.Code != code {
						t.Errorf("%s: got %d want %d", name, rec.Code, code)
					}
				}
				store.Activate(pkg.Name, nil)
			}
			// The checksum is bound to the key held in SQLite, independent of
			// changes to the installation directory.
			if err := os.Remove(library); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(library, []byte("modified-lib"), 0400); err != nil {
				t.Fatal(err)
			}
			if _, err := store.BackendSource(key, pkg); !errors.Is(err, errPackage) {
				t.Fatalf("modified library: %v", err)
			}
			if err := store.Remove(key); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestNativeBoundary(t *testing.T) {
	pkg := manifest()
	pkg.Nexus.Entry.Backend = "native/backend.so"
	for _, entry := range []string{"main.js", "native/main.js", "./native/main.js", "browser/../main.js"} {
		pkg.Nexus.Entry.Frontend = entry
		if validManifest(pkg) {
			t.Errorf("accepted overlapping frontend %s", entry)
		}
	}
}

type cancelOnWrite struct {
	http.ResponseWriter
	cancel context.CancelFunc
}

func (w cancelOnWrite) Write(data []byte) (int, error) {
	n, err := w.ResponseWriter.Write(data)
	w.cancel()
	return n, err
}

func TestCompressedBrowserAssets(t *testing.T) {
	store := Store{Directory: t.TempDir()}
	if err := store.Init(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const line = "console.log('fixture');\n"
	source := strings.Repeat(line, 16384)
	pkg := manifest()
	key, err := store.Prepare(t.Context(), pkg, distribution(t, bundleEntry(t, pkg, source)))
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(store.Directory, key)
	entry := pkg.FrontendPath()
	if _, err := os.Stat(filepath.Join(root, entry)); !os.IsNotExist(err) {
		t.Fatal("unexpected duplicate uncompressed file", err)
	}
	encoded, err := os.ReadFile(filepath.Join(root, browserPath(entry)))
	if err != nil || len(encoded) >= len(source) {
		t.Fatal(len(encoded), err)
	}
	reader, err := gzip.NewReader(bytes.NewReader(encoded))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(reader)
	if err != nil || reader.Close() != nil || string(raw) != source {
		t.Fatal("incorrect compressed content", err)
	}
	font, err := os.ReadFile(filepath.Join(root, "dist/fonts/face.woff2"))
	if err != nil || string(font) != "font" {
		t.Fatal("changed font", err)
	}

	item, err := store.Stage(key, pkg)
	if err != nil {
		t.Fatal(err)
	}
	store.Activate(pkg.Name, item)
	mux := http.NewServeMux()
	store.Register(mux)
	request := func(method string, status int, headers ...string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, item.URL(), nil)
		for i := 0; i < len(headers); i += 2 {
			r.Header.Add(headers[i], headers[i+1])
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != status || w.Header().Get("Vary") != "Accept-Encoding" {
			t.Fatalf("%v: got %d %v", headers, w.Code, w.Header())
		}
		return w
	}
	encodedTag := ""
	for _, tc := range []struct{ accept, encoding, body string }{
		{"br, gzip", "gzip", string(encoded)},
		{"*;q=0.5", "gzip", string(encoded)},
		{"*;q=1, GZIP;Q=0", "", source},
		{"", "", source},
	} {
		get := request("GET", 200, "Accept-Encoding", tc.accept)
		head := request("HEAD", 200, "Accept-Encoding", tc.accept)
		tag := get.Header().Get("ETag")
		if get.Header().Get("Cache-Control") != "private, no-cache" || head.Header().Get("Cache-Control") != "private, no-cache" {
			t.Fatal("plugin cache policy changed with encoding")
		}
		if tc.encoding == "gzip" {
			encodedTag = tag
		} else if tag == encodedTag {
			t.Fatal("variants share a strong ETag")
		}
		for _, r := range []*httptest.ResponseRecorder{get, head} {
			if tag == "" || r.Header().Get("ETag") != tag || r.Header().Get("Content-Encoding") != tc.encoding ||
				r.Header().Get("Content-Length") != strconv.Itoa(len(tc.body)) || r.Header().Get("Content-Type") != contentType(entry) {
				t.Fatalf("incorrect asset headers: %v", r.Header())
			}
		}
		if head.Body.Len() != 0 || get.Body.String() != tc.body {
			t.Fatalf("incorrect response for %q", tc.accept)
		}
		for _, cond := range []struct {
			header, tag string
			code        int
		}{{"If-None-Match", tag, 304}, {"If-Match", `"other"`, 412}} {
			r := request("GET", cond.code, "Accept-Encoding", tc.accept, cond.header, cond.tag)
			if r.Body.Len() != 0 || r.Header().Get("Content-Encoding") != "" || r.Header().Get("Content-Length") != "" {
				t.Fatal("unexpected conditional body", r.Header())
			}
		}
	}
	part := request("GET", 206, "Accept-Encoding", "gzip", "Range", "bytes=70000-70022")
	if part.Body.String() != source[70000:70023] || part.Header().Get("Content-Encoding") != "" || part.Header().Get("Content-Range") != "bytes 70000-70022/"+strconv.Itoa(len(source)) {
		t.Fatal("range", part.Header())
	}
	request("GET", 416, "Range", "bytes=999999-")
	multi := request("GET", 206, "Range", "bytes=90000-90010,2-10")
	_, params, err := mime.ParseMediaType(multi.Header().Get("Content-Type"))
	if err != nil {
		t.Fatal(err)
	}
	parts := multipart.NewReader(multi.Body, params["boundary"])
	for _, want := range []string{source[90000:90011], source[2:11]} {
		p, err := parts.NextPart()
		if err != nil {
			t.Fatal(err)
		}
		buf, err := io.ReadAll(p)
		if err != nil || string(buf) != want {
			t.Fatal("incorrect multipart range", err)
		}
	}
	hidden := httptest.NewRecorder()
	mux.ServeHTTP(hidden, httptest.NewRequest("GET", path.Dir(item.URL())+"/.gz/main.mjs", nil))
	if hidden.Code != 404 {
		t.Fatal("public compressed path", hidden.Code)
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	w := httptest.NewRecorder()
	mux.ServeHTTP(cancelOnWrite{w, cancel}, httptest.NewRequestWithContext(ctx, "GET", item.URL(), nil))
	if w.Body.Len() == 0 || w.Body.Len() >= len(source) {
		t.Fatal("expected cancellation during streaming", w.Body.Len())
	}
}

func TestIssueClassifiesWrappedAssetErrors(t *testing.T) {
	const fallback = "MARKETPLACE_BACKEND_INVALID"
	for _, err := range []error{errPackage, errMissing, errIdentity, errFrontend, errFetch} {
		if got := Issue(fmt.Errorf("stage: %w", err), fallback); got != err.Error() {
			t.Fatalf("issue %s for %v", got, err)
		}
	}
	if got := Issue(errors.New(errMissing.Error()), fallback); got != fallback {
		t.Fatal("unrelated error classified by text")
	}
}
