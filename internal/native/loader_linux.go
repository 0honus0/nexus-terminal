//go:build cgo && !android

// Package native loads trusted Nexus C ABI plugins. They execute with the
// host's privileges. Closing a library retires its API, not the mapped image.
package native

import (
	"context"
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
	pending atomic.Bool
}

func (s *Loader) Pending() bool { return s.pending.Load() }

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
		s.lock.Close()
		s.lock = nil
	}
}

func (s *Loader) Open(ctx context.Context, source string, callback func(string, []byte) ([]byte, error)) (*Library, error) {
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
	// dlopen remembers paths, even after a file is replaced. Every activation
	// needs a unique name, including reactivation of the same build.
	path := filepath.Join(s.lock.Name(), "nx-"+uuid.NewString()+".so")
	if err := copyImage(ctx, source, path); err != nil {
		return nil, err
	}
	lib := &Library{loader: s, callback: callback}
	mapped, err := lib.open(path)
	if err != nil {
		if mapped {
			s.pending.Store(true)
		} else {
			_ = os.Remove(path)
		}
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		lib.Close()
		return nil, err
	}
	s.active.Store(lib, struct{}{})
	return lib, nil
}

func copyImage(ctx context.Context, source, path string) error {
	in, err := os.OpenFile(source, syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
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
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	// A reflink has a distinct inode for dlopen and shares unchanged disk
	// blocks on supporting filesystems. A hard link would reuse a mapped image.
	n := info.Size()
	if unix.IoctlFileClone(int(out.Fd()), int(in.Fd())) != nil {
		n, err = io.Copy(out, io.LimitReader(in, info.Size()+1))
	}
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err == nil && n != info.Size() {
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
