//go:build bundled

package backend

import (
	"embed"
	"io/fs"
)

//go:embed all:dist/bundle
var bundle embed.FS

// Frontend serves the compressed production build without extracting it.
func Frontend() fs.FS {
	files, err := fs.Sub(bundle, "dist/bundle")
	if err != nil {
		panic(err)
	}
	return files
}
