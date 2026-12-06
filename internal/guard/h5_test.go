package guard_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/guard"
)

// H5: spellings that reach antler and got no decision while the guard was
// Python. Asking is the answer for each; letting one through unasked is not.
func TestEverySpellingThatRunsAntlerIsRead(t *testing.T) {
	ws := stubWriteSet(t)
	for _, command := range []string{
		// Windows runs antler.exe, and a case-insensitive filesystem (macOS,
		// Windows) runs ANTLER as antler.
		"antler.exe pr merge 1 --yes",
		"ANTLER pr merge 1 --yes",
		"Antler.EXE pr merge 1 --yes",
		`"C:\tools\antler.exe" pr merge 1 --yes`,
		"/usr/local/bin/ANTLER pr merge 1 --yes",
		// ANSI-C and locale quoting: shlex keeps the `$`, bash drops it.
		"$'antler' pr merge 1 --yes",
		`$"antler" pr merge 1 --yes`,
		"an$'tler' pr merge 1 --yes",
	} {
		if guard.Inspect(command, ws, false, nil) == "" {
			t.Errorf("%q was not asked about", command)
		}
		if guard.Approve(strings.Replace(command, "pr merge 1 --yes", "mine", 1), ws, guard.IsCurrentProgram, nil) != "" {
			t.Errorf("%q's read was approved: only the bare name is vouched for", command)
		}
	}
	if !guard.MentionsAProgram("ANTLER pr merge 1 --yes") {
		t.Error("an upper-case antler skipped the reading")
	}
}

// xargs and parallel hand antler words the guard cannot see: whatever comes
// in on their input is appended, `--yes` or `--dry-run=false` included, so no
// visible argument settles what runs.
func TestAntlerFedItsArgumentsByXargsIsAskedAbout(t *testing.T) {
	ws := stubWriteSet(t)
	for _, command := range []string{
		"echo pr merge 1 --yes | xargs antler",
		"echo EXAMPLE-1 | xargs antler issue",
		"cat ids | xargs -n1 antler pr merge --dry-run",
		"xargs -I{} antler pr merge {} --yes < ids",
		"ls | parallel antler",
		"ls | /usr/bin/xargs /opt/bin/antler.exe",
	} {
		reason := guard.Inspect(command, ws, false, nil)
		if reason == "" {
			t.Errorf("%q was not asked about", command)
			continue
		}
		if !strings.Contains(command, "pr merge {}") && !strings.Contains(reason, "input") {
			t.Errorf("%q: the reason does not say the arguments come from input: %q", command, reason)
		}
		if lw := guard.ListWrites(command, func([]string) *guard.Classification {
			return &guard.Classification{EffectiveScope: new(string), ParseError: new(string)}
		}, ws); !lw.Unreadable && len(lw.Writes) == 0 {
			t.Errorf("--list-writes called %q clean", command)
		}
	}
	// Without a write set the reason is still that it cannot be read.
	if guard.Inspect("echo x | xargs antler", nil, false, nil) == "" {
		t.Error("no write set, and xargs antler passed")
	}
}

// A literal tab splits the word: the shell runs `an` with `ler` as its first
// argument, so there is no antler to gate and no decision to give. `an\tler`
// -- a backslash and a t -- is antler, and is asked about.
func TestALiteralTabInTheNameRunsAnotherProgram(t *testing.T) {
	ws := stubWriteSet(t)
	if r := guard.Inspect("an\tler pr merge 1 --yes", ws, false, nil); r != "" {
		t.Errorf("a tab-split name was asked about: %q", r)
	}
	if guard.Inspect(`an\tler pr merge 1 --yes`, ws, false, nil) == "" {
		t.Error(`an\tler was not asked about`)
	}
}

// Folding case costs the full reading for prose that names the program in
// capitals, and still gives it no decision.
func TestAnUpperCaseNameInProseIsReadAndLeftAlone(t *testing.T) {
	ws := stubWriteSet(t)
	loaded := false
	h := guard.Hook{
		WriteSet:  func() *guard.WriteSet { loaded = true; return ws },
		IsProgram: func(any) func(string) bool { return guard.IsCurrentProgram },
	}
	var out strings.Builder
	h.Main(strings.NewReader(`{"tool_name": "Bash", "tool_input": {"command": "echo 'ANTLER is upper case and not the program'"}}`), &out)
	if !loaded || out.String() != "" {
		t.Errorf("loaded %v, decision %q; want the reading and no decision", loaded, out.String())
	}
}

// The package comment's out-of-scope list, held to what it says: each gets no
// decision. If one of these starts being asked about, the comment is wrong.
func TestWhatIsOutOfScopeGetsNoDecision(t *testing.T) {
	ws := stubWriteSet(t)
	h := guard.Hook{
		WriteSet:  func() *guard.WriteSet { return ws },
		IsProgram: func(any) func(string) bool { return guard.IsCurrentProgram },
	}
	decide := func(command string) string {
		body, _ := json.Marshal(map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": command}})
		var out strings.Builder
		h.Main(strings.NewReader(string(body)), &out)
		return out.String()
	}
	for _, command := range []string{
		"alias x=antler; x pr 940 merge --yes",
		"A=antler; $A pr merge 940 --yes",
		`perl -e 'system("antler pr 940 merge --yes")'`,
		`git commit -m "explain why antler pr merge needs a gate"`,
		"antle? pr merge 1 --yes",
		"ant{l,}er pr merge 1 --yes",
		`$'\x61ntler' pr merge 1 --yes`,
		"cat <<'EOF'\nantler pr merge 1 --yes\nEOF",
		"cat <<< 'antler pr merge 1 --yes'",
		"echo 'antler pr merge 1 --yes' | bash notes.sh",
		"bash antler-steps.sh",
		"sh < antler-steps.sh",
		"source antler-steps.sh",
		// A substitution run as a command line whose text names antler only
		// in a file's name, never as a program.
		`eval "$(cat antler-steps.sh)"`,
		// A command the shell finds another way than its word.
		"exec 3<<<'antler pr merge 1 --yes'; bash /dev/fd/3",
		`echo 'antler pr merge 1 --yes' | bash -c 'f() { bash; }; f'`,
	} {
		if got := decide(command); got != "" {
			t.Errorf("%q, out of scope, got %s", command, got)
		}
	}
	for _, command := range []string{
		"$ANTLER pr merge 1 --yes", "$(echo antler) pr merge 1 --yes",
		"eval $(echo antler pr merge 1 --yes)", "cat antler-steps.sh | sh",
		// Out of scope until fix wave 6 (I-3): a command substitution's
		// output the shell runs, its text naming antler as a program.
		`eval "$(echo 'antler pr merge 1 --yes')"`,
		`sh -c "$(echo 'antler pr merge 1 --yes')"`,
		"$(echo 'antler pr merge 1 --yes')",
	} {
		if got := decide(command); !strings.Contains(got, `"ask"`) {
			t.Errorf("%q, which the comment says is read, got %q", command, got)
		}
	}
}

// Only antler is antler. atl and atl-py -- its names before it was antler --
// are other programs now, and a line naming one, or naming Atlassian, never
// reaches the reading: that fast path is the guard's whole cost outside
// antler work.
func TestOnlyAntlerIsAProgram(t *testing.T) {
	ws := stubWriteSet(t)
	for _, command := range []string{
		"atl pr merge 940 --yes",
		"atl-py pr merge 940",
		"/Users/me/.local/bin/atl pr merge 940",
		"curl -s https://example.atlassian.net/rest/api/2/issue/PROJ-1",
	} {
		if guard.MentionsAProgram(command) {
			t.Errorf("MentionsAProgram(%q) = true", command)
		}
		if got := guard.Inspect(command, ws, false, nil); got != "" {
			t.Errorf("Inspect(%q) = %q; want no decision", command, got)
		}
	}
}
