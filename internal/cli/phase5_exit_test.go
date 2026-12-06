package cli

import (
	"errors"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/ref"
	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// Phase 5's exit, the design's sentence: "antler issue 42 in a two-tracker
// project is refused naming both refs". Graded through the binary, with a
// store that fails the test if the refusal reads a credential: a claim is
// grammar plus configuration and never a request (ruling 8).
func TestExitABareKeyInATwoTrackerProjectIsRefusedNamingBothRefs(t *testing.T) {
	noCredentialRead(t)
	t.Setenv("ANTLER_PROJECT", "") // the subject is resolution
	t.Chdir(cliMainlineClone(t))
	stdout, stderr, code := runAntler(t, "issue", "42")
	if code != 1 || stdout != "" {
		t.Fatalf("exit %d, stdout %q", code, stdout)
	}
	// The phrase the single-organisation test below looks for, so its
	// absence there means something.
	// Each tracker lists two repositories, so `#42` alone names none of
	// them: the candidates are one ref per repository, each runnable.
	refs := []string{"inhouse-gitlab:inhouse/app#42", "inhouse-gitlab:inhouse/lib#42",
		"public-github:public/antler#42", "public-github:public/site#42"}
	for _, want := range append([]string{"could be an issue on more than one"}, refs...) {
		if !strings.Contains(stderr, want) {
			t.Fatalf("want %q in:\n%s", want, stderr)
		}
	}
	// And each named ref is accepted by the grammar it was printed in.
	for _, r := range refs {
		if _, err := ref.Parse(r); err != nil {
			t.Fatalf("printed %q, which does not parse: %v", r, err)
		}
	}
}

// refusingStore records every credential asked for and refuses each one, so
// a test learns which adapter a key reached without a request leaving and
// without the real store's legacy fallback touching this machine's keychain.
type refusingStore struct{ asked *[]string }

func (s refusingStore) Get(service string) (transport.Credential, error) {
	*s.asked = append(*s.asked, service)
	return transport.Credential{}, errors.New("refused by the test")
}
func (refusingStore) Put(string, transport.Credential) error { return errors.New("read only") }
func (refusingStore) Delete(string) error                    { return errors.New("read only") }
func (refusingStore) List() ([]string, error)                { return nil, nil }

// The other half of the exit: the same bare key, in a project binding one
// organisation, is not refused -- it reaches the primary's tracker, which is
// proved by the one credential it asks for being the primary's.
func TestExitTheSameKeyInASingleOrganisationProjectIsNotRefused(t *testing.T) {
	var asked []string
	prev := openStore
	openStore = func() secret.Store { return refusingStore{&asked} }
	t.Cleanup(func() { openStore = prev })
	t.Setenv("ANTLER_PROJECT", "") // the subject is resolution
	t.Chdir(cliProjectClone(t, `{"schema":"3.3","name":"solo","organisations":{"primary":"inhouse"}}`))
	_, stderr, code := runAntler(t, "issue", "42")
	if code != 1 {
		t.Fatalf("exit %d, want 1 (the refused credential):\n%s", code, stderr)
	}
	for _, refusal := range []string{"name one", "never reaches another organisation"} {
		if strings.Contains(stderr, refusal) {
			t.Fatalf("a one-tracker project refused the key:\n%s", stderr)
		}
	}
	if len(asked) == 0 {
		t.Fatalf("no credential was asked for, so the key reached no adapter:\n%s", stderr)
	}
	for _, service := range asked {
		if service != "inhouse-gitlab-pat" {
			t.Fatalf("asked for %v; only the primary's inhouse-gitlab-pat may be\n%s", asked, stderr)
		}
	}
}
