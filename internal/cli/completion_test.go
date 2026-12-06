package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/pkg/config"
)

// Cobra adds a `completion` command of its own, behind registry()'s back. It
// worked, but rootSpec() renders the registry and nothing else, so the command
// was live and absent from --help at the same time. Going through the registry
// is what stops the tree and the help disagreeing.
func TestCompletionIsRegistered(t *testing.T) {
	for _, r := range registry(config.Builtin()) {
		if r.spec.Name == "completion" {
			return
		}
	}
	t.Fatal("completion is missing from registry(); it would exist but never appear in --help")
}

func TestCompletionWritesAScriptForEachShell(t *testing.T) {
	for _, tc := range []struct{ shell, want string }{
		{"bash", "__complete"},
		{"zsh", "#compdef antler"},
		{"fish", "__complete"},
	} {
		t.Run(tc.shell, func(t *testing.T) {
			var out, errb bytes.Buffer
			if code := ExecuteTTY([]string{"completion", tc.shell}, &out, &errb, false); code != 0 {
				t.Fatalf("exit %d, stderr: %s", code, errb.String())
			}
			if !strings.Contains(out.String(), tc.want) {
				t.Fatalf("%s script does not contain %q", tc.shell, tc.want)
			}
		})
	}
}

// The point of generating these from the binary rather than dumping a snapshot
// of the retired Python parser: cobra's scripts delegate every completion back
// to `antler __complete`, so they describe whatever tree the binary has. A
// snapshot could not know about a Go-only command, which is how `tui` and
// `context` came to be uncompletable in all three shells.
//
// What proves coverage is the delegation, not a grep for a command name.
func TestTheScriptDelegatesToTheBinaryRatherThanListingCommands(t *testing.T) {
	var out, errb bytes.Buffer
	if code := ExecuteTTY([]string{"completion", "bash"}, &out, &errb, false); code != 0 {
		t.Fatalf("exit, stderr: %s", errb.String())
	}
	if !strings.Contains(out.String(), "__complete") {
		t.Fatal("the script does not call back into the binary, so it is a snapshot again")
	}
}

// Disabling cobra's own completion command must not take __complete with it --
// every generated script calls it, so losing it would break completion in all
// three shells while the scripts still looked right.
func TestTheHiddenCompleteCommandStillAnswers(t *testing.T) {
	var out, errb bytes.Buffer
	if code := ExecuteTTY([]string{"__complete", ""}, &out, &errb, false); code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errb.String())
	}
	for _, want := range []string{"tui", "context", "whoami"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("__complete did not offer %q", want)
		}
	}
}

func TestCompletionRejectsAnUnsupportedShell(t *testing.T) {
	var out, errb bytes.Buffer
	if code := ExecuteTTY([]string{"completion", "tcsh"}, &out, &errb, false); code == 0 {
		t.Fatal("an unsupported shell must not exit 0")
	}
}

// The committed completions directory holds antler's three scripts and nothing
// else. It held the Python TUI's as well until the Python TUI was deleted; those came
// from shtab reading an argparse parser that no longer exists, and `antler tui`'s
// flags are completed by these scripts instead, which call the binary back.
//
// tests/test_completions.py asserted this from the Python side and went with the
// rest of that suite. A stale script for that TUI would be tab-completion for a command
// nobody can run, and nothing else would report it.
func TestOnlyAntlersOwnScriptsAreCommitted(t *testing.T) {
	entries, err := os.ReadDir("../../completions")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"antler.bash": true, "antler.zsh": true, "antler.fish": true}
	seen := map[string]bool{}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if !want[e.Name()] {
			t.Errorf("completions/%s is committed but is not one of antler's own scripts", e.Name())
		}
		seen[e.Name()] = true
	}
	for name := range want {
		if !seen[name] {
			t.Errorf("completions/%s is missing", name)
		}
	}
}

// completedFlags is every flag __complete offers after argv, by name.
func completedFlags(t *testing.T, argv ...string) map[string]bool {
	t.Helper()
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_STATE", filepath.Join(t.TempDir(), "seen.json"))
	t.Setenv("ANTLER_CACHE", t.TempDir())
	var out, errb bytes.Buffer
	if code := ExecuteTTY(append([]string{"__complete"}, append(argv, "--")...), &out, &errb, false); code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errb.String())
	}
	got := map[string]bool{}
	for _, line := range strings.Split(out.String(), "\n") {
		if name, _, _ := strings.Cut(line, "\t"); strings.HasPrefix(name, "--") {
			got[name] = true
		}
	}
	return got
}

// A command that reads no server -- auth, config, context, profile and the
// rest of localNouns -- refuses --json-raw by name and leaves it and
// --max-chars out of its help, and completion offered both anyway, so a tab
// led to a refusal. It offers only what the command takes now; a command that
// reads a server still offers both.
func TestCompletionOffersALocalCommandOnlyTheFlagsItTakes(t *testing.T) {
	for _, argv := range [][]string{{"auth", "list"}, {"context"}, {"profile", "list"}} {
		got := completedFlags(t, argv...)
		for _, refused := range []string{"--json-raw", "--max-chars"} {
			if got[refused] {
				t.Errorf("%v: completion offers %s, which the command refuses or leaves out of its help", argv, refused)
			}
		}
		if !got["--json"] || !got["--for"] {
			t.Errorf("%v: completion lost a flag the command takes: %v", argv, got)
		}
	}
	got := completedFlags(t, "pr", "diff")
	for _, want := range []string{"--json-raw", "--max-chars", "--json", "--file"} {
		if !got[want] {
			t.Errorf("pr diff: completion does not offer %s: %v", want, got)
		}
	}
}

// Two flags of one Mutex group are refused together (checkMutex), and
// completion offered the second after the first was typed. Once one is on the
// line its partners are no longer offered; before, every one still is.
func TestCompletionStopsOfferingAFlagsMutuallyExclusivePartner(t *testing.T) {
	got := completedFlags(t, "pr", "edit", "1")
	if !got["--ready"] || !got["--draft"] {
		t.Fatalf("pr edit offers neither or one of --ready and --draft before either is given: %v", got)
	}
	got = completedFlags(t, "pr", "edit", "1", "--ready")
	if got["--draft"] {
		t.Error("pr edit --ready: completion offers --draft, which the command refuses beside it")
	}
	if !got["--title"] {
		t.Errorf("pr edit --ready: completion lost a flag the command takes: %v", got)
	}
}

// Every command with a Mutex group completes, with each member already on
// the line: cobra's group panics on a name the command does not declare.
func TestEveryCommandWithAMutexGroupCompletes(t *testing.T) {
	root := newRoot(config.Builtin(), &Options{}, &bytes.Buffer{}, &bytes.Buffer{}, false)
	seen := 0
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		if groups := c.Annotations[mutexAnnotation]; groups != "" {
			path := strings.Fields(c.CommandPath())[1:]
			for _, name := range strings.Fields(strings.ReplaceAll(groups, ";", " ")) {
				seen++
				completedFlags(t, append(append([]string{}, path...), "--"+name)...)
			}
		}
		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	walk(root)
	if seen == 0 {
		t.Fatal("no command carries a Mutex group, so this checks nothing")
	}
}
