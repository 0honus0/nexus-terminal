//go:build bundled

package backend

import (
	"embed"
	"io/fs"
)

//go:embed all:dist/bundle
var bundle embed.FS

// StaticFiles serves the compressed production build without extracting it.
func StaticFiles() fs.FS {
	files, err := fs.Sub(bundle, "dist/bundle")
	if err != nil {
		panic(err)
	}
	return files
}
