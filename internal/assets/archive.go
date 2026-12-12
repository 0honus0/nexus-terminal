package assets

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"hash"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/0honus0/nexus-terminal/internal/catalog"
)

const (
	maxDownload = 32 << 20
	maxArchive  = 128 << 20
	maxFiles    = 4096
	maxManifest = 1 << 20
)

func install(ctx context.Context, dir *os.Root, manifest catalog.Manifest, dist catalog.Distribution, digest io.Writer) error {
	// Verify the compressed bytes before decoding anything from the archive.
	file, err := dir.OpenFile(".download", os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	err = download(ctx, file, dist)
	if err == nil {
		if _, err = file.Seek(0, io.SeekStart); err == nil {
			err = extract(ctx, dir, file, manifest, digest)
		}
	}
	file.Close()
	if err != nil {
		return err
	}
	if err := dir.Remove(".download"); err != nil {
		return err
	}
	return verifyPackage(dir, manifest)
}

func download(ctx context.Context, file *os.File, dist catalog.Distribution) error {
	algo, expected, ok := dist.IntegrityDigest()
	if !ok {
		return errPackage
	}
	var hasher hash.Hash
	switch algo {
	case "sha256":
		hasher = sha256.New()
	case "sha384":
		hasher = sha512.New384()
	case "sha512":
		hasher = sha512.New()
	default:
		return errPackage
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dist.Tarball, nil)
	if err != nil || !validURL(req.URL) {
		return errFetch
	}
	req.Header.Set("Accept-Encoding", "identity")
	client := http.Client{CheckRedirect: func(next *http.Request, via []*http.Request) error {
		if len(via) >= 10 || !validURL(next.URL) || (via[len(via)-1].URL.Scheme == "https" && next.URL.Scheme != "https") {
			return errFetch
		}
		return nil
	}}
	res, err := client.Do(req)
	if err != nil {
		return errFetch
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return errFetch
	}
	if res.ContentLength > maxDownload {
		return errPackage
	}
	n, err := io.Copy(io.MultiWriter(file, hasher), io.LimitReader(res.Body, maxDownload+1))
	if err != nil {
		return errFetch
	}
	if n > maxDownload || !bytes.Equal(expected, hasher.Sum(nil)) {
		return errPackage
	}
	return nil
}

func validURL(u *url.URL) bool {
	return (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil && u.Fragment == ""
}

func validPath(name string) bool {
	if !fs.ValidPath(name) || len(name) > 2048 || strings.Count(name, "/") > 32 || strings.ContainsAny(name, "\\:") || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return false
	}
	for part := range strings.SplitSeq(name, "/") {
		if strings.HasPrefix(part, ".") || len(part) > 255 || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
			return false
		}
	}
	return true
}

// Private directories cannot collide with an archive path or public URL.
// Leave already compressed formats and seek-heavy media untouched.
func browserPath(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".js", ".mjs", ".css", ".json", ".svg", ".wasm", ".ttf", ".otf", ".pfb", ".bcmap":
		return path.Join(path.Dir(name), ".gz", path.Base(name))
	}
	return name
}

type contextReader struct {
	ctx context.Context
	io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

func extract(ctx context.Context, dir *os.Root, file io.Reader, manifest catalog.Manifest, digest io.Writer) error {
	gz, err := gzip.NewReader(file)
	if err != nil {
		return errPackage
	}
	defer gz.Close()
	// Include tar padding, PAX metadata and skipped files in the archive limit.
	limited := &io.LimitedReader{R: contextReader{ctx, gz}, N: maxArchive + 1}
	reader := tar.NewReader(limited)
	var encoder *gzip.Writer
	buf := make([]byte, 32<<10)
	// Sparse entries may declare a larger logical size than their tar payload.
	remaining := int64(maxArchive)
	entry := entryPath(manifest)
	base := path.Dir(entry) + "/"
	for count := 0; ; count++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil || count >= maxFiles || header.Size > remaining {
			return errPackage
		}
		remaining -= header.Size
		if header.Typeflag == tar.TypeDir && strings.TrimSuffix(header.Name, "/") == "package" {
			continue
		}
		name, ok := strings.CutPrefix(header.Name, "package/")
		if header.Typeflag == tar.TypeDir {
			name = strings.TrimSuffix(name, "/")
		}
		if !ok || !validPath(name) {
			return errPackage
		}
		if header.Typeflag == tar.TypeDir {
			continue
		}
		if header.Typeflag != tar.TypeReg {
			return errPackage
		}

		// Native libraries are never browser assets. Keep only the one
		// declared library, the manifest and the public browser subtree.
		backend := name == manifest.Nexus.Entry.Backend
		if name == "package.json" {
			if header.Size > maxManifest {
				return errPackage
			}
		} else if !backend && name != entry && (entry == "" || !strings.HasPrefix(name, base) || contentType(name) == "") {
			continue
		}
		stored := name
		if !backend && name != "package.json" {
			stored = browserPath(name)
		}
		if err := dir.MkdirAll(filepath.FromSlash(path.Dir(stored)), 0700); err != nil {
			return errPackage
		}
		out, err := dir.OpenFile(filepath.FromSlash(stored), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0400)
		if err != nil {
			return errPackage
		}
		if name == entry && header.Size == 0 {
			out.Close()
			return errFrontend
		}
		var dst io.Writer = out
		if backend {
			dst = io.MultiWriter(out, digest)
		} else if stored != name {
			if encoder == nil {
				encoder = gzip.NewWriter(out)
			} else {
				encoder.Reset(out)
			}
			dst = encoder
		}
		_, err = io.CopyBuffer(dst, reader, buf)
		if stored != name && err == nil {
			err = encoder.Close()
		}
		if closeErr := out.Close(); err != nil || closeErr != nil {
			return errPackage
		}
	}
	// Read through the trailer to verify the gzip checksum.
	if _, err := io.Copy(io.Discard, limited); err != nil || limited.N == 0 {
		return errPackage
	}
	return ctx.Err()
}
