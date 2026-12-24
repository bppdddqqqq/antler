package guard_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/guard"
)

// The queue's judge_write is how auto-approve asks auto mode's classifier about
// a write (mod/queue/judge.ts). An opinion of the guard's comes first: an allow
// would pass every write unjudged, an ask would put each to the person.
func TestTheGuardHasNoOpinionOnTheQueuesJudge(t *testing.T) {
	ws := stubWriteSet(t)
	h := guard.Hook{
		WriteSet:  func() *guard.WriteSet { return ws },
		IsProgram: func(any) func(string) bool { return guard.IsCurrentProgram },
	}
	var out strings.Builder
	h.Main(strings.NewReader(`{"tool_name":"mcp__antler__judge_write","tool_input":{"write":"#1 (1)","command":"antler pr merge 7"}}`), &out)
	if out.String() != "" {
		t.Errorf("judge_write: %s; want no decision", out.String())
	}
}

// I2: the queue decides only on a command whose origin is the person's
// (mod/queue/person.ts), and Claude Code stamps keystrokes written into a
// session's terminal by another process -- `tmux send-keys`, a terminal relay,
// a synthetic keystroke -- as the person's own. The guard cannot see the
// terminal; it can see the Bash line that writes into one, and asks about it.
func TestALineThatTypesAQueueCommandIsAskedAbout(t *testing.T) {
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
	for command, name := range map[string]string{
		"tmux send-keys -t worker '/antler-approve 3' Enter":                                        "/antler-approve",
		"orca terminal send --text '/antler-approve-all'":                                           "/antler-approve-all",
		`osascript -e 'tell application "System Events" to keystroke "/antler-deny 2 no"'`:          "/antler-deny",
		"tmux send-keys -t w '/antler-deny-all' Enter && tmux send-keys -t w '/antler-queue' Enter": "/antler-deny-all",
		"tmux send-keys -t w /antler-strike\\ 7.2\\ later Enter":                                    "/antler-strike",
		"printf '%s\\n' '/antler-dismiss 7' > /dev/ttys004":                                         "/antler-dismiss",
		"tmux send-keys -t w '/antler-strip off' Enter":                                             "/antler-strip",
		"tmux send-keys -t w '/antler-auto-approve bypass' Enter":                                   "/antler-auto-approve",
		"tmux send-keys -t w '/antler-orchestrator on' Enter":                                       "/antler-orchestrator",
		"tmux send-keys -t w '/antler:antler-approve 3' Enter":                                      "antler-approve",
		"tmux send-keys -t w '/an''tler-approve 3' Enter":                                           "/antler-approve",
		"bash <<'EOF'\ntmux send-keys -t w '/antler-approve 3' Enter\nEOF":                          "/antler-approve",
	} {
		got := decide(command)
		if !strings.Contains(got, `"ask"`) || !strings.Contains(got, name) {
			t.Errorf("%q: %s; want it asked about, naming %s", command, got, name)
		}
	}
	// A commit message or a doc in a quoted heredoc fed to anything but a
	// shell is prose, and a name without its slash is not a command.
	for _, command := range []string{
		"git commit -F - <<'EOF'\nGate /antler-approve on who typed it\nEOF",
		"cat > notes.md <<'EOF'\nType /antler-approve-all to send them\nEOF",
		"echo antler-approve is a command",
		"ls mod/queue/antler-approvers",
	} {
		if got := decide(command); got != "" {
			t.Errorf("%q: %s; want no decision", command, got)
		}
	}
}

// The names are the mod's own registrations, read from its source, so a
// command added to the mod is one the guard asks about.
func TestTheQueueCommandsAreTheModsOwn(t *testing.T) {
	root := filepath.Join("..", "..", "mod")
	read := func(rel string) string {
		data, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	var want []string
	for _, m := range regexp.MustCompile(`name: '(antler-[a-z-]+)'`).FindAllStringSubmatch(read("queue/commands.ts"), -1) {
		want = append(want, m[1])
	}
	for _, c := range []struct{ file, pattern string }{
		{"queue/open.ts", `export const QUEUE_COMMAND = '(antler-[a-z-]+)'`},
		{"review/line.ts", `export const COMMAND = '(antler-[a-z-]+)'`},
	} {
		m := regexp.MustCompile(c.pattern).FindStringSubmatch(read(c.file))
		if m == nil {
			t.Fatalf("%s no longer declares its command as %s", c.file, c.pattern)
		}
		want = append(want, m[1])
	}
	got := guard.QueueCommands()
	sort.Strings(want)
	sort.Strings(got)
	if strings.Join(got, " ") != strings.Join(want, " ") || len(want) < 9 {
		t.Errorf("the guard asks about %q; the mod registers %q", got, want)
	}
}
