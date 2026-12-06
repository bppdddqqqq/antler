package cli

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// One construction path per writer (go-port.md, "The write path goes through
// the adapter"): Opener.CodeWriter and Opener.IssueWriter are called only from
// codeWriterWithGate and issueWriterWithGate. That is how every writer the CLI
// builds gets a gateSender -- pkg/client ships no Sender, so a writer opened
// anywhere else is one whose sender some other code chose, and the mutation
// funnel (write.Confirm, write.Call) is only as narrow as that choice.
func TestWritersAreOpenedOnlyThroughTheGatedConstructors(t *testing.T) {
	if v := writerPathViolations([]string{"../../internal", "../../cmd"}); len(v) > 0 {
		t.Fatalf("a writer is opened outside codeWriterWithGate/issueWriterWithGate:\n  %s",
			strings.Join(v, "\n  "))
	}
}

// The walk has to find each shape it forbids in a file it has never seen, and
// leave alone the two functions it allows and the look-alikes that open no
// writer.
func TestTheWriterPathWalkFindsEveryShape(t *testing.T) {
	root := t.TempDir()
	plant := func(name, src string) {
		t.Helper()
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	plant("internal/cli/allowed.go", `package cli
func (e *Env) codeWriterWithGate() { e.opener().CodeWriter(s, r, f) }
func (e *Env) issueWriterWithGate() { e.opener().IssueWriter(s, r, f) }
`)
	plant("internal/cli/scratch.go", `package cli
func (e *Env) scratch() { e.opener().CodeWriter(s, r, f) }
`)
	plant("internal/cli/held.go", `package cli
func (e *Env) held() {
	o := e.opener()
	o.IssueWriter(s, r, f)
}
`)
	plant("internal/x/literal.go", `package x
import pc "github.com/bppdddqqqq/antler/pkg/client"
func f() { pc.Opener{NewClient: n}.CodeWriter(s, r, f) }
`)
	plant("cmd/y/pointer.go", `package main
import "github.com/bppdddqqqq/antler/pkg/client"
func g() { (&client.Opener{}).IssueWriter(s, r, f) }
`)
	plant("cmd/y/declared.go", `package main
import "github.com/bppdddqqqq/antler/pkg/client"
func h() {
	var o client.Opener
	_ = o.CodeWriter
}
`)
	plant("cmd/y/closure.go", `package main
func (e *Env) k() { w := e.opener().IssueWriter; _ = w }
`)
	// Look-alikes: a contract's writer constructor, a type, and a test file.
	plant("internal/cli/lookalike.go", `package cli
import "github.com/bppdddqqqq/antler/pkg/forge"
var _ forge.CodeWriter
func m(ct C) { ct.CodeWriter(d, s); ct.IssuesWriter(d, s) }
`)
	plant("internal/cli/scratch_test.go", `package cli
func (e *Env) t() { e.opener().CodeWriter(s, r, f) }
`)
	got := strings.Join(writerPathViolations([]string{root}), "\n")
	for _, want := range []string{
		filepath.Join("internal", "cli", "scratch.go") + ":2",
		filepath.Join("internal", "cli", "held.go") + ":4",
		filepath.Join("internal", "x", "literal.go") + ":3",
		filepath.Join("cmd", "y", "pointer.go") + ":3",
		filepath.Join("cmd", "y", "declared.go") + ":5",
		filepath.Join("cmd", "y", "closure.go") + ":2",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the walk did not report %s; it reported:\n%s", want, got)
		}
	}
	for _, unwanted := range []string{"allowed.go", "lookalike.go", "scratch_test.go"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("the walk reported %s, which opens no writer outside the gate:\n%s", unwanted, got)
		}
	}
}

// writerPathViolations lists every reference X.CodeWriter or X.IssueWriter
// under roots, outside the bodies of codeWriterWithGate and
// issueWriterWithGate, where X is an Opener:
//
//   - a call of any method named opener (e.opener());
//   - a pkg/client Opener composite literal, or its address, resolved through
//     the file's imports so an alias cannot hide it;
//   - a name the same function bound to either of those, by := / = or by
//     `var o client.Opener`.
//
// A reference, not only a call, so a method value handed elsewhere is caught
// too. Test files are skipped: a test may open a writer on a fake sender.
//
// It is syntactic, and says so: an Opener reached through a struct field, a
// function's return value other than opener(), or a parameter of type
// client.Opener is not seen. Those would each need a second Opener in the
// command line, which is the thing this guards against arriving -- the walk
// catches the shapes it would arrive in.
func writerPathViolations(roots []string) []string {
	const clientPath = "github.com/bppdddqqqq/antler/pkg/client"
	allowed := map[string]bool{"codeWriterWithGate": true, "issueWriterWithGate": true}
	var out []string
	fset := token.NewFileSet()
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			f, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return err
			}
			pkgNames := map[string]bool{}
			for _, imp := range f.Imports {
				if p, _ := strconv.Unquote(imp.Path.Value); p != clientPath {
					continue
				}
				name := "client"
				if imp.Name != nil {
					name = imp.Name.Name
				}
				pkgNames[name] = true
			}
			isOpenerType := func(e ast.Expr) bool {
				sel, ok := e.(*ast.SelectorExpr)
				if !ok || sel.Sel.Name != "Opener" {
					return false
				}
				id, ok := sel.X.(*ast.Ident)
				return ok && pkgNames[id.Name]
			}
			for _, decl := range f.Decls {
				if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv != nil && allowed[fn.Name.Name] {
					continue
				}
				bound := map[string]bool{} // names this declaration bound to an Opener
				var isOpener func(e ast.Expr) bool
				isOpener = func(e ast.Expr) bool {
					switch e := e.(type) {
					case *ast.ParenExpr:
						return isOpener(e.X)
					case *ast.UnaryExpr:
						return e.Op == token.AND && isOpener(e.X)
					case *ast.StarExpr:
						return isOpener(e.X)
					case *ast.CompositeLit:
						return isOpenerType(e.Type)
					case *ast.CallExpr:
						sel, ok := e.Fun.(*ast.SelectorExpr)
						return ok && sel.Sel.Name == "opener"
					case *ast.Ident:
						return bound[e.Name]
					}
					return false
				}
				ast.Inspect(decl, func(n ast.Node) bool {
					switch n := n.(type) {
					case *ast.AssignStmt:
						for i, lhs := range n.Lhs {
							id, ok := lhs.(*ast.Ident)
							if ok && i < len(n.Rhs) && len(n.Lhs) == len(n.Rhs) && isOpener(n.Rhs[i]) {
								bound[id.Name] = true
							}
						}
					case *ast.ValueSpec:
						for i, id := range n.Names {
							if (n.Type != nil && (isOpenerType(n.Type) || isOpenerPtr(n.Type, isOpenerType))) ||
								(i < len(n.Values) && isOpener(n.Values[i])) {
								bound[id.Name] = true
							}
						}
					case *ast.SelectorExpr:
						if (n.Sel.Name == "CodeWriter" || n.Sel.Name == "IssueWriter") && isOpener(n.X) {
							out = append(out, fset.Position(n.Pos()).String()+": Opener."+n.Sel.Name+
								" outside codeWriterWithGate/issueWriterWithGate")
						}
					}
					return true
				})
			}
			return nil
		})
		if err != nil {
			out = append(out, root+": "+err.Error())
		}
	}
	return out
}

func isOpenerPtr(e ast.Expr, isOpenerType func(ast.Expr) bool) bool {
	star, ok := e.(*ast.StarExpr)
	return ok && isOpenerType(star.X)
}
