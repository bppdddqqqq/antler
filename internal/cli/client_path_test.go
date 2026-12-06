package cli

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
)

// The store every command reads through is one that judges an unbound
// credential (spec D4, guarantee 2). CheckHost passes an unbound credential
// from a store that cannot judge -- that is what keeps secret.Fake and the
// test stores built on it working -- so production must never be one.
func TestTheCLIsStoreJudges(t *testing.T) {
	t.Setenv("ANTLER_VAULT", t.TempDir()+"/credentials.enc")
	if !secret.Judges(openStore()) {
		t.Fatal("openStore returns a store that cannot judge an unbound credential; " +
			"every command would send one wherever its configuration points")
	}
}

// The same question of the store a command is actually handed: newEnv is
// what newRoot, and so ExecuteTTY, builds every command's Env with. A store
// wrapped on its way there loses the vault's judgement while openStore still
// answers for it.
func TestTheStoreEveryCommandGetsJudges(t *testing.T) {
	t.Setenv("ANTLER_VAULT", t.TempDir()+"/credentials.enc")
	env := newEnv(&config.Config{}, &Options{}, io.Discard, io.Discard, false, false)
	if !secret.Judges(env.Store) {
		t.Fatal("the Env every command runs with holds a store that cannot judge an unbound credential")
	}
}

// Every client the command line builds goes through newClient, so none can
// skip the vault's judgement (spec D4, guarantee 3). pkg/ is not walked:
// pkg/client.Dial builds a client on a caller's store by design, and that is
// the facade's route, not the command line's.
func TestEveryClientIsBuiltThroughTheCLIsCredentialPath(t *testing.T) {
	if v := clientPathViolations([]string{"../../internal", "../../cmd"}); len(v) > 0 {
		t.Fatalf("a client is built outside internal/cli/client.go's newClient, "+
			"or through pkg/client.Dial, which takes a caller's store:\n  %s", strings.Join(v, "\n  "))
	}
}

// The walk has to find both shapes it forbids, and in a file it has never
// seen. pkg/client does not exist yet, so its Dial is planted in a temp tree:
// the check is in place before the thing it guards against is.
func TestTheCredentialPathWalkFindsBothShapes(t *testing.T) {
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
	plant("internal/cli/client.go", `package cli
import a "github.com/bppdddqqqq/antler/internal/atlas"
var _, _ = a.New(t, nil)
`)
	plant("internal/x/dial.go", `package x
import "github.com/bppdddqqqq/antler/pkg/client"
var _ = client.Dial
`)
	plant("cmd/y/new.go", `package main
import "github.com/bppdddqqqq/antler/pkg/transport"
func f() { transport.New(t, s) }
`)
	plant("cmd/y/shadow.go", `package main
import (
	"github.com/bppdddqqqq/antler/internal/atlas"
	"github.com/bppdddqqqq/antler/pkg/client"
)
var _ = client.Other
func g(client struct{ Dial int }) { _ = client.Dial; _ = atlas.Origin }
`)
	plant("cmd/y/newfor.go", `package main
import "github.com/bppdddqqqq/antler/internal/atlas"
func h() { atlas.NewFor(t, s) }
`)
	plant("internal/cli/other.go", `package cli
func (e *Env) k() { newClient(t, secret.Fake{}) }
func (e *Env) m() { e.newClient(t) }
`)
	plant("cmd/y/new_test.go", `package main
import "github.com/bppdddqqqq/antler/internal/atlas"
var _, _ = atlas.New(t, nil)
`)
	got := strings.Join(clientPathViolations([]string{root}), "\n")
	for _, want := range []string{
		filepath.Join("internal", "cli", "client.go") + ":3",
		filepath.Join("internal", "x", "dial.go") + ":3",
		filepath.Join("cmd", "y", "new.go") + ":3",
		filepath.Join("cmd", "y", "newfor.go") + ":3",
		filepath.Join("internal", "cli", "other.go") + ":2",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the walk did not report %s; it reported:\n%s", want, got)
		}
	}
	for _, unwanted := range []string{"shadow.go", "new_test.go"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("the walk reported %s, which builds no client:\n%s", unwanted, got)
		}
	}
	if strings.Count(got, "other.go") != 1 {
		t.Errorf("the walk should report other.go's bare newClient call and not e.newClient:\n%s", got)
	}
}

// clientPathViolations lists every place under roots that builds a client off
// the command line's credential path:
//
//   - a reference X.New... or X.Dial... where X is internal/atlas or
//     pkg/transport, anywhere but this package's own client.go -- the one
//     place that hands the constructor the Env's store. A prefix, not the
//     exact name, so a second constructor added beside New is caught too;
//   - a reference X.Dial... where X is pkg/client, anywhere at all, since Dial
//     takes whichever store its caller supplies;
//   - a reference to the bare newClient, whose store is whatever its caller
//     passes, anywhere but client.go and identifyTarget in whoami.go (which
//     is handed the Env's store, or openStore's when it has none). Everything
//     else calls e.newClient, which can only use e.Store;
//   - a dot or blank import of any of the three packages.
//
// X is resolved through the file's imports rather than by its spelling, so
// an alias -- or Task 8's atlas-to-transport rename -- cannot hide a call.
// Test files are skipped: a test may build a client on a fake store.
//
// Known limits: a //go:linkname to the constructor is invisible to it, and a
// name shadowed by a file-local declaration is told apart from a package
// reference only through ast.Ident.Obj, which go/ast has deprecated.
func clientPathViolations(roots []string) []string {
	const (
		atlasPath     = "github.com/bppdddqqqq/antler/internal/atlas"
		transportPath = "github.com/bppdddqqqq/antler/pkg/transport"
		clientPath    = "github.com/bppdddqqqq/antler/pkg/client"
	)
	exempt, err := filepath.Abs("client.go")
	if err != nil {
		return []string{err.Error()}
	}
	whoami, err := filepath.Abs("whoami.go")
	if err != nil {
		return []string{err.Error()}
	}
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
			abs, err := filepath.Abs(path)
			if err != nil {
				return err
			}
			report := func(pos token.Pos, msg string) {
				out = append(out, fset.Position(pos).String()+": "+msg)
			}
			names := map[string]string{} // local name -> import path, for the three that matter
			for _, imp := range f.Imports {
				p, _ := strconv.Unquote(imp.Path.Value)
				if p != atlasPath && p != transportPath && p != clientPath {
					continue
				}
				name := p[strings.LastIndex(p, "/")+1:]
				if imp.Name != nil {
					name = imp.Name.Name
				}
				if name == "." || name == "_" {
					// A dot import would let a bare New( through unseen; a
					// blank one is how a constructor gets reached by init.
					report(imp.Pos(), name+" import of "+p)
					continue
				}
				names[name] = p
			}
			for _, decl := range f.Decls {
				fn, _ := decl.(*ast.FuncDecl)
				bareAllowed := abs == exempt ||
					(abs == whoami && fn != nil && fn.Recv == nil && fn.Name.Name == "identifyTarget")
				var visit func(n ast.Node) bool
				visit = func(n ast.Node) bool {
					switch n := n.(type) {
					case *ast.SelectorExpr:
						// Sel is a field or method name, never the bare
						// function, so only X is walked further.
						ast.Inspect(n.X, visit)
						id, ok := n.X.(*ast.Ident)
						// Obj is set when the parser resolved the name to
						// something declared in this file -- a local variable
						// that shadows the package, say -- which is not a
						// package reference.
						if !ok || id.Obj != nil {
							return false
						}
						p, name := names[id.Name], n.Sel.Name
						switch {
						case p == clientPath && strings.HasPrefix(name, "Dial"):
							report(n.Pos(), id.Name+"."+name+" builds a client on a caller's store")
						case (p == atlasPath || p == transportPath) && abs != exempt &&
							(strings.HasPrefix(name, "New") || strings.HasPrefix(name, "Dial")):
							report(n.Pos(), id.Name+"."+name+" outside newClient")
						}
						return false
					case *ast.Ident:
						if n.Name == "newClient" && n.Obj == nil && !bareAllowed {
							report(n.Pos(), "newClient takes its caller's store; call e.newClient")
						}
					}
					return true
				}
				ast.Inspect(decl, visit)
			}
			return nil
		})
		if err != nil {
			out = append(out, root+": "+err.Error())
		}
	}
	return out
}
