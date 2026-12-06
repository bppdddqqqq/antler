package config

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ForBound hands back the configuration it built the first time it is asked
// (ruling 12), the way it has always handed back c itself for the acting
// organisation. That is sound only while nothing outside this package writes
// through a *Config once Assemble has made it: a write into a memoised one
// would change it under every later caller that asks for the same
// organisation. So this walks the production code outside pkg/config
// and fails on an assignment, or an increment, whose target is reached
// through one -- an Env's Cfg field, a *config.Config parameter or variable,
// or a name holding what ForBound or Assemble returned. Rebinding the name
// itself (be.Cfg = c) is not a write through it, and is allowed.
//
// It is syntactic and says so: a slice or map copied out of a Config into a
// name of its own and then written through is beyond it.
func TestNothingOutsideConfigWritesThroughAConfiguration(t *testing.T) {
	// Every production tree, pkg/ included: a public package is as able to
	// write through a memoised configuration as the CLI is, and this
	// package's own skip is by its parent's name, so the walk exempts only it.
	var at []string
	for _, root := range []string{
		filepath.Join("..", "..", "internal"),
		filepath.Join("..", "..", "cmd"),
		filepath.Join("..", "..", "pkg"),
	} {
		at = append(at, configWritesUnder(t, root)...)
	}
	if len(at) > 0 {
		t.Fatalf("a configuration is written through outside pkg/config at %v; "+
			"ForBound's memo hands one pointer to every caller, so build what you need instead", at)
	}
}

// TestTheConfigWriteRailBites plants each shape the rail claims to see and
// requires it to report every one, so a rail that has stopped looking fails.
func TestTheConfigWriteRailBites(t *testing.T) {
	dir := t.TempDir()
	planted := `package planted

import "example.invalid/pkg/config"

type Env struct{ Cfg *config.Config }

func viaField(e *Env)                { e.Cfg.MaxChars = 1 }
func viaParam(c *config.Config)      { c.Resolution.Roles["code"] = config.Source{} }
func viaBound(c *config.Config)      { bc, _ := c.ForBound("o"); bc.Description = "x" }
func viaVar()                        { var c *config.Config; c.MaxChars++ }
func viaAssemble()                   { c, _ := config.Assemble(config.ResolveInput{}); c.Targets = nil }
func allowed(e *Env, c *config.Config) { e.Cfg = c }
`
	if err := os.WriteFile(filepath.Join(dir, "planted.go"), []byte(planted), 0o600); err != nil {
		t.Fatal(err)
	}
	at := configWritesUnder(t, dir)
	if len(at) != 5 {
		t.Fatalf("the rail reported %d writes, want the 5 planted: %v", len(at), at)
	}
	for _, line := range []string{":7:", ":8:", ":9:", ":10:", ":11:"} {
		found := false
		for _, a := range at {
			found = found || strings.Contains(a, line)
		}
		if !found {
			t.Errorf("the planted write on line %s went unreported: %v", line, at)
		}
	}
}

// configWritesUnder is every write through a configuration in the
// non-test Go files under root, pkg/config's own excepted.
func configWritesUnder(t *testing.T, root string) []string {
	t.Helper()
	fset := token.NewFileSet()
	var at []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if base := d.Name(); base == "testdata" || base == "vendor" ||
				(base == "config" && filepath.Base(filepath.Dir(path)) == "pkg") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			var typ *ast.FuncType
			var body *ast.BlockStmt
			switch fn := n.(type) {
			case *ast.FuncDecl:
				typ, body = fn.Type, fn.Body
			case *ast.FuncLit:
				typ, body = fn.Type, fn.Body
			default:
				return true
			}
			if body != nil {
				for _, p := range configWritesIn(typ, body) {
					at = append(at, fset.Position(p).String())
				}
			}
			return false // a FuncLit inside is walked by configWritesIn's own scope
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return at
}

// configWritesIn is where body writes through a configuration. Names holding
// one are collected as the body declares them, so a closure sees its
// enclosing function's.
func configWritesIn(typ *ast.FuncType, body *ast.BlockStmt) []token.Pos {
	held := map[string]bool{}
	addFields := func(fl *ast.FieldList) {
		if fl == nil {
			return
		}
		for _, f := range fl.List {
			if isConfigPtr(f.Type) {
				for _, n := range f.Names {
					held[n.Name] = true
				}
			}
		}
	}
	addFields(typ.Params)
	var at []token.Pos
	ast.Inspect(body, func(n ast.Node) bool {
		switch s := n.(type) {
		case *ast.FuncLit:
			addFields(s.Type.Params)
		case *ast.ValueSpec:
			if isConfigPtr(s.Type) {
				for _, n := range s.Names {
					held[n.Name] = true
				}
			}
		case *ast.AssignStmt:
			for _, l := range s.Lhs {
				if writesThrough(l, held) {
					at = append(at, l.Pos())
				}
			}
			if len(s.Rhs) == 1 && yieldsConfig(s.Rhs[0]) && len(s.Lhs) > 0 {
				if id, ok := s.Lhs[0].(*ast.Ident); ok {
					held[id.Name] = true
				}
			}
		case *ast.IncDecStmt:
			if writesThrough(s.X, held) {
				at = append(at, s.X.Pos())
			}
		}
		return true
	})
	return at
}

// isConfigPtr is whether a type expression is *config.Config.
func isConfigPtr(e ast.Expr) bool {
	st, ok := e.(*ast.StarExpr)
	if !ok {
		return false
	}
	sel, ok := st.X.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == "config" && sel.Sel.Name == "Config"
}

// yieldsConfig is whether an expression is a call that returns a
// configuration, or an Env's Cfg read out.
func yieldsConfig(e ast.Expr) bool {
	switch x := e.(type) {
	case *ast.CallExpr:
		sel, ok := x.Fun.(*ast.SelectorExpr)
		return ok && (sel.Sel.Name == "ForBound" || sel.Sel.Name == "Assemble")
	case *ast.SelectorExpr:
		return x.Sel.Name == "Cfg"
	}
	return false
}

// writesThrough is whether assigning to l writes into a configuration: l
// reaches past a Cfg field, or past a name in held, by at least one
// selector, index or dereference.
func writesThrough(l ast.Expr, held map[string]bool) bool {
	depth := 0
	for e := l; ; {
		switch x := e.(type) {
		case *ast.SelectorExpr:
			if x.Sel.Name == "Cfg" && depth > 0 {
				return true
			}
			e, depth = x.X, depth+1
		case *ast.IndexExpr:
			e, depth = x.X, depth+1
		case *ast.StarExpr:
			e, depth = x.X, depth+1
		case *ast.ParenExpr:
			e = x.X
		case *ast.Ident:
			return depth > 0 && held[x.Name]
		default:
			return false
		}
	}
}
