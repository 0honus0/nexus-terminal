package backend

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
)

type configuration struct {
	Host
	origin *url.URL
}

func (h Host) configure() (configuration, error) {
	origin, err := url.Parse(h.PublicOrigin)
	if err != nil || h.PublicOrigin != "" && (origin.Scheme != "http" && origin.Scheme != "https" || origin.Hostname() == "" || h.PublicOrigin != origin.Scheme+"://"+origin.Host) {
		return configuration{}, errors.New("PUBLIC_ORIGIN_INVALID")
	}
	if h.Directory == "" {
		return configuration{}, errors.New("DATA_DIRECTORY_REQUIRED")
	}
	dir, err := filepath.Abs(h.Directory)
	if err != nil {
		return configuration{}, err
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return configuration{}, err
	}
	// Protect the Node deployment from accidentally sharing a package directory.
	if _, e := os.Stat(filepath.Join(dir, "nexus.sqlite")); !errors.Is(e, os.ErrNotExist) {
		return configuration{}, errors.New("DATA_DIRECTORY_IN_USE")
	}

	h.Directory = dir
	return configuration{Host: h, origin: origin}, nil
}
