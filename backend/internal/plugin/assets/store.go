// Package assets owns installed plugin files and active browser URLs.
package assets

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/0honus0/nexus-terminal/backend/internal/plugin/catalog"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/native"
	"github.com/google/uuid"
)

const stagingPrefix = ".staging-"

var (
	ErrMissing  = errors.New("plugin package missing")
	ErrPackage  = errors.New("invalid plugin package")
	ErrIdentity = errors.New("plugin package identity mismatch")
	ErrFetch    = errors.New("plugin package download failed")
	ErrFrontend = errors.New("invalid plugin frontend")
)

// Store is initialized once. The market serializes installation and garbage collection.
type Store struct {
	Directory string

	mu        sync.Mutex
	root      *os.Root
	ctx       context.Context
	cancel    context.CancelFunc
	preparing sync.WaitGroup
	active    map[string]*Entry
}

// Entry holds the private browser root until the market commits a staged revision.
type Entry struct {
	path       string
	key        string
	revision   string
	singleFile string
	root       *os.Root
	ctx        context.Context
	cancel     context.CancelFunc
}

func (s *Store) Init(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.MkdirAll(s.Directory, 0700); err != nil {
		return err
	}
	base, err := filepath.Abs(s.Directory)
	if err != nil {
		return err
	}
	base, err = filepath.EvalSymlinks(base)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return err
	}
	s.root = root
	s.ctx, s.cancel = context.WithCancel(context.Background())
	s.active = make(map[string]*Entry)
	return nil
}

func (s *Store) Close() {
	s.mu.Lock()
	if s.root == nil {
		s.mu.Unlock()
		return
	}
	s.cancel()
	for id, entry := range s.active {
		entry.Close()
		delete(s.active, id)
	}
	s.mu.Unlock()
	s.preparing.Wait()
	s.root.Close()
}

// Prepare returns an opaque key. The marketplace persists it only after the
// entire plan succeeds. Temporary and uncommitted bundles are collected on boot.
func (s *Store) Prepare(ctx context.Context, manifest catalog.Manifest, dist catalog.Distribution) (string, error) {
	if manifest.Validate() != nil || !manifest.Matches(dist) {
		return "", ErrPackage
	}
	s.mu.Lock()
	if s.ctx.Err() != nil {
		s.mu.Unlock()
		return "", context.Canceled
	}
	s.preparing.Add(1)
	s.mu.Unlock()
	defer s.preparing.Done()

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	defer context.AfterFunc(s.ctx, cancel)()

	key := uuid.NewString()
	stage := stagingPrefix + key
	if err := s.root.Mkdir(stage, 0700); err != nil {
		return "", err
	}
	defer s.root.RemoveAll(stage)
	dir, err := s.root.OpenRoot(stage)
	if err != nil {
		return "", err
	}
	digest := sha256.New()
	err = install(ctx, dir, manifest, dist, digest)
	dir.Close()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx.Err() != nil {
		return "", context.Canceled
	}
	// Bind the native digest to the installation record, outside the bundle.
	if manifest.Native() {
		key += "." + hex.EncodeToString(digest.Sum(nil))
	}
	if err := s.root.Rename(stage, key); err != nil {
		return "", err
	}
	return key, nil
}

// Stage opens a candidate without withdrawing the active browser entry.
// Call Close on rollback or transfer ownership with Activate after commit.
func (s *Store) Stage(key string, manifest catalog.Manifest) (*Entry, error) {
	if manifest.Nexus.Entry.Frontend == "" {
		return nil, ErrFrontend
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	dir, err := s.openPackage(key, manifest)
	if err != nil {
		return nil, err
	}
	defer dir.Close()

	entry := manifest.FrontendPath()
	base := path.Dir(entry)
	root, err := dir.OpenRoot(filepath.FromSlash(base))
	if err != nil {
		return nil, ErrFrontend
	}
	sum := sha256.Sum256([]byte(uuid.NewString()))
	item := &Entry{key: key, revision: hex.EncodeToString(sum[:]), root: root}
	if base == "." {
		item.singleFile = entry
	}
	item.ctx, item.cancel = context.WithCancel(s.ctx)
	item.path = url.QueryEscape(manifest.Name) + "/" + item.revision + "/" + url.PathEscape(path.Base(entry))
	return item, nil
}

// Path returns the escaped path relative to the frontend route.
func (e *Entry) Path() string { return e.path }

func (e *Entry) Revision() string { return e.revision }

func (e *Entry) Close() {
	e.cancel()
	e.root.Close()
}

// Activate swaps the current entry, or disables it when entry is nil.
func (s *Store) Activate(pluginID string, entry *Entry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if old := s.active[pluginID]; old != nil {
		if old == entry {
			return
		}
		delete(s.active, pluginID)
		old.Close()
	}
	if entry != nil {
		if s.ctx.Err() != nil {
			entry.Close()
			return
		}
		s.active[pluginID] = entry
	}
}

func validKey(key string) bool {
	name, digest, native := strings.Cut(key, ".")
	id, err := uuid.Parse(name)
	if err != nil || id.Version() != 4 || id.String() != name {
		return false
	}
	if !native {
		return true
	}
	if len(digest) != sha256.Size*2 {
		return false
	}
	_, err = hex.DecodeString(digest)
	return err == nil
}

func (s *Store) openPackage(key string, manifest catalog.Manifest) (*os.Root, error) {
	if !validKey(key) || !validManifest(manifest) || strings.Contains(key, ".") != manifest.Native() || s.ctx.Err() != nil {
		return nil, ErrPackage
	}
	info, err := s.root.Lstat(key)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrMissing
	}
	if err != nil || !info.IsDir() {
		return nil, ErrPackage
	}
	dir, err := s.root.OpenRoot(key)
	if err != nil {
		return nil, ErrPackage
	}
	if err := verifyPackage(dir, manifest); err != nil {
		dir.Close()
		return nil, err
	}
	return dir, nil
}

// BackendSource verifies the installed library against the digest kept in the
// marketplace database. The market serializes loading with package removal.
func (s *Store) BackendSource(key string, manifest catalog.Manifest) (native.Source, error) {
	if !manifest.Native() {
		return native.Source{}, ErrPackage
	}
	s.mu.Lock()
	dir, err := s.openPackage(key, manifest)
	s.mu.Unlock()
	if err != nil {
		return native.Source{}, err
	}
	defer dir.Close()
	name := filepath.FromSlash(manifest.Nexus.Entry.Backend)
	file, err := dir.Open(name)
	if err != nil {
		return native.Source{}, ErrPackage
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxArchive || info.Mode().Perm()&0222 != 0 {
		return native.Source{}, ErrPackage
	}
	sum := sha256.New()
	_, expected, _ := strings.Cut(key, ".")
	n, err := io.Copy(sum, io.LimitReader(file, maxArchive+1))
	if err != nil || n != info.Size() || hex.EncodeToString(sum.Sum(nil)) != expected {
		return native.Source{}, ErrPackage
	}

	filename := filepath.Join(s.root.Name(), key, name)
	current, err := os.Lstat(filename)
	if err != nil || !os.SameFile(info, current) {
		return native.Source{}, ErrPackage
	}
	return native.Source{Path: filename, SHA256: expected}, nil
}

func (s *Store) Remove(key string) error {
	if !validKey(key) {
		return ErrPackage
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, item := range s.active {
		if item.key == key {
			return ErrPackage
		}
	}
	return s.root.RemoveAll(key)
}

// Collect only touches directories created by Prepare, never caller-provided paths.
func (s *Store) Collect(ctx context.Context, keys []string) error {
	keep := make(map[string]bool, len(keys))
	for _, key := range keys {
		keep[key] = true
	}
	entries, err := fs.ReadDir(s.root.FS(), ".")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := entry.Name()
		if !entry.IsDir() || keep[name] || !validKey(strings.TrimPrefix(name, stagingPrefix)) {
			continue
		}
		if err := s.root.RemoveAll(name); err != nil {
			return err
		}
	}
	return nil
}

func validManifest(pkg catalog.Manifest) bool {
	return pkg.Validate() == nil && pkg.Supported()
}

func verifyPackage(dir *os.Root, want catalog.Manifest) error {
	info, err := dir.Lstat("package.json")
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxManifest {
		return ErrPackage
	}
	raw, err := dir.ReadFile("package.json")
	var got catalog.Manifest
	if err != nil || json.Unmarshal(raw, &got) != nil || !validManifest(got) {
		return ErrPackage
	}
	// Compare the catalog fields, ignoring package manager metadata. The
	// normalized JSON also treats omitted optional lists and empty lists alike.
	actual, _ := json.Marshal(got)
	expected, _ := json.Marshal(want)
	if !bytes.Equal(actual, expected) {
		return ErrIdentity
	}
	if got.Native() && !regularEntry(dir, got.Nexus.Entry.Backend) {
		return ErrPackage
	}
	if got.Nexus.Entry.Frontend != "" && !regularEntry(dir, browserPath(got.FrontendPath())) {
		return ErrFrontend
	}
	return nil
}

// Do not follow directory links when separating the browser and native roots.
func regularEntry(dir *os.Root, name string) bool {
	local := filepath.FromSlash(name)
	for base := filepath.Dir(local); base != "."; base = filepath.Dir(base) {
		info, err := dir.Lstat(base)
		if err != nil || !info.IsDir() {
			return false
		}
	}
	info, err := dir.Lstat(local)
	return err == nil && info.Mode().IsRegular() && info.Size() > 0 && info.Size() <= maxArchive
}
