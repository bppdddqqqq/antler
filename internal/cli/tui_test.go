package cli

import (
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/config"
)

// An agent that pipes into `antler tui` gets an error, not a hang. This is the
// whole reason the TUI was allowed to fold into the binary agents are told to
// run: `antler` could never hang before, and this keeps that true.
func TestTUIRefusesWhenStdinIsNotATerminal(t *testing.T) {
	env := &Env{StdinIsTTY: false}
	err := runTUI(env, Spec{Name: "tui"}, flagLookup{}, nil)
	if err == nil {
		t.Fatal("runTUI returned nil with no terminal; it must refuse")
	}
	if !strings.Contains(err.Error(), "terminal") {
		t.Fatalf("error must say a terminal is required, got: %v", err)
	}
}

// The refusal must not fire when there IS a terminal, or the TUI can never
// start. Asserted separately so a check that always refuses cannot pass.
func TestTUIDoesNotRefuseWhenStdinIsATerminal(t *testing.T) {
	env := &Env{StdinIsTTY: true, tuiRunner: func(*Env) error { return nil }}
	if err := runTUI(env, Spec{Name: "tui"}, flagLookup{}, nil); err != nil {
		t.Fatalf("runTUI refused with a terminal present: %v", err)
	}
}

// Registration is the whole difference between a command and dead code, and
// nothing else pins it: root help is a retired parity case, so deleting the
// line from registry() would leave every other test green.
func TestTUIIsRegistered(t *testing.T) {
	for _, r := range registry(config.Builtin()) {
		if r.spec.Name == "tui" {
			return
		}
	}
	t.Fatal("tui is missing from registry(); the command would not exist")
}
