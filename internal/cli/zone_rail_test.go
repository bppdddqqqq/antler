package cli

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// Follow-up 8: time.Local is the whole process's, and a test assigning it
// changes the zone under every other test in the package. A test that needs
// a zone uses a seam (packListZone) instead.
func TestNoTestWritesTheProcessZone(t *testing.T) {
	fset := token.NewFileSet()
	var at []string
	// internal/ and pkg/ both hold packages whose tests run in this process
	// tree; packages moved to pkg/ must not slip out of the rail.
	for _, root := range []string{"..", filepath.Join("..", "..", "pkg")} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(path, "_test.go") {
				return nil
			}
			f, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return err
			}
			ast.Inspect(f, func(n ast.Node) bool {
				as, ok := n.(*ast.AssignStmt)
				if !ok {
					return true
				}
				for _, l := range as.Lhs {
					sel, ok := l.(*ast.SelectorExpr)
					if !ok {
						continue
					}
					if id, ok := sel.X.(*ast.Ident); ok && id.Name == "time" && sel.Sel.Name == "Local" {
						at = append(at, fset.Position(l.Pos()).String())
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
	if len(at) > 0 {
		t.Fatalf("a test assigns time.Local at %v; give the code under test a zone seam instead", at)
	}
}
