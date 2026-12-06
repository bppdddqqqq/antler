package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/guard"
	"github.com/bppdddqqqq/antler/internal/guard/guardtest"
	"github.com/bppdddqqqq/antler/pkg/config"
)

// The corpus cases only the binary can answer: those that name its own write
// set or its own parser, and every hook call, which the Python guard always
// classified through the binary. internal/guard runs the rest.
func TestEveryPythonCaseTheBinaryMustAnswer(t *testing.T) {
	c := guardtest.Load(t)
	_, real := guardtest.Partition(c)
	if len(real) < 100 {
		t.Fatalf("only %d cases need the binary; the corpus lost some", len(real))
	}
	cfg := config.Builtin()
	r := &guardtest.Real{WriteSet: guardWriteSet(cfg), Classify: guardClassify(cfg)}
	if ran := guardtest.Run(t, c, real, r); ran != len(real) {
		t.Fatalf("ran %d of %d cases", ran, len(real))
	}
}

// runGuardWith runs `antler <args>` through ExecuteTTY with payload on stdin,
// as the hook's front runs it.
func runGuardWith(t *testing.T, payload string, args ...string) (int, string, string) {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "payload")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(payload); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	saved := os.Stdin
	os.Stdin = f
	t.Cleanup(func() { os.Stdin = saved; f.Close() })
	var out, errb bytes.Buffer
	code := ExecuteTTY(args, &out, &errb, false)
	return code, out.String(), errb.String()
}

func isolateGuard(t *testing.T) {
	t.Helper()
	t.Setenv("ANTLER_CACHE", t.TempDir())
	t.Setenv("ANTLER_STATE", t.TempDir())
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "config.json"))
}

// `antler __guard` answers a program, like __write-commands: it is in no
// help, no completion and not in the write set, and its name is reserved so
// no command can take it.
func TestTheGuardIsAHiddenCommand(t *testing.T) {
	isolateGuard(t)
	code, out, errs := runGuardWith(t, `{"tool_input": {"command": "ls"}}`, guardName, "--list-writes")
	if code != 0 || out != `{"version": 1, "unreadable": false, "writes": []}`+"\n" || errs != "" {
		t.Errorf("__guard --list-writes = %d %q %q", code, out, errs)
	}
	code, out, errs = runGuardWith(t, `{"tool_name": "Bash", "tool_input": {"command": "antler mine"}}`, guardName)
	if code != 0 || !strings.Contains(out, `"permissionDecision": "allow"`) || errs != "" {
		t.Errorf("__guard on a read = %d %q %q", code, out, errs)
	}
	var help, complete bytes.Buffer
	Execute([]string{"--help"}, &help, &help)
	Execute([]string{"__complete", ""}, &complete, &complete)
	Execute([]string{"__complete", "__"}, &complete, &complete)
	for name, text := range map[string]string{"help": help.String(), "completion": complete.String()} {
		if strings.Contains(text, guardName) {
			t.Errorf("the %s names %s:\n%s", name, guardName, text)
		}
	}
	for _, e := range collectWriteCommands(config.Builtin()).Commands {
		if e.Path[0] == guardName {
			t.Errorf("%s is in the write set", guardName)
		}
	}
	// ExecuteTTY answers the name before any tree exists, so a command of that
	// name in the tree would never run; newRoot claims it, and none is there.
	root := newRoot(config.Builtin(), &Options{}, &bytes.Buffer{}, &bytes.Buffer{}, false)
	if cmd, _, err := root.Find([]string{guardName}); err == nil && cmd != root {
		t.Errorf("the tree has a command answering to %s: %s", guardName, cmd.CommandPath())
	}
}

// The guard answers whatever state the person's configuration is in: the
// write set and the parser are compiled in and depend on none of it, and a
// configuration that will not load must not turn every antler call into one
// the front blocks.
func TestTheGuardAnswersWhenTheConfigurationWillNotLoad(t *testing.T) {
	isolateGuard(t)
	broken := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(broken, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTLER_CONFIG", broken)
	if code := Execute([]string{"whoami"}, &bytes.Buffer{}, &bytes.Buffer{}); code == 0 {
		t.Fatal("the broken configuration loaded; the test proves nothing")
	}
	code, out, _ := runGuardWith(t, `{"tool_name": "Bash", "tool_input": {"command": "antler pr merge 1 --yes"}}`, guardName)
	if code != 0 || !strings.Contains(out, `"permissionDecision": "ask"`) || !strings.Contains(out, "pr merge") {
		t.Errorf("__guard on a write with a broken configuration = %d %q", code, out)
	}
}

// classifyArgv parses into the tree's own flags, so a second argv read with
// the same tree sees the first one's flags as set. The guard classifies each
// invocation on a line separately: `--types` on the first must not make the
// second, a real link, read as the listing.
func TestEachInvocationIsClassifiedOnItsOwn(t *testing.T) {
	cfg := config.Builtin()
	ws, classify := guardWriteSet(cfg), guardClassify(cfg)
	line := "antler issue link --types; antler issue link EXAMPLE-1 EXAMPLE-2 --yes"
	if guard.Inspect(line, ws, false, classify) == "" {
		t.Errorf("%q was not asked about: the listing's flag reached the link", line)
	}
	first := classify([]string{"issue", "transition", "EXAMPLE-1", "--dry-run"})
	second := classify([]string{"issue", "transition", "EXAMPLE-1", "Done"})
	if first == nil || second == nil || second.EffectiveScope == nil || *second.EffectiveScope != "shared" {
		t.Errorf("a transition after a dry-run classified as %+v", second)
	}
}

// The queue's tool names are re-derived from the write set (QueueToolNames);
// the binary names them in __write-tools. Drift would leave a tool asked
// about, or worse, allow a name the queue does not serve.
func TestTheQueueNamesAreTheBinarysWriteTools(t *testing.T) {
	cfg := config.Builtin()
	names := guard.QueueToolNames(guardWriteSet(cfg))
	own := map[string]bool{guard.QueueToolPrefix + "request_writes": true, guard.QueueToolPrefix + "queue_remove": true}
	var got, want []string
	for n := range names {
		if !own[n] {
			got = append(got, n)
		}
	}
	for _, tl := range writeToolsOf(registry(cfg)).Tools {
		name := guard.QueueToolPrefix + tl.Name
		if own[name] {
			t.Errorf("a write tool is named like the queue's own %s", name)
		}
		want = append(want, name)
	}
	sort.Strings(got)
	sort.Strings(want)
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("the guard allows\n%q\nthe queue serves\n%q", got, want)
	}
}

// The front trusts only an answer that says it came from a guard: `--front`
// opens it with one line naming the protocol, and the rest is byte for byte
// the answer without it. A stand-in that exits 0 and prints nothing -- `true`
// in ANTLER_WRITE_GUARD_BIN, a wrapper that swallows an unknown command -- has
// no such line, and the front blocks rather than reading silence as "no
// decision".
func TestTheFrontsAnswerOpensWithTheProtocolLine(t *testing.T) {
	isolateGuard(t)
	for _, c := range []struct {
		payload string
		args    []string
	}{
		{`{"tool_name": "Bash", "tool_input": {"command": "antler pr merge 1 --yes"}}`, nil},
		{`{"tool_name": "Bash", "tool_input": {"command": "ls"}}`, nil},
		{`{"tool_input": {"command": "antler pr merge 1"}}`, []string{"--list-writes"}},
	} {
		_, plain, _ := runGuardWith(t, c.payload, append([]string{guardName}, c.args...)...)
		code, front, errs := runGuardWith(t, c.payload, append([]string{guardName, "--front"}, c.args...)...)
		if code != 0 || errs != "" || front != guardProtocolLine+plain {
			t.Errorf("__guard --front %v = %d %q %q; want %q", c.args, code, front, errs, guardProtocolLine+plain)
		}
	}
}
