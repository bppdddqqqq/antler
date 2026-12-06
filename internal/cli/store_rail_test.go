package cli

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
)

// Follow-up 5: the credential store is opened in exactly one place, the
// openStore seam, so a test of any command -- whoami included -- can run it
// without this machine's keychain.
func TestOnlyOpenStoreOpensTheCredentialStore(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	var at []string
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if id, ok := sel.X.(*ast.Ident); ok && id.Name == "secret" && sel.Sel.Name == "Open" {
				at = append(at, fset.Position(sel.Pos()).String())
			}
			return true
		})
	}
	if len(at) != 1 || !strings.HasPrefix(at[0], "root.go:") {
		t.Fatalf("secret.Open is referenced at %v; only openStore in root.go may open the credential store", at)
	}
}

// And the behaviour the rail protects: whoami asks the seam's store for each
// role's credential. Run ONLY after the change -- before it, whoami opens the
// real store, which is the defect.
func TestWhoamiAsksForCredentialsThroughTheStoreSeam(t *testing.T) {
	var asked []string
	prev := openStore
	openStore = func() secret.Store { return refusingStore{&asked} }
	t.Cleanup(func() { openStore = prev })
	_, stderr, _ := runAntler(t, "whoami")
	sort.Strings(asked)
	if want := []string{"house-bitbucket-pat", "house-confluence-pat", "house-jira-pat"}; !reflect.DeepEqual(asked, want) {
		t.Fatalf("whoami asked the store for %v, want %v\n%s", asked, want, stderr)
	}
}
