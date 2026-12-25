package etchterminal_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const modulePrefix = "ekesti.dev/etch-terminal/"

// TestLayerImportDAG enforces the strict bottom-up tier boundaries of etch-terminal:
//   - vt: stdlib + VT backend (charm.land/cvt, github.com/charmbracelet/*); zero etch/limn/pty/view imports
//   - pty: vt + cross-platform PTY deps; zero etch/limn/view/cvt imports
//   - view: vt, pty + ekesti.dev/limn/* + public ekesti.dev/etch/* (never etch/internal/*, never charm.land/cvt)
//   - examples/*: vt, pty, view + ekesti.dev/limn/* + public ekesti.dev/etch/* (never etch/internal/*, never charm.land/cvt)
func TestLayerImportDAG(t *testing.T) {
	t.Parallel()

	allowed := map[string][]string{
		"vt":       {},
		"pty":      {"vt"},
		"view":     {"vt", "pty"},
		"examples": {"vt", "pty", "view"},
	}
	allowEtch := map[string]bool{
		"view":     true,
		"examples": true,
	}
	allowLimn := map[string]bool{
		"view":     true,
		"examples": true,
	}
	allowCVT := map[string]bool{
		"vt": true,
	}
	allowXPTY := map[string]bool{
		"pty": true,
	}

	fset := token.NewFileSet()
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if strings.HasPrefix(d.Name(), ".") || d.Name() == "testdata" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		parts := strings.Split(filepath.ToSlash(path), "/")
		if len(parts) < 2 {
			return nil
		}
		layer := parts[0]
		f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			t.Errorf("parse %s: %v", path, err)
			return nil
		}
		for _, imp := range f.Imports {
			impPath := strings.Trim(imp.Path.Value, `"`)
			if strings.HasPrefix(impPath, "ekesti.dev/etch/internal/") {
				t.Errorf("%s imports forbidden Etch internal package %q", path, impPath)
			}
			if impPath == "ekesti.dev/etch" || strings.HasPrefix(impPath, "ekesti.dev/etch/") {
				if !allowEtch[layer] {
					t.Errorf("%s (layer %q) must not import Etch package %q", path, layer, impPath)
				}
			}
			if impPath == "ekesti.dev/limn" || strings.HasPrefix(impPath, "ekesti.dev/limn/") {
				if !allowLimn[layer] {
					t.Errorf("%s (layer %q) must not import limn package %q", path, layer, impPath)
				}
			}
			if impPath == "charm.land/cvt" || strings.HasPrefix(impPath, "charm.land/cvt/") {
				if !allowCVT[layer] {
					t.Errorf("%s (layer %q) must not import VT backend %q directly (use vt package)", path, layer, impPath)
				}
			}
			if impPath == "github.com/charmbracelet/x/xpty" || strings.HasPrefix(impPath, "github.com/charmbracelet/x/xpty/") {
				if !allowXPTY[layer] {
					t.Errorf("%s (layer %q) must not import PTY backend %q directly (use pty package)", path, layer, impPath)
				}
			}
			if strings.HasPrefix(impPath, modulePrefix) {
				target := strings.Split(strings.TrimPrefix(impPath, modulePrefix), "/")[0]
				if target == layer {
					continue
				}
				if rules, ok := allowed[layer]; ok && !slices.Contains(rules, target) {
					t.Errorf("%s (layer %q) imports disallowed sibling/higher layer %q (%q)", path, layer, target, impPath)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("WalkDir: %v", err)
	}
}
