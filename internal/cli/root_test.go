package cli

import (
	"bytes"
	"strings"
	"testing"
)

func TestVersionFlag(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := Execute([]string{"--version"}, &out, &errOut); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errOut.String())
	}
	if !strings.HasPrefix(out.String(), "antler ") {
		t.Fatalf("got %q", out.String())
	}
}

// Rail 20, position one: before the subcommand.
func TestJSONFlagBeforeSubcommand(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := Execute([]string{"--json", "flagprobe"}, &out, &errOut); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errOut.String())
	}
	if strings.TrimSpace(out.String()) != "json=true maxchars=6000" {
		t.Fatalf("got %q", out.String())
	}
}

// Rail 20, position two: after it.
func TestJSONFlagAfterSubcommand(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := Execute([]string{"flagprobe", "--json"}, &out, &errOut); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errOut.String())
	}
	if strings.TrimSpace(out.String()) != "json=true maxchars=6000" {
		t.Fatalf("got %q", out.String())
	}
}

func TestMaxCharsInEitherPosition(t *testing.T) {
	for _, args := range [][]string{
		{"--max-chars", "42", "flagprobe"},
		{"flagprobe", "--max-chars", "42"},
	} {
		var out, errOut bytes.Buffer
		if code := Execute(args, &out, &errOut); code != 0 {
			t.Fatalf("%v: exit %d, stderr %q", args, code, errOut.String())
		}
		if !strings.Contains(out.String(), "maxchars=42") {
			t.Fatalf("%v: got %q", args, out.String())
		}
	}
}

func TestUnknownCommandExitsNonZero(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := Execute([]string{"nosuch"}, &out, &errOut); code == 0 {
		t.Fatal("an unknown command must not exit 0")
	}
}

// pflag appends "(default N)" itself. Stating it in the usage string as well
// printed "(default 6000) (default 6000)", which the help parity case sees.
//
// Matched on "default 6000" rather than the parenthesised form: the help text
// now reads "(default 6000; 0 = no limit)", so anchoring on "(default 6000)"
// counted zero and passed for the wrong reason the moment the wording changed.
func TestMaxCharsHelpStatesItsDefaultOnce(t *testing.T) {
	var out, errOut bytes.Buffer
	Execute([]string{"--help"}, &out, &errOut)
	if n := strings.Count(out.String(), "default 6000"); n != 1 {
		t.Fatalf("help mentions the default %d times, want 1:\n%s", n, out.String())
	}
}
