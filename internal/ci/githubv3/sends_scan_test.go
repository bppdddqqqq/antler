package githubv3

import (
	"go/ast"
	"go/constant"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"net/http"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// transportPath is the package whose Client is the HTTP path.
const transportPath = "github.com/bppdddqqqq/antler/pkg/transport"

// clientWrites are the transport client's methods that can send something
// other than a GET. Do is judged by its method argument instead.
var clientWrites = map[string]bool{"Send": true, "SendReply": true, "PostJSON": true}

// TestTheClientIsAskedOnlyForGETs is the source half of the GET-only rail:
// TestTheAdapterSendsOnlyGET watches the reader's requests, and this reads
// the package's code, so a POST added to a path that test never drives is
// still caught. Every mutating request goes through the Writer's ci.Sender,
// which is the write gate; a call on the client itself would skip it.
//
// The package is type-checked, so the client is found by its type, not by
// the name of the field holding it: an alias (cl := a.c), a method value
// (send := a.c.PostJSON), a parameter of type *transport.Client and an
// embedded client are all the same selection. It fails on any use of
// Send, SendReply or PostJSON, and on Do unless it is called with the
// constant "GET" (http.MethodGet included) as its method.
//
// What it cannot see: a function of ANOTHER package handed the client (only
// this package's selections are walked; today it calls no such function),
// and reflection.
func TestTheClientIsAskedOnlyForGETs(t *testing.T) {
	for _, v := range clientSendsOtherThanGET(t, ".") {
		t.Error(v)
	}
}

// clientSendsOtherThanGET type-checks dir's non-test Go files and lists each
// use of a *transport.Client method that can send anything but a GET.
func clientSendsOtherThanGET(t *testing.T, dir string) []string {
	t.Helper()
	names, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	var files []*ast.File
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	if len(files) == 0 {
		t.Fatalf("no Go source in %s to scan", dir)
	}
	info := &types.Info{
		Selections: map[*ast.SelectorExpr]*types.Selection{},
		Types:      map[ast.Expr]types.TypeAndValue{},
	}
	conf := types.Config{Importer: importer.ForCompiler(fset, "source", nil)}
	if _, err := conf.Check("githubv3", fset, files, info); err != nil {
		t.Fatalf("type-checking the package to scan it: %v", err)
	}

	// clientMethod is the transport.Client method sel names, or "".
	clientMethod := func(sel *ast.SelectorExpr) string {
		s, ok := info.Selections[sel]
		if !ok {
			return ""
		}
		fn, ok := s.Obj().(*types.Func)
		if !ok {
			return ""
		}
		recv := fn.Type().(*types.Signature).Recv()
		if recv == nil {
			return ""
		}
		rt := recv.Type()
		if p, ok := rt.(*types.Pointer); ok {
			rt = p.Elem()
		}
		named, ok := rt.(*types.Named)
		if !ok || named.Obj().Pkg() == nil || named.Obj().Pkg().Path() != transportPath || named.Obj().Name() != "Client" {
			return ""
		}
		return fn.Name()
	}
	unparen := func(e ast.Expr) ast.Expr {
		for {
			p, ok := e.(*ast.ParenExpr)
			if !ok {
				return e
			}
			e = p.X
		}
	}

	// A Do that is called with a constant GET is the one allowed use of Do.
	getDo := map[*ast.SelectorExpr]bool{}
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := unparen(call.Fun).(*ast.SelectorExpr)
			if !ok || clientMethod(sel) != "Do" || len(call.Args) < 2 {
				return true
			}
			if tv := info.Types[call.Args[1]]; tv.Value != nil && tv.Value.Kind() == constant.String &&
				constant.StringVal(tv.Value) == http.MethodGet {
				getDo[sel] = true
			}
			return true
		})
	}

	var bad []string
	for sel := range info.Selections {
		m := clientMethod(sel)
		at := fset.Position(sel.Pos()).String()
		switch {
		case clientWrites[m]:
			bad = append(bad, at+": transport.Client."+m+" sends past the write gate; a write goes through the Writer's ci.Sender")
		case m == "Do" && !getDo[sel]:
			bad = append(bad, at+": transport.Client.Do is used other than as a call whose method is the constant \"GET\"")
		}
	}
	sort.Strings(bad) // the selections are a map; the report reads in file order
	return bad
}
