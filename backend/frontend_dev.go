//go:build !bundled

package backend

import (
	"io/fs"
	"os"
)

// Frontend reads the local Vite build in development.
func Frontend() fs.FS {
	return os.DirFS("dist/frontend")
}
