package catalog

import (
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"io/fs"
	"path"
	"runtime"
	"strings"

	"github.com/0honus0/nexus-terminal/internal/native"
)

// BrowserOnly reports whether the host can activate this package without a server runtime.
func (m Manifest) BrowserOnly() bool {
	return m.external() && m.Nexus.Entry.Frontend != "" && m.Nexus.Entry.Backend == ""
}

// Native identifies the shared library contract even when this build cannot load it.
func (m Manifest) Native() bool {
	if !m.external() || m.Nexus.Entry.Backend != "native/backend.so" {
		return false
	}
	if m.Nexus.Entry.Frontend == "" {
		return true
	}
	// 浏览器可访问入口所属目录，不能使该目录覆盖后端库。
	entry := strings.TrimPrefix(m.Nexus.Entry.Frontend, "./")
	dir, _, ok := strings.Cut(entry, "/")
	ext := strings.ToLower(path.Ext(entry))
	return ok && dir != "native" && fs.ValidPath(entry) && !strings.ContainsAny(entry, "\\:") &&
		(ext == ".js" || ext == ".mjs")
}

func (m Manifest) Supported() bool {
	return m.BrowserOnly() || (m.Native() && native.Supported())
}

// Matches keeps browser bundles platform-independent and requires an exact native target.
func (m Manifest) Matches(d Distribution) bool {
	if d.Platform == nil {
		return m.BrowserOnly()
	}
	return m.Native() && native.Supported() &&
		*d.Platform == (Platform{OS: "linux", Arch: runtime.GOARCH, Libc: "glibc", ABI: "1"})
}

// IntegrityDigest checks the single SRI value used in both planning and download.
func (d Distribution) IntegrityDigest() (algorithm string, digest []byte, ok bool) {
	algorithm, encoded, _ := strings.Cut(d.Integrity, "-")
	var size int
	switch algorithm {
	case "sha256":
		size = sha256.Size
	case "sha384":
		size = sha512.Size384
	case "sha512":
		size = sha512.Size
	default:
		return "", nil, false
	}
	if len(encoded) != base64.StdEncoding.EncodedLen(size) {
		return "", nil, false
	}
	digest, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || len(digest) != size {
		return "", nil, false
	}
	return algorithm, digest, true
}
