package architecture

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Check production imports so test fixtures can compose both components without
// allowing either executable to acquire the other's implementation.
func TestComponentBoundaries(t *testing.T) {
	const prefix = "github.com/hoba-soft/hoba-light/internal/"
	for _, component := range []string{"agent", "storage", "model", "objectapi", "config", "atomicfile", "objectcrypto", "sourceplugin", "display", "buildinfo"} {
		root := filepath.Join("..", "..", "internal", component)
		entries, err := os.ReadDir(root)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			name := entry.Name()
			if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				continue
			}
			f, err := parser.ParseFile(token.NewFileSet(), filepath.Join(root, name), nil, parser.ImportsOnly)
			if err != nil {
				t.Fatal(err)
			}
			for _, imp := range f.Imports {
				path, err := strconv.Unquote(imp.Path.Value)
				if err != nil {
					t.Fatal(err)
				}
				if !strings.HasPrefix(path, prefix) {
					continue
				}
				dep := strings.TrimPrefix(path, prefix)
				if (component == "agent" || component == "storage") && (dep == "model" || dep == "objectapi" || dep == "config" || dep == "atomicfile" || dep == "objectcrypto" || dep == "display" || dep == "buildinfo") {
					continue
				}
				if component == "agent" && dep == "sourceplugin" || component == "sourceplugin" && (dep == "config" || dep == "model") {
					continue
				}
				if component == "config" && (dep == "model" || dep == "objectapi" || dep == "objectcrypto") {
					continue
				}
				t.Errorf("%s/%s crosses component boundary: %s", component, name, path)
			}
		}
	}
}
