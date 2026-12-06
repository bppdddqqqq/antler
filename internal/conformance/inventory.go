// Package conformance reconstructs the REST path template of every call this
// program makes, and matches it against the vendored specifications.
//
// It REPORTS; it does not gate. A published specification is evidence of
// neither presence nor absence: Atlassian's own document lists
// /rest/api/3/search, which answers HTTP 410 Gone on two tenants, and
// documents zero /rest/api/2 paths, which Cloud serves with HTTP 200. A gate
// asserting "every path we call exists in the spec" would pass a call that is
// gone and fail one that works. See D9 and D10.
//
// What it IS competent to catch is path-construction drift: a typo, a lost
// segment, a Sprintf verb that dropped one, a path built against the wrong
// base. No other test in this repo covers that -- parity graded stdout,
// stderr and exit code, never requests.
//
// The walk is static and total: it grades every call site whether or not a
// test exercises it, which is the property replay cannot have.
package conformance

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
)

// entryPoints are the methods that take a path, and the index the path sits
// at. Send, Do and the adapters' own send take a method first, so the path is
// their second argument; the rest take it first.
//
// `send` is an adapter's OWN wrapper round the gate, and it is here because
// leaving it out made every Bitbucket write invisible: all ten go through
// a.send(ctx, "PUT", base+"...", ...), so the walk saw only the one-line
// funnel that forwards them and reported it as an unreadable path. A walk
// that misses the write paths grades none of the code it names, which is the
// blind spot this repo records twice.
var entryPoints = map[string]int{
	"JSON": 1, "JSONWithHeaders": 1, "JSONRaw": 1, "PostJSON": 1, "Stream": 1,
	"Send": 2, "Do": 2, "send": 2,
}

// Site is one reconstructed call.
type Site struct {
	File     string
	Line     int
	Template string
	// Dynamic marks a path that cannot be reconstructed at all, because it
	// comes from a response field rather than from source. It is reported and
	// never matched: internal/cli/attachment_get.go streams an attachment
	// from a ContentPath the server handed back.
	Dynamic bool
	// Partial marks a template with real literal segments but an unresolved
	// PREFIX, because the prefix arrived as a function parameter and a
	// parse-only walk cannot see what a caller passed.
	//
	// It is its own state rather than being folded into Dynamic, because the
	// two need different treatment: a dynamic path can never be matched, while
	// a partial one is a gap in this walk. Counting them separately is what
	// stops the gap growing quietly -- resolving them would need either
	// interprocedural analysis or a name-based heuristic, and a heuristic in a
	// checker is how false confidence gets manufactured.
	Partial bool
}

func (s Site) String() string { return fmt.Sprintf("%s:%d %s", s.File, s.Line, s.Template) }

// Inventory walks each directory and reconstructs a template per call site.
//
// It returns an error when a directory yields no reconstructible template at
// all. That is the liveness check, and it is deliberate: a variable parses as
// an *ast.Ident exactly as a literal does, so a scanner can report "0 call
// sites" and look green while checking nothing --
// TestTheExecuteHalfIsReachableFromExactlyOnePlace records that exact failure.
func Inventory(dirs []string) ([]Site, error) {
	var all []Site
	for _, dir := range dirs {
		sites, err := inventoryDir(dir)
		if err != nil {
			return nil, err
		}
		solid := 0
		for _, s := range sites {
			if !s.Dynamic {
				solid++
			}
		}
		if solid == 0 {
			return nil, fmt.Errorf("conformance: %s yielded no reconstructible path template; "+
				"the walk has stopped seeing call sites rather than finding none", dir)
		}
		all = append(all, sites...)
	}
	return all, nil
}

func inventoryDir(dir string) ([]Site, error) {
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, dir, func(fi fs.FileInfo) bool {
		return !strings.HasSuffix(fi.Name(), "_test.go")
	}, 0)
	if err != nil {
		return nil, fmt.Errorf("conformance: parsing %s: %w", dir, err)
	}
	var sites []Site
	for _, pkg := range pkgs {
		// Helpers are collected across the whole PACKAGE before any file is
		// walked. Per-file was wrong twice over: a method declared in one file
		// and used in another went unresolved, and the fallback was a
		// name-keyed table shared by every package -- so githubv3's `base`,
		// which returns /repos/{}/{}, resolved to bitbucketv1's
		// /rest/api/1.0/projects/{}/repos/{}. That is the confidently-WRONG
		// template this walk is supposed to avoid: it does not fail to match,
		// it matches the wrong thing.
		// Collected to a FIXED POINT, because a helper may be built from
		// another helper: githubv3's issueBase returns a.base(...) plus a
		// suffix, and a single pass resolves it to "{}/issues/{}" -- a partial
		// template that then infects every call site using it. Each pass feeds
		// the previous pass's answers back in, so a chain of helpers resolves
		// however deep it goes. It terminates because a pass either learns
		// something or is the last one.
		helpers := map[string]string{}
		for pass := 0; pass < 5; pass++ {
			grew := false
			for _, file := range pkg.Files {
				for k, v := range pathHelpersWith(file, helpers) {
					if helpers[k] != v {
						helpers[k] = v
						grew = true
					}
				}
			}
			if !grew {
				break
			}
		}
		for name, file := range pkg.Files {
			// Per FUNCTION, not per file. A name resolves only against
			// bindings in the function that uses it: searching the file would
			// let a parameter called `path` pick up an unrelated `path :=`
			// elsewhere and produce a confidently WRONG template, which is
			// worse than a wildcard because it would be matched.
			for _, d := range file.Decls {
				fn, ok := d.(*ast.FuncDecl)
				if !ok || fn.Body == nil {
					continue
				}
				sc := newScope(fn, helpers)
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					call, ok := n.(*ast.CallExpr)
					if !ok {
						return true
					}
					sel, ok := call.Fun.(*ast.SelectorExpr)
					if !ok {
						return true
					}
					idx, ok := entryPoints[sel.Sel.Name]
					if !ok || len(call.Args) <= idx {
						return true
					}
					// A call forwarding a path it received as a parameter
					// is a PASS-THROUGH, not a call site: internal/write's
					// funnel and each adapter's send wrapper both do it. The
					// real sites are the callers that built the path, and
					// they are inventoried on their own. Counting the funnel
					// too would add an unreadable template that no amount of
					// resolution could ever fix.
					if id, ok := call.Args[idx].(*ast.Ident); ok && sc.params[id.Name] {
						return true
					}
					tmpl := sc.reconstruct(call.Args[idx])
					pos := fset.Position(call.Lparen)
					sites = append(sites, Site{
						File:     filepath.ToSlash(name),
						Line:     pos.Line,
						Template: tmpl,
						Dynamic:  isDynamic(tmpl),
						Partial:  !isDynamic(tmpl) && strings.HasPrefix(tmpl, "{}"),
					})
					return true
				})
			}
		}
	}
	return sites, nil
}

// isDynamic reports a template with no literal segment at all: nothing about
// it can be matched, so matching it would be a coin toss reported as a fact.
func isDynamic(tmpl string) bool {
	return strings.Trim(tmpl, "{}/") == ""
}

// pathHelpers finds functions in this file whose body ends in a return of a
// constant-shaped path, and records that shape.
//
// This is not a refinement. internal/bitbucket.Base returns
// Sprintf("/rest/api/1.0/projects/%s/repos/%s", ...) and each adapter has its
// own base method. Treating either as an opaque wildcard collapses about
// twenty Bitbucket call sites to "{}/pull-requests", which matches nothing and
// would report twenty correct sites as violations -- the exact shape that gets
// a check switched off.
func pathHelpers(file *ast.File) map[string]string { return pathHelpersWith(file, nil) }

// pathHelpersWith resolves this file's helpers, using `known` for any helper
// they themselves call.
func pathHelpersWith(file *ast.File, known map[string]string) map[string]string {
	out := map[string]string{}
	for _, d := range file.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Body == nil || len(fn.Body.List) == 0 {
			continue
		}
		ret, ok := fn.Body.List[len(fn.Body.List)-1].(*ast.ReturnStmt)
		if !ok || len(ret.Results) == 0 {
			continue
		}
		// Parameters resolve to wildcards, which is right: a helper taking a
		// prefix cannot know what it will be handed.
		sc := newScope(fn, known)
		shape := sc.reconstruct(ret.Results[0])
		if shape != "" && !isDynamic(shape) && strings.HasPrefix(shape, "/") {
			out[fn.Name.Name] = shape
		}
	}
	return out
}

// scope resolves names within ONE function.
type scope struct {
	helpers map[string]string
	// locals are names bound in this function to a constant-shaped path.
	locals map[string]string
	// params are this function's parameter names. A parameter's value comes
	// from a caller and is unknowable here, so it must resolve to a wildcard
	// and must never fall through to a same-named local elsewhere.
	params map[string]bool
}

func newScope(fn *ast.FuncDecl, helpers map[string]string) *scope {
	sc := &scope{helpers: helpers, locals: map[string]string{}, params: map[string]bool{}}
	if fn.Type != nil && fn.Type.Params != nil {
		for _, f := range fn.Type.Params.List {
			for _, n := range f.Names {
				sc.params[n.Name] = true
			}
		}
	}
	// Bindings are collected before use rather than lazily, so a name reads
	// the same wherever in the function it appears.
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		as, ok := n.(*ast.AssignStmt)
		if !ok {
			return true
		}
		for i, lhs := range as.Lhs {
			nm, ok := lhs.(*ast.Ident)
			if !ok || i >= len(as.Rhs) || sc.params[nm.Name] {
				continue
			}
			if v := sc.reconstruct(as.Rhs[i]); v != "{}" && !isDynamic(v) {
				sc.locals[nm.Name] = v
			}
		}
		return true
	})
	return sc
}

// reconstruct turns a path expression into a template, treating every operand
// it cannot read as "{}".
func (sc *scope) reconstruct(e ast.Expr) string {
	switch v := e.(type) {
	case *ast.BasicLit:
		if v.Kind == token.STRING {
			if s, err := strconv.Unquote(v.Value); err == nil {
				return s
			}
		}
		return "{}"
	case *ast.BinaryExpr:
		if v.Op == token.ADD {
			return sc.reconstruct(v.X) + sc.reconstruct(v.Y)
		}
		return "{}"
	case *ast.ParenExpr:
		return sc.reconstruct(v.X)
	case *ast.CallExpr:
		return sc.reconstructCall(v)
	case *ast.Ident:
		if sc.params[v.Name] {
			return "{}"
		}
		if s, ok := sc.locals[v.Name]; ok {
			return s
		}
		return "{}"
	}
	return "{}"
}

func (sc *scope) reconstructCall(call *ast.CallExpr) string {
	name := ""
	switch f := call.Fun.(type) {
	case *ast.Ident:
		name = f.Name
	case *ast.SelectorExpr:
		name = f.Sel.Name
	}
	// fmt.Sprintf: the format string is the shape, and each verb takes its
	// own argument's reconstruction rather than a blind wildcard. That is what
	// resolves Sprintf("%s/pull-requests/%s", base, id) -- wildcarding the
	// first verb would throw away the base the helper just resolved.
	if name == "Sprintf" && len(call.Args) > 0 {
		if lit, ok := call.Args[0].(*ast.BasicLit); ok && lit.Kind == token.STRING {
			if f, err := strconv.Unquote(lit.Value); err == nil {
				args := make([]string, 0, len(call.Args)-1)
				for _, a := range call.Args[1:] {
					args = append(args, sc.reconstruct(a))
				}
				return expandFormat(f, args)
			}
		}
	}
	if sc.helpers != nil {
		if s, ok := sc.helpers[name]; ok {
			return s
		}
	}
	if s, ok := knownCrossPackageHelpers[name]; ok {
		return s
	}
	return "{}"
}

// knownCrossPackageHelpers are path helpers declared in a DIFFERENT package
// from the one being walked, which a parse-only walk cannot follow.
//
// It holds exactly one name, and deliberately: `base` used to be here too, and
// that was a bug rather than a shortcut. Two packages declare a method of that
// name returning different prefixes, so a name-keyed table gave githubv3
// bitbucketv1's Bitbucket path -- a template that matched the wrong thing
// rather than failing to match. Same-package helpers are resolved from the
// package itself now, which has no such ambiguity.
var knownCrossPackageHelpers = map[string]string{
	// internal/bitbucket.Base, called from internal/cli.
	"Base": "/rest/api/1.0/projects/{}/repos/{}",
}

// expandFormat turns a Sprintf format into a template, substituting each
// argument's own reconstruction for its verb. An argument that could not be
// reconstructed is already "{}", so the wildcard case falls out rather than
// being a separate rule.
func expandFormat(f string, args []string) string {
	var b strings.Builder
	arg := 0
	for i := 0; i < len(f); i++ {
		if f[i] != '%' {
			b.WriteByte(f[i])
			continue
		}
		if i+1 < len(f) && f[i+1] == '%' {
			b.WriteByte('%')
			i++
			continue
		}
		for i++; i < len(f); i++ {
			if (f[i] >= 'a' && f[i] <= 'z') || (f[i] >= 'A' && f[i] <= 'Z') {
				break
			}
		}
		if arg < len(args) {
			b.WriteString(args[arg])
		} else {
			b.WriteString("{}")
		}
		arg++
	}
	return b.String()
}
