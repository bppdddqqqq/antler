package guard_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/guard"
	"github.com/bppdddqqqq/antler/internal/guard/shell"
)

// I3: spellings bash runs a write through that the guard -- Python before, Go
// after -- read no write in, so it gave no decision and --list-writes called
// the line clean. Each is asked about now, and lists the write it runs.
var unreadSpellings = []string{
	// Process substitution: `<(` and `>(` open a command as `$(` does.
	"cat <(antler pr merge 1 --yes)",
	"diff <(antler mine) <(antler pr merge 1 --yes)",
	// A substitution that opens inside a word, not at its start.
	"echo x$(antler pr merge 1 --yes)",
	"echo --msg=$(antler pr merge 1 --yes)",
	"echo x`antler pr merge 1 --yes`",
	"echo ${x:-$(antler pr merge 1 --yes)}",
	// A quoted heredoc's body is text to the command it feeds; fed to a shell,
	// that text is a script, and it runs.
	"bash <<'EOF'\nantler pr merge 1 --yes\nEOF",
	// `--` ends a shell's options; the command string is the word after it.
	"sh -c -- 'antler pr merge 1 --yes'",
}

func TestASpellingBashRunsAWriteThroughIsRead(t *testing.T) {
	ws := stubWriteSet(t)
	want := []string{"antler", "pr", "merge", "1", "--yes"}
	for _, command := range unreadSpellings {
		if guard.Inspect(command, ws, false, nil) == "" {
			t.Errorf("Inspect(%q) gave no decision: bash runs antler pr merge 1 --yes", command)
		}
		got := guard.ListWrites(command, sharedWrites, ws)
		if got.Unreadable || len(got.Writes) != 1 || !reflect.DeepEqual(got.Writes[0].Argv, want) {
			t.Errorf("ListWrites(%q) = unreadable %v, %+v; want the one write %q", command, got.Unreadable, got.Writes, want)
		}
	}
}

// What the same reading must leave alone: a quoted heredoc fed to anything but
// a shell is still prose (a commit message, a doc written through cat), a
// substitution in single quotes or behind a backslash is text, and one at a
// word's start is read once, by the word scan, so --list-writes does not name
// its write twice.
func TestTheNewReadingsStayWhereTheShellRuns(t *testing.T) {
	ws := stubWriteSet(t)
	for _, command := range []string{
		"cat <<'EOF'\nantler pr merge 1 --yes\nEOF",
		"git commit -F - <<'EOF'\nGate antler pr merge 1 --yes\nEOF",
		"cat > notes.md <<'EOF'\nantler pr merge 1 --yes\nEOF\nbash -n notes.sh",
		"echo 'x$(antler pr merge 1 --yes)'",
		"echo x\\$(antler pr merge 1 --yes)",
		"echo hi # x$(antler pr merge 1 --yes)",
	} {
		if r := guard.Inspect(command, ws, false, nil); r != "" {
			t.Errorf("Inspect(%q) = %q; the shell runs no write there", command, r)
		}
	}
	for _, command := range []string{
		"x=$(antler pr merge 1 --yes)",
		"$(antler pr merge 1 --yes)",
		"(antler pr merge 1 --yes)",
		"`antler pr merge 1 --yes`",
	} {
		if got := guard.ListWrites(command, sharedWrites, ws); len(got.Writes) != 1 {
			t.Errorf("ListWrites(%q) = %+v; want the one write, once", command, got.Writes)
		}
	}
	// A shell fed through a pipe reads the heredoc too.
	if guard.Inspect("cat <<'EOF' | bash\nantler pr merge 1 --yes\nEOF", ws, false, nil) == "" {
		t.Error("a heredoc piped into bash was not read")
	}
}

func TestMidWordSubstitutions(t *testing.T) {
	for _, c := range []struct {
		in   string
		want []string
	}{
		{"echo x$(a b) y", []string{"a b"}},
		{"echo --m=$(a) `b` x`c`", []string{"a", "c"}},
		{"$(echo x$(a))", []string{"a"}},
		{"`echo x$(a)`", []string{"a"}},
		{"x=$(a) y=<(b)", []string{"b"}},
		{"echo ${v:-$(a)}", []string{"a"}},
		{"cat <(a) >(b) ((c))", nil},
		{"echo 'x$(a)' \"y$(b)\" x\\$(c)", nil},
		{"echo # x$(a)\necho y$(b)", []string{"b"}},
	} {
		got := shell.MidWordSubstitutions(c.in)
		if len(got) == 0 && len(c.want) == 0 {
			continue
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("MidWordSubstitutions(%q) = %q; want %q", c.in, got, c.want)
		}
	}
}

func TestQuotedHeredocsSayWhatLineFeedsThem(t *testing.T) {
	got := shell.QuotedHeredocs("cd x && bash <<'EOF' | tee log\nantler a\nantler b\nEOF\ncat <<\"X\"\nprose\nX\ncat <<U\nkept\nU")
	want := []shell.Heredoc{
		{Line: "cd x && bash <<'EOF' | tee log", Body: "antler a\nantler b\n"},
		{Line: "cat <<\"X\"", Body: "prose\n"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("QuotedHeredocs = %q; want %q", got, want)
	}
}

// M9: an antler whose command comes from an expansion is the hazard xargs is
// (H5): the shell splits `$ARGS` into whatever words it holds, `--yes`
// included, so no visible word says what runs. It is asked about where the
// expansion stands in the command's place -- first, or straight after a noun
// a write is filed under -- and --list-writes calls it unreadable.
func TestACommandFromAnExpansionIsAskedAbout(t *testing.T) {
	ws := stubWriteSet(t)
	for _, command := range []string{
		"antler $(cat args)",
		"antler $ARGS",
		"antler \"$CMD\" 940 --yes",
		"antler `cat args`",
		"antler issue $KEY",
		"antler pr $VERB 1 --yes",
		"antler --for $ORG pr 1",
	} {
		reason := guard.Inspect(command, ws, false, nil)
		if reason == "" || !strings.Contains(reason, "expansion") {
			t.Errorf("Inspect(%q) = %q; want it asked about as a command from an expansion", command, reason)
		}
		if got := guard.ListWrites(command, sharedWrites, ws); !got.Unreadable {
			t.Errorf("ListWrites(%q) = %+v; want unreadable", command, got)
		}
	}
	// Once the command is visible, an expansion is one of its arguments: a
	// read stays a read, and a visible write keeps its own reason.
	for _, command := range []string{
		"antler issue comments $KEY",
		"antler pr diff $ID",
		"antler issues --project \"$P\"",
		"antler mine > \"$OUT\"",
		"antler pr 823 $FLAGS",
	} {
		if r := guard.Inspect(command, ws, false, nil); r != "" {
			t.Errorf("Inspect(%q) = %q; the command is visible and reads", command, r)
		}
	}
	if r := guard.Inspect("antler pr merge $ID --yes", ws, false, nil); !strings.Contains(r, "pr merge") {
		t.Errorf("a visible write lost its own reason: %q", r)
	}
}
