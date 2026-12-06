package cli

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

// A missing required positional is the subcommand's error and prints that
// subcommand's usage; a leftover argument belongs to no subcommand and prints
// the root's, whose listing is what tells the reader what would have been valid.
func TestUsageErrorsPickTheRightCommandsUsage(t *testing.T) {
	spec := Spec{Name: "issue", Args: []Arg{{Name: "key"}}}

	err := spec.validateArgs(nil)
	var ae *argsError
	if !errors.As(err, &ae) {
		t.Fatalf("got %v", err)
	}
	if ae.root {
		t.Fatal("a missing required argument is the subcommand's error, not the root's")
	}
	if ae.msg != "the following arguments are required: key" {
		t.Fatalf("msg = %q", ae.msg)
	}

	err = spec.validateArgs([]string{"A", "B"})
	if !errors.As(err, &ae) {
		t.Fatalf("got %v", err)
	}
	if !ae.root {
		t.Fatal("leftover arguments are the root's error, not the subcommand's")
	}
	if ae.msg != "unrecognized arguments: B" {
		t.Fatalf("msg = %q", ae.msg)
	}
}

func TestOptionalAndRepeatedPositionalArity(t *testing.T) {
	opt := Spec{Name: "page", Args: []Arg{{Name: "id", Nargs: "?"}}}
	if err := opt.validateArgs(nil); err != nil {
		t.Fatalf("an optional positional may be omitted: %v", err)
	}
	if err := opt.validateArgs([]string{"1", "2"}); err == nil {
		t.Fatal("one optional positional does not accept two")
	}
	plus := Spec{Name: "cql", Args: []Arg{{Name: "terms", Nargs: "+"}}}
	if err := plus.validateArgs(nil); err == nil {
		t.Fatal("a + positional needs at least one")
	}
	if err := plus.validateArgs([]string{"a", "b", "c"}); err != nil {
		t.Fatalf("a + positional takes many: %v", err)
	}
}

// A usage error exits 2 with usage on stderr -- not cobra's "Error: ..." and
// exit 1. SKILL.md tells agents the exit code is what they read, so both halves
// are graded.
func TestAUsageErrorExitsTwoWithUsageOnStderr(t *testing.T) {
	t.Setenv("COLUMNS", "80")
	var out, errOut bytes.Buffer
	code := Execute([]string{"whoami", "unexpected"}, &out, &errOut)
	if code != 2 {
		t.Fatalf("exit %d, want 2", code)
	}
	if out.Len() != 0 {
		t.Fatalf("a usage error must write nothing to stdout, got %q", out.String())
	}
	e := errOut.String()
	if !strings.HasPrefix(e, "Usage:") {
		t.Fatalf("stderr must open with usage, got %q", e)
	}
	if !strings.Contains(e, "antler: error: unrecognized arguments: unexpected") {
		t.Fatalf("stderr = %q", e)
	}
	if strings.Contains(e, "Error:") {
		t.Fatalf("cobra's wording leaked: %q", e)
	}
}

// An unknown flag is a usage error too, and must not be reported as a runtime
// failure. pflag's own parse message is the wording now; the contract is the
// exit code and the shape around it.
func TestAnUnknownFlagIsAUsageError(t *testing.T) {
	t.Setenv("COLUMNS", "80")
	var out, errOut bytes.Buffer
	if code := Execute([]string{"whoami", "--nosuch"}, &out, &errOut); code != 2 {
		t.Fatalf("exit %d, want 2; stderr %q", code, errOut.String())
	}
}
