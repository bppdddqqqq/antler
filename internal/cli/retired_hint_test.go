package cli

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/config"
)

// A hint tells a person what to type next, so it names the command as --help
// and the agent-facing files advertise it: the grouped form. The retired flat
// names still resolve, as hidden twins, which is exactly why a hint spelling
// one kept working and nothing noticed -- `antler pr diff` said "with code: antler
// pr-diff 823 --full" for as long as the grouping has existed (found
// 2026-09-25, running antler live). Seven hints did, and only one golden pinned
// any of them.
//
// The names come from the registry rather than a list here, so a command
// retired later is covered the day it is. Only string literals are read:
// comments may name the old spelling, and do, to explain why it still exists.
func TestNoHintNamesARetiredCommand(t *testing.T) {
	var names []string
	for _, r := range registry(config.Builtin()) {
		names = append(names, r.retired...)
		if r.group == "" {
			continue
		}
		// A grouped command's aliases hang off its retired twin (move), so
		// they are retired spellings too.
		if len(r.retired) > 0 {
			names = append(names, r.aliases...)
		}
	}
	if len(names) < 30 {
		t.Fatalf("found only %d retired names in the registry; the walk would check almost nothing", len(names))
	}
	for i, n := range names {
		names[i] = regexp.QuoteMeta(n)
	}
	// "antler <name>" as a whole word: `antler issue attachment-get` is the grouped
	// form and must not match `attachment-get`, and `antler prs` must not match
	// inside `antler prs-something` that does not exist.
	bad := regexp.MustCompile(`\bantler (` + strings.Join(names, "|") + `)(\s|$|['"\x60])`)

	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	checked := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			checked++
			if m := bad.FindString(lit.Value); m != "" {
				t.Errorf("%s: a string tells the reader to type %q, a retired name; use the grouped form",
					fset.Position(lit.Pos()), strings.TrimSpace(m))
			}
			return true
		})
	}
	if checked < 100 {
		t.Fatalf("read only %d string literals; the walk is not looking at the package", checked)
	}
}
