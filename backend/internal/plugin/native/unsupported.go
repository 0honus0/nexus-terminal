//go:build !linux || android || !cgo

package native

import (
	"context"
	"errors"
)

type Loader struct{ Directory string }

type Library struct{}

func Supported() bool { return false }

func Matches(os, arch, libc, abi string) bool { return false }

func (*Loader) Init(context.Context) error { return nil }

func (*Loader) Close() {}

func (*Loader) Pending() bool { return false }

func (*Loader) Open(context.Context, Source, func(string, []byte) ([]byte, error)) (*Library, error) {
	return nil, errors.New("NATIVE_UNSUPPORTED")
}

func (*Library) Call(context.Context, string, []byte) ([]byte, error) {
	return nil, errors.New("NATIVE_UNSUPPORTED")
}

func (*Library) Close() {}

func (*Library) Discard() {}
