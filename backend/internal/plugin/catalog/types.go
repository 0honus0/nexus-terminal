// Package catalog owns repository metadata and read-only install planning.
package catalog

import (
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/0honus0/nexus-terminal/backend/internal/platform/auth"
	"github.com/Masterminds/semver/v3"
	"github.com/google/uuid"
)

type Repository struct {
	ID       string `json:"id"`
	URL      string `json:"url"`
	Label    string `json:"label"`
	Official bool   `json:"official"`
}

type Source struct {
	Kind         string `json:"kind"`
	RepositoryID string `json:"repositoryId,omitempty"`
	PluginID     string `json:"pluginId,omitempty"`
	Version      string `json:"version,omitempty"`
}

type Manifest struct {
	Name             string            `json:"name"`
	Version          string            `json:"version"`
	Type             string            `json:"type"`
	DisplayName      string            `json:"displayName,omitempty"`
	Description      string            `json:"description,omitempty"`
	PeerDependencies map[string]string `json:"peerDependencies"`
	Nexus            Nexus             `json:"nexus"`
}

type Nexus struct {
	Kind             string                 `json:"kind"`
	Icon             string                 `json:"icon,omitempty"`
	Entry            Entry                  `json:"entry"`
	DependsOn        map[string]string      `json:"dependsOn,omitempty"`
	OptionalServices map[string]string      `json:"optionalServices,omitempty"`
	I18n             map[string]Translation `json:"i18n,omitempty"`
	Mandatory        bool                   `json:"mandatory,omitempty"`
	RequiredFor      []string               `json:"requiredFor,omitempty"`
	Login            *auth.LoginSpec        `json:"login,omitempty"`
	Prelogin         bool                   `json:"prelogin,omitempty"`
}

type Entry struct {
	Frontend string `json:"frontend,omitempty"`
	Backend  string `json:"backend,omitempty"`
}

type Translation struct {
	DisplayName string `json:"displayName,omitempty"`
	Description string `json:"description,omitempty"`
}

type Platform struct {
	OS   string `json:"os"`
	Arch string `json:"arch"`
	Libc string `json:"libc,omitempty"`
	Node string `json:"node,omitempty"`
	ABI  string `json:"abi,omitempty"`
}

type Distribution struct {
	Tarball   string    `json:"tarball"`
	Integrity string    `json:"integrity,omitempty"`
	Platform  *Platform `json:"platform,omitempty"`
}

type Plugin struct {
	ID       string    `json:"id"`
	Versions []Release `json:"versions"`
}

type Release struct {
	Package       Manifest       `json:"package"`
	Distributions []Distribution `json:"distributions"`
	RepositoryID  string         `json:"repositoryId"`
}

type Plan struct {
	OptionalServices []string `json:"optionalServices,omitempty"`
	Target           Source   `json:"target"`
	Steps            []Step   `json:"steps"`
	Blockers         []Issue  `json:"blockers"`
	Affected         []string `json:"affected,omitempty"`
}

type Step struct {
	Package      Manifest      `json:"package"`
	Source       Source        `json:"source"`
	Repository   *Repository   `json:"repository,omitempty"`
	Distribution *Distribution `json:"distribution,omitempty"`
	Action       string        `json:"action"`
	Enabled      bool          `json:"enabled"`
	Previous     *Previous     `json:"previous,omitempty"`
}

type Previous struct {
	Source   Source `json:"source"`
	Version  string `json:"version"`
	Enabled  bool   `json:"enabled"`
	Revision string `json:"revision"`
}

type Installed struct {
	Package Manifest
	Previous
	// Transient activation state is not part of the package inventory revision.
	StartFailed bool `json:"-"`
}

type Issue struct {
	Code          string   `json:"code"`
	PluginID      string   `json:"pluginId"`
	Required      string   `json:"required,omitempty"`
	Actual        string   `json:"actual,omitempty"`
	RepositoryIDs []string `json:"repositoryIds,omitempty"`
	Path          []string `json:"path,omitempty"`
}

var (
	packageName = regexp.MustCompile(`^(@[a-z0-9._-]+/[a-z0-9_-]|[a-z0-9])[a-z0-9._-]*$`)
	iconName    = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)
	abiName     = regexp.MustCompile(`^[0-9]+$`)
	errInvalid  = errors.New("invalid plugin catalog")
)

func ValidName(name string) bool {
	// 与浏览器 validate-npm-package-name 的保留名称一致。
	switch name {
	case "node_modules", "favicon.ico", "assert", "async_hooks", "buffer", "child_process", "cluster", "console",
		"constants", "crypto", "dgram", "diagnostics_channel", "dns", "domain", "events", "fs", "http", "http2",
		"https", "inspector", "module", "net", "os", "path", "perf_hooks", "process", "punycode", "querystring",
		"readline", "repl", "stream", "string_decoder", "sys", "timers", "tls", "trace_events", "tty", "url",
		"util", "v8", "vm", "wasi", "worker_threads", "zlib":
		return false
	}
	return len(name) <= 214 && packageName.MatchString(name)
}

func ValidSource(s Source) bool {
	return s.Kind == "repository" && ValidRepositoryID(s.RepositoryID) && ValidName(s.PluginID) && ValidVersion(s.Version)
}

func ValidRepositoryID(s string) bool {
	return len(s) == 36 && uuid.Validate(s) == nil
}

// ValidVersion checks a plugin release version against the browser contract.
func ValidVersion(v string) bool {
	if len(v) > 256 {
		return false
	}
	ver, err := semver.StrictNewVersion(v)
	// 浏览器 npm semver 和 JSON 数字都以安全整数为上限。
	const safe = 1<<53 - 1
	return err == nil && ver.Major() <= safe && ver.Minor() <= safe && ver.Patch() <= safe
}

func validLabel(label string) bool {
	// 目录使用与浏览器相同的 UTF-16 单元计数，超长标签不必整串转码。
	units := 0
	for _, r := range label {
		units += utf16.RuneLen(r)
		if units > 128 {
			return false
		}
	}
	return label == strings.TrimSpace(label)
}

// Masterminds 和浏览器的 npm semver 语法不同。约束交给库解析，
// 目录入口额外排除 npm 不接受的比较符、混合连字符范围和宽松版本号。
func validRange(constraint string) bool {
	if constraint == "" || constraint != strings.TrimSpace(constraint) ||
		strings.ContainsAny(constraint, "!,") || strings.Contains(constraint, "=>") || strings.Contains(constraint, "=<") {
		return false
	}
	if _, err := semver.NewConstraint(constraint); err != nil {
		return false
	}
	for group := range strings.SplitSeq(constraint, "||") {
		terms := strings.Fields(group)
		if slices.Contains(terms, "-") && (len(terms) != 3 || terms[1] != "-") {
			return false
		}
		for _, term := range terms {
			value := strings.TrimPrefix(strings.TrimLeft(term, "<>=~^"), "v")
			if term != "-" && value != "" && !validRangeVersion(value) {
				return false
			}
		}
	}
	return true
}

func validRangeVersion(value string) bool {
	if suffix := strings.IndexAny(value, "-+"); suffix >= 0 {
		if !ValidVersion(value) {
			return false
		}
		value = value[:suffix]
	}
	// 部分版本允许末尾通配符。npm 展开范围时还要为上界保留一次递增。
	wildcard := false
	for part := range strings.SplitSeq(value, ".") {
		if part == "*" || part == "x" || part == "X" {
			wildcard = true
			continue
		}
		n, err := strconv.ParseUint(part, 10, 53)
		if wildcard || err != nil || n == 1<<53-1 || len(part) > 1 && part[0] == '0' {
			return false
		}
	}
	return true
}

func (m Manifest) Validate() error {
	n := m.Nexus
	if n.Prelogin && n.Entry.Frontend == "" {
		return errInvalid
	}
	if n.Login != nil && (!n.Login.Valid() || n.Entry.Frontend == "" || n.Entry.Backend == "" || n.Prelogin) {
		return errInvalid
	}
	if !ValidName(m.Name) || !ValidVersion(m.Version) || m.Type != "module" || !validLabel(m.DisplayName) ||
		(n.Kind != "application" && n.Kind != "extension") || (n.Entry.Backend == "" && n.Entry.Frontend == "") ||
		(n.Icon != "" && (len(n.Icon) > 64 || !iconName.MatchString(n.Icon))) ||
		!validRange(m.PeerDependencies["nexus-terminal"]) {
		return errInvalid
	}
	for _, translation := range n.I18n {
		if !validLabel(translation.DisplayName) {
			return errInvalid
		}
	}
	for id, constraint := range n.DependsOn {
		if !ValidName(id) || id == m.Name || !validRange(constraint) {
			return errInvalid
		}
	}
	// Browser services do not add installation edges or grant backend access.
	for id, constraint := range n.OptionalServices {
		if _, required := n.DependsOn[id]; required || n.Entry.Frontend == "" || !ValidName(id) || id == m.Name || !validRange(constraint) {
			return errInvalid
		}
	}
	for _, owner := range n.RequiredFor {
		if owner == "" {
			return errInvalid
		}
	}
	return nil
}

func RepositoryURL(raw string) (*url.URL, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, false
	}
	u.Host = strings.ToLower(u.Host)
	if u.Path == "" {
		u.Path = "/"
	}
	return u, true
}

func Validate(items []Plugin) error {
	if items == nil {
		return errInvalid
	}
	seen := make(map[string]bool)
	for _, p := range items {
		if !ValidName(p.ID) || seen[p.ID] || p.Versions == nil {
			return errInvalid
		}
		seen[p.ID] = true
		versions := make(map[string]bool)
		for _, r := range p.Versions {
			key, _, _ := strings.Cut(r.Package.Version, "+")
			if versions[key] || !r.ValidFor(p.ID) {
				return errInvalid
			}
			versions[key] = true
		}
	}
	return nil
}

// ValidFor also validates a single cached release independently of its siblings.
func (r Release) ValidFor(id string) bool {
	if r.Package.Name != id || r.Package.Validate() != nil || r.Distributions == nil {
		return false
	}
	for _, d := range r.Distributions {
		if _, ok := RepositoryURL(d.Tarball); !ok {
			return false
		}
		if t := d.Platform; t != nil && (t.OS == "" || t.Arch == "" ||
			(t.Libc != "" && t.Libc != "musl" && t.Libc != "glibc") ||
			(t.ABI != "" && !abiName.MatchString(t.ABI))) {
			return false
		}
	}
	return true
}
