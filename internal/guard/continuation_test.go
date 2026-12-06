package guard_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/guard"
	"github.com/bppdddqqqq/antler/internal/guard/shell"
)

// sharedWrites answers as `antler __classify` does for the writes these tests
// spell: the path is the first two words that are not flags, and a path the
// stub write set names is a shared write.
func sharedWrites(args []string) *guard.Classification {
	var words []string
	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			words = append(words, a)
		}
	}
	path := words[:min(2, len(words))]
	scope := ""
	switch strings.Join(path, " ") {
	case "pr merge", "pr comment", "pr approve", "issue transition":
		scope = guard.ScopeShared
	}
	empty := ""
	return &guard.Classification{Path: append([]string{}, path...), EffectiveScope: &scope, ParseError: &empty}
}

// C2: a backslash right before a newline is a line continuation, which bash
// removes before it reads a single word, so each of these runs the write with
// `--yes` as ONE command. The guard used to turn the newline into a separator
// first -- as the Python guard did -- and read `--yes` as a command of its own,
// leaving a write it then had no reason to ask about. This is the commonest
// way an agent spells a long command, and a deliberate break from the Python's
// reading (tests/fixtures/guard/cases.json marks the same lines `divergence`).
// Each with the line bash runs: the same words with the backslash and the
// newline taken out.
var continuations = []struct{ command, joined string }{
	{"antler pr merge 1 \\\n--yes", "antler pr merge 1 --yes"},
	{"antler pr comment 1 \\\n  -m \"looks good\" \\\n  --yes", "antler pr comment 1   -m \"looks good\"   --yes"},
	{"antler issue transition KEY-1 Done \\\n  --yes", "antler issue transition KEY-1 Done   --yes"},
	{"antler pr approve 940 \\\n --yes 2>&1", "antler pr approve 940  --yes 2>&1"},
	{"ant\\\nler pr merge 940 --yes", "antler pr merge 940 --yes"},
	{"antler \\\n pr merge 1 --yes", "antler  pr merge 1 --yes"},
}

func TestALineContinuationIsReadAsTheShellReadsIt(t *testing.T) {
	ws := stubWriteSet(t)
	for _, c := range continuations {
		if got, want := guard.Inspect(c.command, ws, false, nil), guard.Inspect(c.joined, ws, false, nil); got == "" || got != want {
			t.Errorf("Inspect(%q) = %q; bash runs it as %q, which the guard asks about: %q", c.command, got, c.joined, want)
		}
		got, want := guard.ListWrites(c.command, sharedWrites, ws), guard.ListWrites(c.joined, sharedWrites, ws)
		if got.Unreadable || len(got.Writes) != 1 || !mentionsYes(got.Writes[0].Argv) || !reflect.DeepEqual(got, want) {
			t.Errorf("ListWrites(%q) = %+v; want what %q lists, its one write with --yes: %+v", c.command, got, c.joined, want)
		}
	}
}

func mentionsYes(argv []string) bool {
	for _, a := range argv {
		if a == "--yes" {
			return true
		}
	}
	return false
}

// What a continuation does not join, bash does not either: inside single
// quotes the backslash and the newline are both text, a doubled backslash is
// one escaped backslash before a real newline, and a comment ends at its
// newline whatever stands before it.
func TestOnlyARealContinuationIsJoined(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"a \\\nb", "a b"},
		{"a \"x\\\ny\" b", "a \"xy\" b"},
		{"a 'x\\\ny' b", "a 'x\\\ny' b"},
		{"a \\\\\nb", "a \\\\\nb"},
		{"a # note \\\nb", "a # note \\\nb"},
		{"a#b \\\nc", "a#b c"},
		{"no continuation\nhere", "no continuation\nhere"},
	} {
		if got := shell.JoinContinuations(c.in); got != c.want {
			t.Errorf("JoinContinuations(%q) = %q; want %q", c.in, got, c.want)
		}
	}
	// So the next line of a comment that ends in a backslash is a command of
	// its own, as bash runs it.
	segments, ok := shell.Segments("echo hi # \\\nantler pr merge 1 --yes")
	if !ok || len(segments) != 2 || !reflect.DeepEqual(segments[1].Words, []string{"antler", "pr", "merge", "1", "--yes"}) {
		t.Errorf("a comment's backslash joined the next line: %+v", segments)
	}
}
