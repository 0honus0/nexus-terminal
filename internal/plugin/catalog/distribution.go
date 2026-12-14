package catalog

import (
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"io/fs"
	"path"
	"runtime"
	"strings"
	"unicode"

	"github.com/0honus0/nexus-terminal/internal/platform/policy"
	"github.com/0honus0/nexus-terminal/internal/plugin/native"
)

// ValidPackagePath is shared by install planning, archive extraction and asset serving.
func ValidPackagePath(name string) bool {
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

// FrontendPath returns the package-relative path used to extract and serve the module.
func (m Manifest) FrontendPath() string {
	return strings.TrimPrefix(m.Nexus.Entry.Frontend, "./")
}

func validFrontend(entry string) bool {
	ext := strings.ToLower(path.Ext(entry))
	return (ext == ".js" || ext == ".mjs") && ValidPackagePath(entry)
}

// BrowserOnly also permits a single module at the package root.
func (m Manifest) BrowserOnly() bool {
	return !m.Nexus.AuthMethods && m.Nexus.Entry.Backend == "" && validFrontend(m.FrontendPath())
}

// ValidInstalledEntry checks only the stored layout. A revoked login grant
// must leave the package visible for removal without authorizing activation.
func (m Manifest) ValidInstalledEntry() bool {
	return m.BrowserOnly() || m.nativeEntry()
}

// Native requires a currently authorized library, independent of platform support.
func (m Manifest) Native() bool {
	if m.Nexus.AuthMethods {
		if _, allowed := policy.LoginFor(m.Name); !allowed {
			return false
		}
	}
	return m.nativeEntry()
}

func (m Manifest) nativeEntry() bool {
	if m.Nexus.Entry.Backend != "native/backend.so" {
		return false
	}
	if m.Nexus.Entry.Frontend == "" {
		return !m.Nexus.AuthMethods
	}
	// 浏览器可访问入口所属目录，不能使该目录覆盖后端库。
	entry := m.FrontendPath()
	dir, _, ok := strings.Cut(entry, "/")
	return ok && dir != "native" && validFrontend(entry)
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
