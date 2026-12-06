package pkg_test

import (
	"errors"
	"go/build"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

const modulePath = "github.com/bppdddqqqq/antler"

// allowedLeaves are the internal/ packages a pkg/ file may import (spec D2).
// They stay internal because the CLI uses them too; moving them would make a
// CLI convenience part of the public API.
var allowedLeaves = map[string]bool{
	"internal/envvar":    true,
	"internal/version":   true,
	"internal/bitbucket": true,
}

// forbidden are the packages the iOS closure of pkg/... must never reach.
// internal/write is the one that matters most: a pkg/ file that could name
// write.Confirm could construct, skip or weaken the CLI's gate.
var forbidden = map[string]bool{
	"internal/secret": true, "internal/term": true, "internal/write": true,
	"internal/state": true, "internal/cli": true, "internal/tui": true,
	"internal/mcp": true, "internal/pack": true, "internal/ci": true,
	"internal/create": true, "internal/jira": true, "internal/render": true,
	"internal/conformance": true,
}

// TestPkgImportsStayInsideTheBoundary is how the gate stays out of pkg/
// structurally (spec D2): a pkg/ file cannot name internal/write, so nothing
// in pkg/ can construct, skip or weaken the CLI's confirmation. It also holds
// pkg/ to pure Go: a cgo file anywhere in the closure is a breach.
func TestPkgImportsStayInsideTheBoundary(t *testing.T) {
	for _, v := range boundaryViolations(".", modulePath) {
		t.Error(v)
	}
}

// TestTheBoundaryBites plants pkg-shaped trees and requires each breach to be
// reported, so a walk that silently stops seeing imports cannot pass the
// test above.
func TestTheBoundaryBites(t *testing.T) {
	const mod = "example.invalid/m"
	cases := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{
			name:  "a pkg/ file importing the gate",
			files: map[string]string{"pkg/a/a.go": "package a\nimport _ \"" + mod + "/internal/write\"\n"},
			want:  "pkg/a imports " + mod + "/internal/write",
		},
		{
			name:  "a third-party module",
			files: map[string]string{"pkg/b/b.go": "package b\nimport _ \"golang.org/x/sys/unix\"\n"},
			want:  "pkg/b imports golang.org/x/sys/unix",
		},
		{
			// GOOS=ios satisfies the darwin tag, so a darwin-only file is
			// compiled into the app and its imports count.
			name: "a darwin-only file the ios build selects",
			files: map[string]string{
				"pkg/c/c.go":        "package c\n",
				"pkg/c/c_darwin.go": "package c\nimport _ \"" + mod + "/internal/term\"\n",
			},
			want: "pkg/c imports " + mod + "/internal/term",
		},
		{
			name: "a forbidden package reached through an allowed leaf",
			files: map[string]string{
				"pkg/d/d.go":                "package d\nimport _ \"" + mod + "/internal/envvar\"\n",
				"internal/envvar/envvar.go": "package envvar\nimport _ \"" + mod + "/internal/secret\"\n",
			},
			want: "pkg/d -> internal/envvar -> internal/secret",
		},
		{
			// A cgo build of the app (gomobile, Xcode) would compile this file
			// even though CGO_ENABLED=0 skips it, so its imports must be seen
			// and the cgo itself is a breach: pkg/ is pure Go.
			name: "a cgo file importing the gate",
			files: map[string]string{
				"pkg/f/f.go": "package f\nimport \"C\"\nimport _ \"" + mod + "/internal/write\"\n",
			},
			want: "pkg/f/f.go uses cgo",
		},
		{
			name: "a cgo file's imports are held to the rule",
			files: map[string]string{
				"pkg/g/g.go": "package g\nimport \"C\"\nimport _ \"" + mod + "/internal/write\"\n",
			},
			want: "pkg/g imports " + mod + "/internal/write",
		},
		{
			name:  "no package at all",
			files: map[string]string{"pkg/boundary_test.go": "package pkg_test\n"},
			want:  "no pkg package found",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := plant(t, c.files)
			got := boundaryViolations(filepath.Join(dir, "pkg"), mod)
			for _, v := range got {
				if strings.Contains(v, c.want) {
					return
				}
			}
			t.Fatalf("want a violation containing %q, got %q", c.want, got)
		})
	}

	// The ios selection is not vacuous: an ios-excluded file is not counted.
	dir := plant(t, map[string]string{
		"pkg/e/e.go":       "package e\n",
		"pkg/e/e_linux.go": "package e\nimport _ \"" + mod + "/internal/term\"\n",
	})
	if got := boundaryViolations(filepath.Join(dir, "pkg"), mod); len(got) != 0 {
		t.Fatalf("a linux-only file is not built for ios, but was reported: %q", got)
	}
}

// plant writes files (slash paths relative to a fresh module root) and
// returns that root.
func plant(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// boundaryViolations walks every package under root (the module's pkg/
// directory) as the compiler would select its files for ios/arm64, and
// follows the module-internal imports into their directories (a module path
// maps to <root>/../<rest of path>). It returns one line per breach.
func boundaryViolations(root, modulePath string) []string {
	root, err := filepath.Abs(root)
	if err != nil {
		return []string{err.Error()}
	}
	moduleRoot := filepath.Dir(root)

	// go/build with GOOS=ios selects files the way the compiler would for the
	// app, so a darwin-only file that pkg/ must not reach is seen as reached.
	// CgoEnabled is true for selection only (go/build parses, it never runs
	// cgo): with it false a cgo file is silently dropped, yet a cgo build of
	// the app (gomobile, Xcode) would compile it. Seen, it is a breach below.
	ctx := build.Default
	ctx.GOOS, ctx.GOARCH, ctx.CgoEnabled = "ios", "arm64", true

	var out []string
	rel := func(dir string) string {
		r, _ := filepath.Rel(moduleRoot, dir)
		return filepath.ToSlash(r)
	}
	// visited holds every module-relative directory already walked, so the
	// closure is followed once however many pkg/ packages share a leaf.
	visited := map[string]bool{}
	var walk func(dir string, chain []string)
	walk = func(dir string, chain []string) {
		name := rel(dir)
		if visited[name] {
			return
		}
		visited[name] = true
		p, err := ctx.ImportDir(dir, 0)
		if err != nil {
			var noGo *build.NoGoError
			if errors.As(err, &noGo) {
				return
			}
			out = append(out, name+": "+err.Error())
			return
		}
		// pkg/ is pure Go: cgo would make the app's build depend on a C
		// toolchain and hide imports from a CGO_ENABLED=0 build.
		for _, f := range p.CgoFiles {
			out = append(out, name+"/"+f+" uses cgo")
		}
		chain = append(chain, name)
		for _, imp := range p.Imports { // non-test imports only, cgo files included
			first, _, _ := strings.Cut(imp, "/")
			if imp == "C" {
				continue // reported above, file by file
			}
			if !strings.Contains(first, ".") {
				continue // the standard library
			}
			sub, ok := strings.CutPrefix(imp, modulePath+"/")
			if !ok {
				out = append(out, name+" imports "+imp)
				continue
			}
			switch {
			case forbidden[sub]:
				out = append(out, name+" imports "+imp+" (forbidden: "+strings.Join(append(chain[:len(chain):len(chain)], sub), " -> ")+")")
			case strings.HasPrefix(sub, "pkg/") || allowedLeaves[sub]:
				walk(filepath.Join(moduleRoot, filepath.FromSlash(sub)), chain)
			default:
				out = append(out, name+" imports "+imp)
			}
		}
	}

	var dirs []string
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && path != root && (d.Name() == "testdata" || strings.HasPrefix(d.Name(), ".") || strings.HasPrefix(d.Name(), "_")) {
			return filepath.SkipDir
		}
		if d.IsDir() {
			dirs = append(dirs, path)
		}
		return nil
	})
	if err != nil {
		return append(out, err.Error())
	}
	found := 0
	for _, dir := range dirs {
		// go/build reports a test-only directory (pkg/ itself) as a package,
		// so only one with a non-test file counts.
		if p, err := ctx.ImportDir(dir, 0); err == nil && len(p.GoFiles)+len(p.CgoFiles) > 0 {
			found++
		}
		walk(dir, nil)
	}
	// An empty walk would pass every check above, so it is a breach itself.
	if found == 0 {
		out = append(out, "no pkg package found under "+root)
	}
	sort.Strings(out)
	return out
}
