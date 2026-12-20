package backend_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/0honus0/nexus-terminal/backend"
)

// Group only modules with the same owner. Apply the same import rules to
// every file in a module, including OS-specific and cgo implementations.
func hostModule(dir string) string {
	if dir == "backend" {
		return dir
	}
	group, rest, _ := strings.Cut(strings.TrimPrefix(dir, "backend/internal/"), "/")
	name, _, _ := strings.Cut(rest, "/")
	return group + "/" + name
}

func allowsHostImport(from, to string) bool {
	if from == to {
		return true
	}
	if strings.HasPrefix(from, "cmd/") {
		return to == "backend"
	}
	if from == "backend" {
		return strings.HasPrefix(to, "app/") || strings.HasPrefix(to, "plugin/") || strings.HasPrefix(to, "platform/")
	}
	if strings.HasPrefix(to, "platform/") {
		return true
	}
	switch from {
	case "app/backup":
		return to == "app/settings" || to == "app/marketplace" || to == "plugin/runtime" || to == "plugin/catalog"
	case "app/marketplace":
		return to == "plugin/assets" || to == "plugin/runtime" || to == "plugin/catalog"
	case "plugin/native":
		return false
	case "plugin/catalog":
		return to == "plugin/native"
	}
	return strings.HasPrefix(from, "plugin/") && (to == "plugin/catalog" || to == "plugin/native")
}

func TestHostArchitecture(t *testing.T) {
	module := path.Dir(reflect.TypeFor[backend.Host]().PkgPath())
	pluginID := regexp.MustCompile(`(?:@|%40)nexus-terminal(?:/|%2[Ff])([a-z0-9._-]*)`)
	files := token.NewFileSet()
	// Parse source directly so OS-specific, cgo and bundled files are all checked.
	root := os.DirFS("..")
	err := fs.WalkDir(root, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if name == "backend/dist" || entry.Name() == "testdata" || entry.Name() == "vendor" ||
				name != "." && path.Dir(name) == "." && name != "cmd" && name != "backend" {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		source, err := fs.ReadFile(root, name)
		if err != nil {
			return err
		}
		file, err := parser.ParseFile(files, name, source, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		from := hostModule(path.Dir(name))
		if strings.HasPrefix(name, "cmd/") && !strings.HasPrefix(name, "cmd/nexus/") {
			t.Errorf("%s: process entry belongs in cmd/nexus", name)
		}
		if strings.HasPrefix(name, "backend/internal/") {
			group, owner, _ := strings.Cut(from, "/")
			if owner == "" || (group != "app" && group != "plugin" && group != "platform") {
				t.Errorf("%s: expected backend/internal/{app,plugin,platform}/<module>", name)
			}
		}
		for node := range ast.Preorder(file) {
			switch n := node.(type) {
			case *ast.ImportSpec:
				target, _ := strconv.Unquote(n.Path.Value)
				relative, local := strings.CutPrefix(target, module)
				if !local || relative != "" && !strings.HasPrefix(relative, "/") {
					continue
				}
				to := hostModule(path.Clean(strings.TrimPrefix(relative, "/")))
				if !allowsHostImport(from, to) {
					t.Errorf("%s: %s must not import %s", files.Position(n.Pos()), from, target)
				}
			case *ast.BasicLit:
				if n.Kind != token.STRING {
					continue
				}
				value, _ := strconv.Unquote(n.Value)
				if strings.HasPrefix(from, "plugin/") && strings.HasPrefix(value, "MARKETPLACE_") {
					t.Errorf("%s: map marketplace errors in the application", files.Position(n.Pos()))
				}
				for _, match := range pluginID.FindAllStringSubmatch(value, -1) {
					switch match[1] {
					case "marketplace", "settings", "backup":
						if from != "backend" && from != "app/"+match[1] {
							t.Errorf("%s: built-in identity %s belongs to its owner or host assembly", files.Position(n.Pos()), match[0])
						}
					default:
						t.Errorf("%s: external plugin ID %s does not belong in the host", files.Position(n.Pos()), match[0])
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
