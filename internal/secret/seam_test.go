package secret

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// OpenInMemory, Seed and Trust are test seams, and a seam with a production caller is
// not a seam -- it is a way to hand this package a credential store nobody
// audited. The rail is asserted rather than reviewed, the same way
// TestTheExecuteHalfIsReachableFromExactlyOnePlace asserts the TUI's.
func TestNoProductionCodeOpensAnInMemoryVault(t *testing.T) {
	seams := map[string]bool{"OpenInMemory": true, "Seed": true, "Trust": true}
	root := filepath.Join("..", "..")
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			switch d.Name() {
			case "vendor", ".git", "testdata":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, perr := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if perr != nil {
			return nil
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			switch fn := call.Fun.(type) {
			case *ast.SelectorExpr:
				if id, ok := fn.X.(*ast.Ident); ok && id.Name == "secret" && seams[fn.Sel.Name] {
					t.Errorf("%s calls secret.%s, which is a test seam", path, fn.Sel.Name)
				}
			case *ast.Ident:
				// Inside this package itself.
				if seams[fn.Name] {
					t.Errorf("%s calls %s, which is a test seam", path, fn.Name)
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
