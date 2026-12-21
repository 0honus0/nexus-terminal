//go:build !bundled

package backend

import (
	"io/fs"
	"os"
)

// StaticFiles reads the local Vite build in development.
func StaticFiles() fs.FS {
	return os.DirFS("dist/frontend")
}
