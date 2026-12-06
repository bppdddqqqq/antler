//go:build darwin

package secret

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestDarwinArgsMatchThePythonCallShape(t *testing.T) {
	got := darwinArgs("someone", "example-service-pat")
	want := []string{"find-generic-password", "-a", "someone", "-s", "example-service-pat", "-w"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("arg %d: got %q, want %q", i, got[i], want[i])
		}
	}
}

// Rail 1: the secret is never a process argument. Reading is safe because the
// token comes back on stdout; this test fails if anyone adds a -w <value> form.
func TestDarwinNeverPassesASecretAsAnArgument(t *testing.T) {
	for _, a := range darwinArgs("someone", "svc") {
		if strings.HasPrefix(a, "-w") && a != "-w" {
			t.Fatalf("argument %q looks like it carries a value", a)
		}
	}
}

// The same rail on the WRITE path, which is the one that had nowhere safe to
// put a value. -w must be last and must carry nothing: that is what makes
// security prompt, and the prompt is the only channel that is not argv.
func TestDarwinAddPromptsRatherThanCarryingTheValue(t *testing.T) {
	args := darwinAddArgs("someone", "svc")
	if args[len(args)-1] != "-w" {
		t.Fatalf("-w must be the last argument and carry no value: %v", args)
	}
	for _, a := range args {
		if a == "-p" || a == "-X" || strings.HasPrefix(a, "-w=") {
			t.Fatalf("argument %q would put the secret in argv", a)
		}
	}
}

func TestDarwinReportsAMissingItemWithTheCreateHint(t *testing.T) {
	k := darwinKeyring{run: func(args []string) ([]byte, error) {
		return nil, &exec.ExitError{}
	}}
	_, err := k.get("example-service-pat")
	if err == nil || !strings.Contains(err.Error(), "add-generic-password") {
		t.Fatalf("error must tell the user how to create the item, got %v", err)
	}
}

func TestDarwinRejectsAnEmptyItem(t *testing.T) {
	k := darwinKeyring{run: func([]string) ([]byte, error) { return []byte("  \n"), nil }}
	if _, err := k.get("svc"); err == nil {
		t.Fatal("an empty Keychain item must be an error, not an empty token")
	}
}

func TestDarwinTrimsTheTrailingNewline(t *testing.T) {
	k := darwinKeyring{run: func([]string) ([]byte, error) { return []byte("tok\n"), nil }}
	got, err := k.get("svc")
	if err != nil || got != "tok" {
		t.Fatalf("got %q, %v; want tok", got, err)
	}
}

// A prompt that was cancelled or answered empty exits 0. Trusting that status
// is what setup-tokens.sh has warned about since it was written, so put reads
// the item back rather than believing the exit code.
func TestDarwinPutConfirmsSomethingLanded(t *testing.T) {
	k := darwinKeyring{
		run:   func([]string) ([]byte, error) { return []byte("\n"), nil },
		write: func([]string, string) error { return nil },
	}
	if err := k.put("svc", "value"); err == nil {
		t.Fatal("put reported success for an item that came back empty")
	}
}

// The pty, end to end, against the real Keychain -- the one thing no double can
// check, and the thing the whole never-in-argv rail rests on.
//
// Skipped by default: it writes to the developer's own Keychain, and CLAUDE.md
// requires `go test ./...` to run without a terminal or any external state. Run
// it deliberately:  ANTLER_KEYCHAIN_TEST=1 go test ./internal/secret/ -run ThroughThePrompt
func TestTheKeyringRoundTripsThroughThePrompt(t *testing.T) {
	if os.Getenv("ANTLER_KEYCHAIN_TEST") != "1" {
		t.Skip("writes to the real Keychain; set ANTLER_KEYCHAIN_TEST=1 to run")
	}
	k := openKeyring().(darwinKeyring)
	svc := fmt.Sprintf("antler-selftest-delete-me-%d", os.Getpid())
	t.Cleanup(func() { _ = k.remove(svc) })

	const want = "probe-value-not-a-real-token"
	if err := k.put(svc, want); err != nil {
		t.Fatalf("put through the prompt: %v", err)
	}
	got, err := k.get(svc)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got != want {
		t.Fatalf("round-tripped %q, want %q", got, want)
	}
	if err := k.remove(svc); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if _, err := k.get(svc); err == nil {
		t.Fatal("item still readable after remove")
	}
}
