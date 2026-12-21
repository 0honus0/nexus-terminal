//go:build cgo && !android

// Package native loads trusted Nexus C ABI plugins. They execute with the
// host's privileges. Closing a library retires its API, not the mapped image.
package native

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"

	"github.com/google/uuid"
	"golang.org/x/sys/unix"
)

var errClosed = errors.New("NATIVE_CLOSED")

// Directory is a dedicated shadow directory, separate from installed packages.
type Loader struct {
	Directory string

	mu      sync.Mutex
	lock    *os.File
	active  sync.Map // *Library -> struct{}
	retired atomic.Bool

	// Close may run while Open holds mu. Never hold idleMu during plugin calls.
	idleMu sync.Mutex
	idle   map[string][]*image
}

func (s *Loader) Pending() bool {
	s.idleMu.Lock()
	defer s.idleMu.Unlock()
	return s.retired.Load() || len(s.idle) != 0
}

func (s *Loader) put(img *image) {
	s.idleMu.Lock()
	defer s.idleMu.Unlock()
	// Registry changes are serialized. One active and one staged instance can
	// coexist, and disabling a plugin can leave both mappings idle.
	if len(s.idle[img.digest]) < 2 {
		s.idle[img.digest] = append(s.idle[img.digest], img)
	} else {
		s.retired.Store(true)
	}
}

func (s *Loader) take(digest string) *image {
	s.idleMu.Lock()
	defer s.idleMu.Unlock()
	list := s.idle[digest]
	n := len(list)
	if n == 0 {
		return nil
	}
	if n == 1 {
		delete(s.idle, digest)
	} else {
		s.idle[digest] = list[:n-1]
	}
	return list[n-1]
}

func (s *Loader) Init(ctx context.Context) error {
	if !Supported() {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.lock != nil || s.Directory == "" {
		return errors.New("NATIVE_DIRECTORY_INVALID")
	}
	dir, err := filepath.Abs(s.Directory)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file, err := os.OpenFile(dir, syscall.O_NOFOLLOW|syscall.O_DIRECTORY, 0)
	if err != nil {
		return err
	}
	defer func() {
		if s.lock == nil {
			file.Close()
		}
	}()
	if err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return errors.New("NATIVE_DIRECTORY_BUSY")
	}
	files, err := file.ReadDir(-1)
	if err != nil {
		return err
	}
	for _, entry := range files {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := entry.Name()
		id, err := uuid.Parse(strings.TrimSuffix(strings.TrimPrefix(name, "nx-"), ".so"))
		if err != nil || id.Version() != 4 || name != "nx-"+id.String()+".so" || !entry.Type().IsRegular() {
			continue
		}
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			return err
		}
	}
	s.idleMu.Lock()
	s.idle = make(map[string][]*image)
	s.idleMu.Unlock()
	s.lock = file
	return nil
}

func (s *Loader) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lock != nil {
		s.active.Range(func(key, _ any) bool {
			key.(*Library).Close()
			return true
		})
		s.idleMu.Lock()
		if len(s.idle) > 0 {
			s.retired.Store(true)
		}
		s.idle = nil
		s.idleMu.Unlock()
		s.lock.Close()
		s.lock = nil
	}
}

func (s *Loader) Open(ctx context.Context, source Source, callback func(string, []byte) ([]byte, error)) (*Library, error) {
	if !Supported() {
		return nil, errors.New("NATIVE_UNSUPPORTED")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lock == nil {
		return nil, errClosed
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	img := s.take(source.SHA256)
	if img == nil {
		// Every distinct mapping needs a unique path, including the second
		// slot used while staging a replacement for a live instance.
		path := filepath.Join(s.lock.Name(), "nx-"+uuid.NewString()+".so")
		if err := copyImage(ctx, source, path); err != nil {
			return nil, err
		}
		img = &image{digest: source.SHA256}
		mapped, err := img.load(path)
		if err != nil {
			if mapped {
				s.retired.Store(true)
			} else {
				_ = os.Remove(path)
			}
			return nil, err
		}
	}
	lib := &Library{loader: s, image: img, callback: callback}
	if err := lib.init(); err != nil {
		s.retired.Store(true)
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		lib.Discard()
		return nil, err
	}
	s.active.Store(lib, struct{}{})
	return lib, nil
}

func copyImage(ctx context.Context, source Source, path string) error {
	in, err := os.OpenFile(source.Path, syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 128<<20 {
		return errors.New("NATIVE_IMAGE_INVALID")
	}
	out, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0400)
	if err != nil {
		return err
	}
	// A reflink has a distinct inode for dlopen and shares unchanged disk
	// blocks on supporting filesystems. A hard link would reuse a mapped image.
	// Bind the mapping to the digest verified by the store, including when
	// the source was replaced between validation and copying.
	hash := sha256.New()
	var n int64
	if unix.IoctlFileClone(int(out.Fd()), int(in.Fd())) != nil {
		n, err = io.Copy(io.MultiWriter(out, hash), io.LimitReader(in, info.Size()+1))
	} else {
		n, err = io.Copy(hash, io.LimitReader(out, info.Size()+1))
	}
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err == nil && (n != info.Size() || hex.EncodeToString(hash.Sum(nil)) != source.SHA256) {
		err = errors.New("NATIVE_IMAGE_INVALID")
	}
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		_ = os.Remove(path)
	}
	return err
}
