package cli

import (
	"os"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func runRegistered(t *testing.T, env *Env, reg registration, args ...string) error {
	t.Helper()
	root := &cobra.Command{Use: "antler", SilenceUsage: true, SilenceErrors: true}
	root.PersistentFlags().BoolVar(&env.Opts.JSON, "json", false, "")
	root.PersistentFlags().BoolVar(&env.Opts.JSONRaw, "json-raw", false, "")
	root.PersistentFlags().IntVar(&env.Opts.MaxChars, "max-chars", 6000, "")
	root.AddCommand(reg.build(env, reg.spec))
	root.SetArgs(append([]string{reg.spec.Name}, args...))
	root.SetOut(env.Stdout)
	root.SetErr(env.Stderr)
	return root.Execute()
}

// #253: a poller read `antler log --json` through a pipe, and a plain
// run pruned every ping whose entity had moved -- consuming the person's
// "tell me when this moves" before they had run `antler log` themselves. The
// prune is the seen marks' kind of bookkeeping, so it takes their gate.
func TestAPipedLogRunLeavesPingsAlone(t *testing.T) {
	env, statePath, _ := notifSectionEnv(t, "", notifSectionState)
	if !strings.Contains(notifSectionState, `"ping":{"`) {
		t.Fatal("the ledger plants no ping, so this proves nothing")
	}
	env.IsTTY = false
	if err := runRegistered(t, env, notifRegistration(), "--json", "-n", "5"); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != notifSectionState {
		t.Fatalf("a piped run changed the state file:\n before %s\n after  %s", notifSectionState, after)
	}
}

// And on a terminal it still prunes -- or the test above passes because the
// planted ping was never prunable.
func TestALogRunOnATerminalStillPrunesAMovedPing(t *testing.T) {
	env, statePath, _ := notifSectionEnv(t, "", notifSectionState)
	if err := runRegistered(t, env, notifRegistration(), "-n", "5"); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) == notifSectionState {
		t.Fatal("a terminal run pruned nothing; the planted ping is not one that has moved")
	}
}
