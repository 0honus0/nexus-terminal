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
	if dir == "backend/internal/system/auth/login" {
		return "system/auth/login"
	}
	if dir == "backend" {
		return dir
	}
	if dir == "backend/internal/hostapi" {
		return "hostapi"
	}
	relative := strings.TrimPrefix(dir, "backend/internal/")
	if strings.HasSuffix(relative, "/api") {
		return relative
	}
	group, rest, _ := strings.Cut(relative, "/")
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
	if strings.HasSuffix(from, "/api") {
		return from == "plugin/registry/api" && to == "plugin/catalog"
	}
	if strings.HasSuffix(to, "/api") {
		if from == strings.TrimSuffix(to, "/api") || from == "hostapi" || strings.HasPrefix(from, "app/") {
			return true
		}
		switch from {
		case "plugin/registry":
			return to == "plugin/runtime/api" || to == "plugin/store/api"
		case "plugin/loader", "plugin/entries":
			return to == "plugin/registry/api"
		case "plugin/runtime":
			return to == "plugin/store/api"
		}
		return false
	}
	if strings.HasPrefix(from, "infra/") || from == "system/auth/login" {
		return false
	}
	if from == "hostapi" {
		return false
	}
	if strings.HasPrefix(from, "app/") {
		return to == "hostapi" || to == "plugin/builtin" || to == "plugin/catalog"
	}
	if to == "hostapi" {
		switch from {
		case "plugin/builtin", "plugin/runtime", "plugin/loader":
			return true
		}
		return false
	}
	if strings.HasPrefix(to, "infra/") {
		return true
	}
	if from == "backend" {
		return to == "plugin/loader" || strings.HasPrefix(to, "system/")
	}
	if to == "system/auth/login" {
		return from == "system/module" || from == "system/auth" || strings.HasPrefix(from, "plugin/")
	}
	if strings.HasPrefix(from, "system/") {
		return to == "system/module"
	}
	if strings.HasPrefix(to, "system/") {
		return true
	}
	switch from {
	case "plugin/loader":
		return strings.HasPrefix(to, "app/") || strings.HasPrefix(to, "plugin/")
	case "plugin/builtin":
		return false
	case "plugin/registry":
		return to == "plugin/assets" || to == "plugin/runtime" || to == "plugin/catalog"
	case "plugin/runtime":
		return to == "plugin/catalog" || to == "plugin/native" || to == "plugin/store"
	case "plugin/store":
		return to == "plugin/catalog"
	case "plugin/entries":
		return to == "plugin/assets"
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
			if from != "hostapi" && (owner == "" || (group != "app" && group != "plugin" && group != "system" && group != "infra")) {
				t.Errorf("%s: expected backend/internal/hostapi or backend/internal/{infra,app,plugin,system}/<module>", name)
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
				if strings.HasPrefix(to, "app/") && from != to && (name != "backend/internal/plugin/loader/linked_gen.go" || n.Name == nil || n.Name.Name != "_") {
					t.Errorf("%s: applications must self-register", name)
				}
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
					if from != "app/"+match[1] {
						t.Errorf("%s: plugin identity %s does not belong here", files.Position(n.Pos()), match[0])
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
