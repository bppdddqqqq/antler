package tui

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
)

// TestTheExecuteHalfIsReachableFromExactlyOnePlace is rail 5, made checkable.
//
// Its value is that "can this tool write without the user confirming in the
// modal?" is answerable by reading ONE call site, rather than by auditing
// every path that touches a writeSpec. The Python TUI states the same rail as
// prose and leaves a reviewer to verify it; here the compiler's own parse
// verifies it, which is the shape of enforcement this repo already trusts --
// TestNoCompanySpecificValueInGoSource walks the tree rather than trusting
// review.
//
// writerFor(opts, false) is the execute half: it is the call that returns a
// writer whose gate will actually send. writerFor(opts, true) is the preview
// half and may be called from anywhere, because it sends nothing.
func TestTheExecuteHalfIsReachableFromExactlyOnePlace(t *testing.T) {
	// BOTH factories, asserted by name. A second writer under a weaker rule
	// would be a second way to write, which is how one of them stops being
	// the one with the rails -- the reason CLAUDE.md records for deleting
	// the pre-forge bbWrite helper rather than leaving it beside the
	// adapter. writerFor is the code host's; issueWriterFor is Jira's, which
	// has no forge adapter to hold it.
	for _, factory := range writerFactories {
		sites := callSitesOfWriterFor(t, factory, false)
		if len(sites) != 1 {
			t.Fatalf("%s(_, false) is called from %d places: %v\n"+
				"rail 5 says exactly one, the modal's confirm->running transition",
				factory, len(sites), sites)
		}
		file, fn := sites[0].file, sites[0].fn
		if file != "modal.go" {
			t.Errorf("%s's one execute call site is in %s; it must be modal.go", factory, file)
		}
		if fn != "confirmed" {
			t.Errorf("%s's one execute call site is in %s(); it must be confirmed(), "+
				"which is the confirm->running transition", factory, fn)
		}
	}
}

// writerFactories is every function that can hand back a writer whose gate
// will actually send. A new one that is not listed here is a write path rail 5
// does not cover, which is what TestEveryWriterFactoryIsCovered catches.
var writerFactories = []string{"writerFor", "issueWriterFor"}

// TestEveryWriterFactoryIsCovered stops the list above going stale. A factory
// added to the package and forgotten here would make the rail pass by not
// looking, which is worse than it failing.
func TestEveryWriterFactoryIsCovered(t *testing.T) {
	found := declaredWriterFactories(t)
	if len(found) != len(writerFactories) {
		t.Fatalf("the package declares %v; rail 5 checks %v", found, writerFactories)
	}
	for _, name := range found {
		var covered bool
		for _, known := range writerFactories {
			covered = covered || known == name
		}
		if !covered {
			t.Errorf("%s hands back a writer and is not checked by rail 5", name)
		}
	}
}

// declaredWriterFactories is every func in this package named *WriterFor or
// writerFor -- the naming convention the two follow.
func declaredWriterFactories(t *testing.T) []string {
	t.Helper()
	var out []string
	forEachProductionFile(t, func(_ string, file *ast.File) {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil {
				continue
			}
			if fn.Name.Name == "writerFor" || strings.HasSuffix(fn.Name.Name, "WriterFor") {
				out = append(out, fn.Name.Name)
			}
		}
	})
	sort.Strings(out)
	return out
}

// The preview half may be called freely: it sends nothing. This is here so the
// test above cannot be satisfied by deleting the preview, which would leave
// the modal showing a paraphrase of a request rather than antler's own dry-run.
func TestThePreviewHalfStillExists(t *testing.T) {
	for _, factory := range writerFactories {
		if len(callSitesOfWriterFor(t, factory, true)) == 0 {
			t.Errorf("nothing calls %s(_, true); that write would have no dry-run to show", factory)
		}
	}
}

type callSite struct{ file, fn string }

// forEachProductionFile parses the package and hands each non-test file over.
//
// Production code only. A test may legitimately call the execute half to
// exercise it, and counting those would make the rail depend on how many tests
// exist.
func forEachProductionFile(t *testing.T, fn func(path string, file *ast.File)) {
	t.Helper()
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, ".", func(fi fs.FileInfo) bool {
		return strings.HasSuffix(fi.Name(), ".go") && !strings.HasSuffix(fi.Name(), "_test.go")
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, pkg := range pkgs {
		for path, file := range pkg.Files {
			fn(path, file)
		}
	}
}

// callSitesOfWriterFor finds every call of one writer factory whose second
// argument is the given boolean literal.
func callSitesOfWriterFor(t *testing.T, factory string, wantArg bool) []callSite {
	t.Helper()
	var out []callSite
	forEachProductionFile(t, func(path string, file *ast.File) {
		{
			var enclosing string
			ast.Inspect(file, func(n ast.Node) bool {
				if fn, ok := n.(*ast.FuncDecl); ok {
					enclosing = fn.Name.Name
				}
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				id, ok := call.Fun.(*ast.Ident)
				if !ok || id.Name != factory || len(call.Args) != 2 {
					return true
				}
				// A variable parses as an *ast.Ident exactly like `false`
				// does, so checking the node type is not enough: the name
				// has to BE one of the two literals. Without this a
				// `reallySend := true; writerFor(opts, reallySend)` moves
				// the decision somewhere this parse cannot see, and the
				// test reports "0 call sites" rather than saying the rail
				// stopped being checkable.
				lit, ok := call.Args[1].(*ast.Ident)
				if !ok || (lit.Name != "true" && lit.Name != "false") {
					t.Errorf("%s: %s's dryRun argument is not the literal "+
						"true or false; rail 5 stops being checkable by reading",
						filepath.Base(path), factory)
					return true
				}
				if (lit.Name == "false") == !wantArg {
					out = append(out, callSite{file: filepath.Base(path), fn: enclosing})
				}
				return true
			})
		}
	})
	return out
}

// keyCallOutsideScoping reports every `key(` call outside scopedKey,
// sectionKey and the method (*cache).dropPrefix, every cacheKey composite
// literal with elements outside key itself, and every dropPrefix call whose
// first argument is neither a scopedParts(...)... call nor the literal
// "section". Package-level declarations are walked too: an unscoped
// `var meKey = key("me")` is the shape this rail replaced. Each finding is
// "<enclosing func>: <what>", with "<package scope>" for a declaration
// outside any function.
func keyCallOutsideScoping(file *ast.File) []string {
	var out []string
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if d.Body != nil {
				out = append(out, unscopedKeysIn(d.Body, d.Name.Name, keyExemption(d))...)
			}
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				if vs, ok := spec.(*ast.ValueSpec); ok {
					for _, v := range vs.Values {
						out = append(out, unscopedKeysIn(v, "<package scope>", exemptNothing)...)
					}
				}
			}
		}
	}
	return out
}

// keyExemption is what a function may do that every other may not: key()
// itself may build a cacheKey literal, and only the scoping helpers and the
// cache's own dropPrefix METHOD may call key(). The exemption is by
// declaration rather than by name alone, so a free function that happens to
// be called dropPrefix -- or a method called scopedKey -- earns nothing.
type exemption struct{ callKey, buildLiteral bool }

var exemptNothing exemption

func keyExemption(fn *ast.FuncDecl) exemption {
	name := fn.Name.Name
	if fn.Recv == nil {
		return exemption{
			callKey:      name == "scopedKey" || name == "sectionKey",
			buildLiteral: name == "key",
		}
	}
	if name != "dropPrefix" || len(fn.Recv.List) != 1 {
		return exemptNothing
	}
	star, ok := fn.Recv.List[0].Type.(*ast.StarExpr)
	if !ok {
		return exemptNothing
	}
	id, ok := star.X.(*ast.Ident)
	return exemption{callKey: ok && id.Name == "cache"}
}

func unscopedKeysIn(node ast.Node, name string, ex exemption) []string {
	var out []string
	ast.Inspect(node, func(n ast.Node) bool {
		if lit, ok := n.(*ast.CompositeLit); ok {
			if id, ok := lit.Type.(*ast.Ident); ok && id.Name == "cacheKey" && len(lit.Elts) > 0 && !ex.buildLiteral {
				out = append(out, name+": cacheKey{...} built by hand")
			}
			return true
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		switch f := call.Fun.(type) {
		case *ast.Ident:
			if f.Name == "key" && !ex.callKey {
				out = append(out, name+": key(...)")
			}
		case *ast.SelectorExpr:
			if f.Sel.Name != "dropPrefix" || len(call.Args) == 0 {
				return true
			}
			if inner, ok := call.Args[0].(*ast.CallExpr); ok && call.Ellipsis.IsValid() {
				if id, ok := inner.Fun.(*ast.Ident); ok && id.Name == "scopedParts" {
					return true
				}
			}
			if lit, ok := call.Args[0].(*ast.BasicLit); ok && lit.Value == `"section"` {
				return true
			}
			out = append(out, name+": dropPrefix with an unscoped prefix")
		}
		return true
	})
	return out
}

// orgField is how a composite literal states the organisation field named
// field: absent, written as the empty string literal, or from anything else.
//
// The rails ask where the value comes from, not only that it is there
// (final review M5): a hard-coded "" says "the acting organisation" whatever
// Options built the literal, so a spec built on a `from` screen with Org: ""
// would be sent by the acting writer -- the mistake ruling 9 names, which a
// presence check passes. A value from a variable or a field is the
// legitimate spelling and stays allowed, "" at run time included: that is
// the acting organisation's own Options saying so.
type orgField int

const (
	orgAbsent orgField = iota
	orgEmptyLiteral
	orgStated
)

func orgFieldOf(lit *ast.CompositeLit, field string) orgField {
	for _, e := range lit.Elts {
		kv, ok := e.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		if k, ok := kv.Key.(*ast.Ident); !ok || k.Name != field {
			continue
		}
		if b, ok := kv.Value.(*ast.BasicLit); ok && b.Kind == token.STRING && (b.Value == `""` || b.Value == "``") {
			return orgEmptyLiteral
		}
		return orgStated
	}
	return orgAbsent
}

// unscopedScreens reports every Screen composite literal with no `org` key,
// or with one hard-coded to "".
func unscopedScreens(file *ast.File) []string {
	var out []string
	ast.Inspect(file, func(n ast.Node) bool {
		lit, ok := n.(*ast.CompositeLit)
		if !ok {
			return true
		}
		if id, ok := lit.Type.(*ast.Ident); !ok || id.Name != "Screen" {
			return true
		}
		switch orgFieldOf(lit, "org") {
		case orgAbsent:
			out = append(out, "a Screen literal with no org")
		case orgEmptyLiteral:
			out = append(out, `a Screen literal with org ""`)
		}
		return true
	})
	return out
}

// writeSpecsWithoutOrg reports every writeSpec composite literal with no
// `Org` key, or with one hard-coded to "" (orgFieldOf): a spec that does not
// say whose it is would be sent by whichever writer the modal reached for,
// and that is the acting organisation's.
//
// Three spellings reach the same mistake, and each is checked: the literal
// written out (writeSpec{...}); the element of a []writeSpec or map's
// literal, whose type is elided ({...} inside []writeSpec{{...}}); and a spec
// built from the zero value -- `var s writeSpec` or `new(writeSpec)` -- whose
// fields are filled one by one, which no literal check can see. The last is
// refused outright rather than followed: a spec should be built in one
// literal, where its Org is visible beside its Action. An elided element of
// a []*writeSpec is a writeSpec literal too, so the pointer is looked through.
//
// One spelling is not seen: a named result (`func f() (spec writeSpec)`),
// which starts at the zero value and is filled field by field. It is a field
// of a function type rather than a declaration, and no production function
// returns one; a rail for it would be written when the first one appears.
func writeSpecsWithoutOrg(file *ast.File) []string {
	isWriteSpec := func(e ast.Expr) bool {
		id, ok := e.(*ast.Ident)
		return ok && id.Name == "writeSpec"
	}
	var out []string
	report := func(lit *ast.CompositeLit, what string) {
		switch orgFieldOf(lit, "Org") {
		case orgAbsent:
			out = append(out, what+" with no Org")
		case orgEmptyLiteral:
			out = append(out, what+` with Org ""`)
		}
	}
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CompositeLit:
			if isWriteSpec(n.Type) {
				report(n, "a writeSpec literal")
			}
			// A literal of writeSpecs: its elements' type is elided, so
			// they do not match the case above on their own.
			var elt ast.Expr
			switch t := n.Type.(type) {
			case *ast.ArrayType:
				elt = t.Elt
			case *ast.MapType:
				elt = t.Value
			}
			if star, ok := elt.(*ast.StarExpr); ok {
				elt = star.X
			}
			if elt == nil || !isWriteSpec(elt) {
				return true
			}
			for _, e := range n.Elts {
				if kv, ok := e.(*ast.KeyValueExpr); ok {
					e = kv.Value
				}
				if lit, ok := e.(*ast.CompositeLit); ok && lit.Type == nil {
					report(lit, "an element of a writeSpec list")
				}
			}
		case *ast.ValueSpec:
			if isWriteSpec(n.Type) && len(n.Values) == 0 {
				out = append(out, "a writeSpec declared without a literal -- build it as writeSpec{..., Org: ...}")
			}
		case *ast.CallExpr:
			if fn, ok := n.Fun.(*ast.Ident); ok && fn.Name == "new" && len(n.Args) == 1 && isWriteSpec(n.Args[0]) {
				out = append(out, "a writeSpec declared without a literal -- build it as writeSpec{..., Org: ...}")
			}
		}
		return true
	})
	return out
}

func TestEveryWriteSpecNamesItsOrganisation(t *testing.T) {
	forEachProductionFile(t, func(path string, file *ast.File) {
		for _, bad := range writeSpecsWithoutOrg(file) {
			t.Errorf("%s: %s -- stamp Org from the Options that built the spec (ruling 9)", path, bad)
		}
	})
}

func TestEveryCacheKeyIsScopedToAnOrganisation(t *testing.T) {
	forEachProductionFile(t, func(path string, file *ast.File) {
		for _, bad := range keyCallOutsideScoping(file) {
			t.Errorf("%s: %s -- a key or prefix that does not go through scopedKey/scopedParts can be shared by two organisations", path, bad)
		}
	})
}

func TestEveryScreenNamesItsOrganisation(t *testing.T) {
	forEachProductionFile(t, func(path string, file *ast.File) {
		for _, bad := range unscopedScreens(file) {
			t.Errorf("%s: %s -- set org from the Options that built it", path, bad)
		}
	})
}

func TestTheScopeRailsActuallyBite(t *testing.T) {
	planted := `package tui
var bare = key("bb")
var zero = cacheKey{}
func f(m *model) {
	_ = key("bb", "pr")
	m.cache.dropPrefix("jira", "jql")
	_ = Screen{Name: "x"}
	_ = Screen{Name: "y", org: ""}
	_ = Screen{Name: "z", org: m.opts.Org}
	_ = cacheKey{joined: "bb"}
	_ = writeSpec{Action: "approve"}
	_ = writeSpec{Action: "merge", Org: m.opts.Org}
	_ = writeSpec{Action: "unapprove", Org: ""}
	_ = writeSpec{Action: "decline", Org: ` + "``" + `}
	_ = []writeSpec{{Action: "decline"}, {Action: "merge", Org: org}, {Action: "approve", Org: ""}}
	_ = map[string]writeSpec{"x": {Action: "approve"}}
	_ = []*writeSpec{{Action: "merge"}, {Action: "approve", Org: m.opts.Org}}
	var zero writeSpec
	zero.Action = "approve"
	_ = new(writeSpec)
}
func dropPrefix() { _ = key("not", "the", "method") }
func (c *cache) dropPrefix(parts ...string) { _ = key(parts...) }`
	file, err := parser.ParseFile(token.NewFileSet(), "planted.go", planted, 0)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"<package scope>: key(...)",
		"f: key(...)",
		"f: dropPrefix with an unscoped prefix",
		"f: cacheKey{...} built by hand",
		"dropPrefix: key(...)",
	}
	if got := keyCallOutsideScoping(file); !slices.Equal(got, want) {
		t.Errorf("the key rail found %q; want %q (a package-level key(, a bare key(, a bare dropPrefix, a hand-built cacheKey, and key( in a free func named dropPrefix -- the zero cacheKey{} and the cache's own method are allowed)", got, want)
	}
	wantScreens := []string{"a Screen literal with no org", `a Screen literal with org ""`}
	if got := unscopedScreens(file); !slices.Equal(got, wantScreens) {
		t.Errorf("the screen rail found %q; want %q (a Screen with no org and one hard-coding \"\" -- org from a field is allowed)", got, wantScreens)
	}
	wantSpecs := []string{
		"a writeSpec literal with no Org",
		`a writeSpec literal with Org ""`,
		`a writeSpec literal with Org ""`,
		"an element of a writeSpec list with no Org",
		`an element of a writeSpec list with Org ""`,
		"an element of a writeSpec list with no Org",
		"an element of a writeSpec list with no Org",
		"a writeSpec declared without a literal -- build it as writeSpec{..., Org: ...}",
		"a writeSpec declared without a literal -- build it as writeSpec{..., Org: ...}",
	}
	if got := writeSpecsWithoutOrg(file); !slices.Equal(got, wantSpecs) {
		t.Errorf("the writeSpec rail found %q; want %q (a literal with no Org, two hard-coding the empty string -- interpreted and raw -- an elided element of a slice -- bare and hard-coding it -- of a map and of a pointer slice, a var writeSpec and a new(writeSpec) -- an Org from a field or a variable is allowed)", got, wantSpecs)
	}
}
