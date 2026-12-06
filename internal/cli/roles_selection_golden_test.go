package cli

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	pkgclient "github.com/bppdddqqqq/antler/pkg/client"
	"github.com/bppdddqqqq/antler/pkg/config"
)

// The kinds any profile can currently declare, plus two that nothing
// implements. "github" is here deliberately: it must answer false by name
// until phase 8, and a table that silently started serving it is exactly the
// regression this file exists to catch.
var selectionKinds = []string{"jira", "bitbucket", "confluence", "gitlab", "github", "no-such-kind"}

// TestSelectionTodayIsPinned records what each (kind, role) pair resolves to
// BEFORE the contract table replaces the three kind switches. The refactor
// must leave this passing unchanged -- that is the whole point of writing it
// first, and CLAUDE.md's "characterise before refactoring" rail. Both earlier
// phases that moved existing behaviour opened this way, and both times the
// goldens passed unchanged through the move, which is the only basis on which
// "it changed nothing" is a claim rather than a hope.
func TestSelectionTodayIsPinned(t *testing.T) {
	want := map[string]bool{
		"jira/issues": true, "jira/code": false, "jira/wiki": false,
		"bitbucket/issues": false, "bitbucket/code": true, "bitbucket/wiki": false,
		"confluence/issues": false, "confluence/code": false, "confluence/wiki": true,
		// Changed by PHASE 6, deliberately: gitlab becomes the first kind to
		// fill all three roles, which is that phase's end condition. This map
		// passed UNCHANGED through the 3a refactor that replaced kindServesRole
		// with the contract table -- which is what made "it changed nothing"
		// a claim rather than a hope -- and moves here because the behaviour
		// itself moved, which is the only reason a golden may change.
		"gitlab/issues": true, "gitlab/code": true, "gitlab/wiki": true,
		// Changed by PHASE 8, deliberately: github fills code and issues. It
		// does NOT fill wiki -- a GitHub wiki is a git repository rather than
		// an API, so there is nothing for a wiki adapter to read.
		"github/issues": true, "github/code": true, "github/wiki": false,
		"no-such-kind/issues": false, "no-such-kind/code": false, "no-such-kind/wiki": false,
		// ci arrived with schema 3.6 and no kind in this list fills it yet.
		"jira/ci": false, "bitbucket/ci": false, "confluence/ci": false,
		"gitlab/ci": false, "github/ci": false, "no-such-kind/ci": false,
	}
	// Read through the contract table now that kindServesRole is gone. The
	// `want` map above is UNCHANGED across that move, which is the evidence
	// the refactor preserved behaviour.
	got := map[string]bool{}
	for _, k := range selectionKinds {
		for _, r := range config.AllRoles {
			c, _, err := pkgclient.ContractFor(config.Source{Name: "s", Kind: k})
			got[k+"/"+string(r)] = err == nil && contractServesRole(c.ID, r)
		}
	}
	if len(got) != len(want) {
		t.Fatalf("checked %d pairs, pinned %d -- the kind list changed", len(got), len(want))
	}
	for key, w := range want {
		if got[key] != w {
			t.Errorf("%s: serves = %v, pinned %v", key, got[key], w)
		}
	}
}

// TestRefusalWordingIsPinned pins the refusal messages verbatim. They are what
// a person reads when a source cannot be used, so a change to one is a change
// somebody reviews rather than one that slips through.
func TestRefusalWordingIsPinned(t *testing.T) {
	gerrit := config.Source{Name: "src-gerrit", Kind: "gerrit"}
	github := config.Source{Name: "src-github", Kind: "github"}
	bbCloud := config.Source{Name: "src-bb", Kind: "bitbucket", Contract: "bitbucket-cloud"}
	cases := []struct{ name, got, want string }{
		{"unimplementedKind", pkgclient.UnimplementedKindErr(gerrit).Error(),
			`source "src-gerrit" is kind "gerrit", which no client implements`},
		{"unimplementedRole", pkgclient.UnimplementedRoleErr(github, config.RoleWiki).Error(),
			`source "src-github" is kind "github" under contract "github-saas-v3", which cannot fill the wiki role in this build`},
		// A kind with no contract has nothing to name, so the role refusal
		// falls back to the kind's.
		{"unimplementedRole, no contract", pkgclient.UnimplementedRoleErr(gerrit, config.RoleWiki).Error(),
			`source "src-gerrit" is kind "gerrit", which no client implements`},
		// #146: kind "bitbucket" IS implemented, for Data Center. What is
		// missing is the Cloud contract, and the refusal has to say so.
		{"unimplementedRole, Bitbucket Cloud", pkgclient.UnimplementedRoleErr(bbCloud, config.RoleCode).Error(),
			`source "src-bb" is kind "bitbucket" under contract "bitbucket-cloud", which cannot fill the code role in this build`},
	}
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, c.got, c.want)
		}
	}
	// A pinned contract nobody has is the user's typo, and reads as one --
	// never as "no client implements".
	// pkgclient.ContractFor returns pkg/client's unexported unknownContractErr
	// for a pinned id it has not got, so it is the expected text here.
	typo := config.Source{Name: "src-bb", Kind: "bitbucket", Contract: "bitbucket-clod"}
	_, _, unknown := pkgclient.ContractFor(typo)
	if got := pkgclient.UnimplementedRoleErr(typo, config.RoleCode).Error(); unknown == nil || got != unknown.Error() {
		t.Errorf("pinned unknown contract:\n got %q\nwant %v", got, unknown)
	}
	// The third refusal is client()'s wording for a code-role kind
	// transport.Client cannot reach directly. Borrowing either of the others'
	// would tell a gitlab user no client exists at all.
	if got, want := notPortedErr(config.Source{Name: "src-gitlab", Kind: "gitlab"}, config.RoleCode).Error(),
		`source "src-gitlab" is kind "gitlab", but this command reads the code role only from a Bitbucket source`; got != want {
		t.Errorf("notPorted:\n got %q\nwant %q", got, want)
	}
}

// No refusal in roles.go or pkg/client cites an issue number. Each of them
// once pointed at #34, and went on doing so after it closed while they still
// said "yet" (#146) -- an issue reference in a message outlives the issue with
// nothing to notice. Walked as source rather than by calling each constructor,
// because two of the five were built inline where no test can reach them.
//
// pkg/client is walked because the refusals that name no command moved there
// (spec D9): the unimplemented-kind and unimplemented-role refusals, and the
// two "can be read but not written" ones. Walking roles.go alone would have
// let the rule stop at the package line.
func TestNoRoleRefusalCitesAnIssue(t *testing.T) {
	files := []string{"roles.go"}
	pkgFiles, err := filepath.Glob("../../pkg/client/*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range pkgFiles {
		if !strings.HasSuffix(p, "_test.go") {
			files = append(files, p)
		}
	}
	cited := regexp.MustCompile(`#[0-9]`)
	formats := 0
	fset := token.NewFileSet()
	for _, path := range files {
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) == 0 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "Errorf" {
				return true
			}
			// Every literal in the format, so one built by concatenation is
			// read too.
			formats++
			ast.Inspect(call.Args[0], func(n ast.Node) bool {
				if lit, ok := n.(*ast.BasicLit); ok && cited.MatchString(lit.Value) {
					t.Errorf("%s: refusal cites an issue: %s", fset.Position(lit.Pos()), lit.Value)
				}
				return true
			})
			return true
		})
	}
	// Sixteen is what was measured across roles.go (twelve) and pkg/client's
	// contract.go (four) when the walk was widened, before any refusal moved;
	// moving one between the files leaves the total where it is.
	if formats < 16 {
		t.Fatalf("found only %d Errorf formats in %v; the walk has stopped seeing the refusals", formats, files)
	}
}
