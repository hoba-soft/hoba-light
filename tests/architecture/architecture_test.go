package architecture

import (
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Check production imports so test fixtures can compose both components without
// allowing either executable to acquire the other's implementation.
func TestComponentBoundaries(t *testing.T) {
	const prefix = "github.com/hoba-soft/hoba-light/internal/"
	shared := []string{"model", "objectapi", "config", "atomicfile", "objectcrypto", "display", "buildinfo"}
	for component, allowed := range map[string][]string{
		"agent":        append(shared, "sourceplugin", "exclude"),
		"storage":      shared,
		"config":       {"exclude", "model", "objectapi", "objectcrypto"},
		"sourceplugin": {"exclude", "model"},
		"exclude":      nil,
		"model":        nil,
		"objectapi":    nil,
		"atomicfile":   nil,
		"objectcrypto": nil,
		"display":      nil,
		"buildinfo":    nil,
	} {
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
				if slices.Contains(allowed, dep) {
					continue
				}
				t.Errorf("%s/%s crosses component boundary: %s", component, name, path)
			}
		}
	}
}

// Both hobalight and hobalight-agent intentionally embed storage via
// cmd/internal/client for local backups. Storage itself must stay independent.
func TestCommandDependencies(t *testing.T) {
	const prefix = "github.com/hoba-soft/hoba-light/"
	for _, tc := range []struct {
		command             string
		required, forbidden []string
	}{
		{"hobalight", []string{"agent", "storage", "sourceplugin"}, nil},
		{"hobalight-agent", []string{"agent", "storage", "sourceplugin"}, nil},
		{"hobalight-storage", []string{"storage"}, []string{"agent", "sourceplugin"}},
		{"hobalight-plugin-fs", []string{"sourceplugin"}, []string{"agent", "storage", "config", "objectapi", "objectcrypto"}},
	} {
		t.Run(tc.command, func(t *testing.T) {
			cmd := exec.Command("go", "list", "-deps", "./cmd/"+tc.command)
			cmd.Dir = filepath.Join("..", "..")
			output, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("go list: %v\n%s", err, output)
			}
			deps := strings.Fields(string(output))
			for _, dep := range tc.required {
				if !slices.Contains(deps, prefix+"internal/"+dep) {
					t.Errorf("missing dependency %s", dep)
				}
			}
			for _, dep := range tc.forbidden {
				if slices.Contains(deps, prefix+"internal/"+dep) {
					t.Errorf("unexpected dependency %s", dep)
				}
			}
		})
	}
}
