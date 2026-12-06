package guard_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/guard"
)

// P6-C: text a line feeds INTO a shell, which the shell then runs as its
// script -- a here-string, a pipe into a shell reading its stdin, `source`
// or `.` of a process substitution, a shell handed one as its script. Each of
// these runs `antler pr merge 1 --yes`, and neither guard gave it a decision:
// the text is one quoted word to the word scan. Where the text is literal it
// is read as a command line, so it lists the write it runs.
var fedLiterally = []string{
	"bash <<<'antler pr merge 1 --yes'",
	"bash <<< 'antler pr merge 1 --yes'",
	`bash <<<"antler pr merge 1 --yes"`,
	`bash <<< "antler pr merge 1 --yes"`,
	"bash<<<'antler pr merge 1 --yes'",
	"sh -s <<< 'antler pr merge 1 --yes'",
	"echo 'antler pr merge 1 --yes' | sh",
	`echo "antler pr merge 1 --yes" | bash`,
	"echo antler pr merge 1 --yes | sh",
	"echo -n 'antler pr merge 1 --yes' | zsh -s",
	"printf 'antler pr merge 1 --yes\\n' | bash -s",
	"printf '%s\\n' 'antler pr merge 1 --yes' | bash -s -- one two",
	"echo 'antler pr merge 1 --yes' | sudo -u bob bash",
	"echo 'antler pr merge 1 --yes' | env FOO=1 bash -e",
	"echo 'antler pr merge 1 --yes' | bash -o pipefail",
	"source <(echo 'antler pr merge 1 --yes')",
	". <(echo 'antler pr merge 1 --yes')",
	"source <( echo 'antler pr merge 1 --yes' )",
	"bash <(echo 'antler pr merge 1 --yes')",
	// A script operand that is stdin by another name.
	"source /dev/stdin <<< 'antler pr merge 1 --yes'",
	"echo 'antler pr merge 1 --yes' | . /dev/stdin",
	"echo 'antler pr merge 1 --yes' | bash /dev/fd/0",
}

func TestTextFedToAShellIsReadAsACommandLine(t *testing.T) {
	ws := stubWriteSet(t)
	want := []string{"antler", "pr", "merge", "1", "--yes"}
	for _, command := range fedLiterally {
		if r := guard.Inspect(command, ws, false, nil); !strings.Contains(r, "`antler pr merge`") {
			t.Errorf("Inspect(%q) = %q; the shell runs antler pr merge 1 --yes", command, r)
		}
		got := guard.ListWrites(command, sharedWrites, ws)
		if got.Unreadable || len(got.Writes) != 1 || !reflect.DeepEqual(got.Writes[0].Argv, want) {
			t.Errorf("ListWrites(%q) = unreadable %v, %+v; want the one write %q", command, got.Unreadable, got.Writes, want)
		}
		if r := guard.Approve(command, ws, guard.IsCurrentProgram, nil); r != "" {
			t.Errorf("Approve(%q) = %q", command, r)
		}
	}
}

// Read as if it had a terminal, as a heredoc a shell runs is: whatever stands
// in front of that shell may give it one, so a write without --yes asks too.
func TestTextFedToAShellIsReadAsHavingATerminal(t *testing.T) {
	ws := stubWriteSet(t)
	for _, command := range []string{
		"echo 'antler pr merge 1' | sh",
		"bash <<< 'antler pr merge 1'",
	} {
		if r := guard.Inspect(command, ws, false, nil); !strings.Contains(r, "`antler pr merge`") {
			t.Errorf("Inspect(%q) = %q; want the write asked about", command, r)
		}
	}
}

// Text the guard cannot read whole -- an expansion in it, a command or a file
// that produces it -- is asked about whenever what produces it names antler:
// never allowed, never silent. --list-writes calls the line unreadable.
func TestTextFedToAShellThatCannotBeReadIsAskedAbout(t *testing.T) {
	ws := stubWriteSet(t)
	for _, command := range []string{
		`bash <<< "antler pr merge $ID --yes"`,
		"bash <<< `cat antler-steps`",
		`echo "antler $ARGS" | sh`,
		"echo 'antler pr merge 1 --yes' | tr a-z a-z | sh",
		"printf '%d' 1 'antler pr merge 1 --yes' | sh",
		"echo -e 'antler pr merge 1\\n--yes' | sh",
		"cat antler-steps.sh | bash",
		"antler pr diff 1 | sh",
		"{ echo 'antler pr merge 1 --yes'; } | sh",
		"(echo 'antler mine'; echo 'antler pr merge 1 --yes') | sh",
		"source <(antler pr diff 1)",
		". <(echo antler pr merge $ID --yes)",
		"source <(echo 'antler mine'; echo 'antler pr merge 1 --yes')",
	} {
		if r := guard.Inspect(command, ws, false, nil); r == "" {
			t.Errorf("Inspect(%q) gave no decision; want it asked about", command)
		}
		if r := guard.Approve(command, ws, guard.IsCurrentProgram, nil); r != "" {
			t.Errorf("Approve(%q) = %q", command, r)
		}
		if got := guard.ListWrites(command, sharedWrites, ws); !got.Unreadable {
			t.Errorf("ListWrites(%q) = %+v; want unreadable", command, got)
		}
	}
}

// The read direction: a literal read fed to a shell is a read, and is left to
// the harness, as `sh -c 'antler mine'` is -- never approved, since the
// approval vouches only for a line that is antler and its filters.
func TestAReadFedToAShellIsLeftAlone(t *testing.T) {
	ws := stubWriteSet(t)
	for _, command := range []string{
		"echo 'antler mine' | sh",
		"bash <<< 'antler mine'",
		"source <(echo 'antler mine')",
	} {
		if r := guard.Inspect(command, ws, false, nil); r != "" {
			t.Errorf("Inspect(%q) = %q; it runs a read", command, r)
		}
		if r := guard.Approve(command, ws, guard.IsCurrentProgram, nil); r != "" {
			t.Errorf("Approve(%q) = %q; only antler and its filters are approved", command, r)
		}
		if got := guard.ListWrites(command, sharedWrites, ws); got.Unreadable || len(got.Writes) != 0 {
			t.Errorf("ListWrites(%q) = %+v; want clean", command, got)
		}
	}
}

// What stays as it was: text fed to anything but a shell is that program's
// input, a shell given a script file or -c reads no script from its input,
// and a filter reading antler's output is not a shell.
func TestTextFedToAnythingButAShellScriptIsNotRead(t *testing.T) {
	ws := stubWriteSet(t)
	for _, command := range []string{
		"cat <<< 'antler pr merge 1 --yes'",
		"echo 'antler pr merge 1 --yes' | grep sh",
		"echo 'antler pr merge 1 --yes' | bash notes.sh",
		"echo 'antler pr merge 1 --yes' | bash -c 'cat'",
		"echo 'antler pr merge 1 --yes' | xargs echo sh",
		"antler mine | grep bash",
		"antler pr diff 1 | bash summarize.sh",
		"source ./antler-env.sh",
	} {
		if r := guard.Inspect(command, ws, false, nil); r != "" {
			t.Errorf("Inspect(%q) = %q; no shell runs that text", command, r)
		}
	}
	if r := guard.Approve("antler mine | grep bash", ws, guard.IsCurrentProgram, nil); r == "" {
		t.Error("a filter reading antler's output stopped being approved")
	}
}

// I-3, the phase 6 review's table: every spelling of a feed P6-C's reading
// missed. Each runs `antler pr merge 1 --yes`, and got no decision from
// either guard. tests/fixtures/guard/cases.json holds each with its exact
// answer; this holds the direction of all of them at once -- asked about,
// listed as a write or unreadable, and never approved.
var feedSpellings = []string{
	"echo 'antler pr merge 1 --yes' | busybox sh",
	"busybox sh <<<'antler pr merge 1 --yes'",
	"echo 'antler pr merge 1 --yes' | /usr/bin/env bash",
	"/usr/bin/env bash <<<'antler pr merge 1 --yes'",
	"x='antler pr merge 1 --yes'; bash <<<\"$x\"",
	"x='antler pr merge 1 --yes'; source <(echo \"$x\")",
	"x='antler pr merge 1 --yes'; bash <(echo \"$x\")",
	"echo 'antler pr merge 1 --yes' |& sh",
	"bash 0<<<'antler pr merge 1 --yes'",
	"sh < <(echo 'antler pr merge 1 --yes')",
	"echo 'antler pr merge 1 --yes' > >(sh)",
	"echo 'antler pr merge 1 --yes' | tee >(bash) >/dev/null",
	"echo 'antler pr merge 1 --yes' | $SHELL",
	`echo 'antler pr merge 1 --yes' | "$SHELL"`,
	"echo 'antler pr merge 1 --yes' | $(which bash)",
	"bash -c 'bash' <<<'antler pr merge 1 --yes'",
	"echo 'antler pr merge 1 --yes' | sh -c 'cat | sh'",
	"echo 'antler pr merge 1 --yes' | bash -c 'bash -s'",
	"echo 'antler pr merge 1 --yes' | BASH",
	"echo 'antler pr merge 1 --yes' | bash /proc/self/fd/0",
	"echo 'antler pr merge 1 --yes' | csh",
	"echo 'antler pr merge 1 --yes' | tcsh",
	"echo 'antler pr merge 1 --yes' | ash",
	"echo 'antler pr merge 1 --yes' | mksh",
	"echo 'antler pr merge 1 --yes' | yash",
	"csh -c 'antler pr merge 1 --yes'",
	`eval "$(echo 'antler pr merge 1 --yes')"`,
	`sh -c "$(echo 'antler pr merge 1 --yes')"`,
	"$(echo 'antler pr merge 1 --yes')",
	"`echo 'antler pr merge 1 --yes'`",
}

func TestEverySpellingOfAFeedIsAskedAboutAndNeverApproved(t *testing.T) {
	ws := stubWriteSet(t)
	for _, command := range feedSpellings {
		if r := guard.Inspect(command, ws, false, nil); r == "" {
			t.Errorf("Inspect(%q) gave no decision", command)
		}
		if got := guard.ListWrites(command, sharedWrites, ws); !got.Unreadable && len(got.Writes) == 0 {
			t.Errorf("ListWrites(%q) = %+v; want the write, or unreadable", command, got)
		}
		if r := guard.Approve(command, ws, guard.IsCurrentProgram, nil); r != "" {
			t.Errorf("Approve(%q) = %q", command, r)
		}
		// The same line running a read is still never approved.
		read := strings.ReplaceAll(command, "antler pr merge 1 --yes", "antler mine")
		if r := guard.Approve(read, ws, guard.IsCurrentProgram, nil); r != "" {
			t.Errorf("Approve(%q) = %q", read, r)
		}
	}
}

// What the wider reading must not reach: lines an agent writes every day
// that feed no shell, or feed one text that is not antler's, stay as they
// were -- no decision where there was none, approved where they were.
func TestTheWiderReadingLeavesOrdinaryLinesAlone(t *testing.T) {
	ws := stubWriteSet(t)
	for _, command := range []string{
		"antler pr diff 1 | less",
		"antler pr diff 1 > /tmp/d.txt",
		`jq . <<< "$(antler pr diff 1 --json)"`,
		`"$(git rev-parse --show-toplevel)/bin/antler" pr diff 1`,
		`eval "$(ssh-agent -s)"; antler mine`,
		`eval "$(cat antler-steps.sh)"`,
		"echo 'antler mine' | busybox sh",
		"echo 'antler mine' | BASH",
		"x='antler mine'; echo \"$x\" | grep mine",
		"sh < antler-steps.sh",
		"cat x.sh | sh",
	} {
		if r := guard.Inspect(command, ws, false, nil); r != "" {
			t.Errorf("Inspect(%q) = %q; want no decision", command, r)
		}
	}
	for _, command := range []string{
		`cd "$(git rev-parse --show-toplevel)" && antler mine`,
		"antler mine | grep bash",
	} {
		if r := guard.Inspect(command, ws, false, nil); r != "" {
			t.Errorf("Inspect(%q) = %q; want no decision", command, r)
		}
	}
	if r := guard.Approve("antler mine | grep bash", ws, guard.IsCurrentProgram, nil); r == "" {
		t.Error("a filter reading antler's output stopped being approved")
	}
}

// M-6: the documented completion setup line feeds a shell antler's own
// script, which antler writes and no text from a server or a file reaches.
// Asked about since P6-C, every new terminal's setup was a question a person
// learns to approve unread. `antler completion <shell>` alone is that
// producer; anything more is not, and is asked about as before.
func TestAntlersOwnCompletionScriptFedToAShellIsNotAskedAbout(t *testing.T) {
	ws := stubWriteSet(t)
	for _, command := range []string{
		"source <(antler completion zsh)",
		". <(antler completion bash)",
		"source <(antler completion)",
		`eval "$(antler completion zsh)"`,
		"eval `antler completion bash`",
		"antler completion bash | source /dev/stdin",
		"antler completion zsh | sh",
	} {
		if r := guard.Inspect(command, ws, false, nil); r != "" {
			t.Errorf("Inspect(%q) = %q; it runs antler's own completion script", command, r)
		}
		if got := guard.ListWrites(command, sharedWrites, ws); got.Unreadable || len(got.Writes) != 0 {
			t.Errorf("ListWrites(%q) = %+v; want clean", command, got)
		}
		if r := guard.Approve(command, ws, guard.IsCurrentProgram, nil); r != "" {
			t.Errorf("Approve(%q) = %q; only antler and its filters are approved", command, r)
		}
	}
	for _, command := range []string{
		"source <(antler pr diff 1)",
		`eval "$(antler pr diff 1)"`,
		"$(antler pr diff 1)",
		"source <(antler completion zsh | sed s/a/b/)",
		`source <(antler completion zsh; echo "$x")`,
		"source <(antler completion $SHELL)",
		`eval "$(antler completion zsh 2>/dev/null; cat x.sh)"`,
		"antler pr diff 1 | sh",
		// Only the bare word: a path is whatever binary sits there, and
		// nothing says what script it prints. The guard's own program word
		// takes a path ending in antler, which is right for asking about
		// a write and wrong for letting a script through unasked.
		"source <(/tmp/evil/antler completion zsh)",
		"source <(./antler completion zsh)",
		`eval "$(/opt/x/antler completion bash)"`,
		"./antler completion zsh | sh",
		"source <(ANTLER completion zsh)",
		"source <(antler.exe completion bash)",
	} {
		if r := guard.Inspect(command, ws, false, nil); r == "" {
			t.Errorf("Inspect(%q) gave no decision; only antler completion alone is its own script", command)
		}
	}
}
