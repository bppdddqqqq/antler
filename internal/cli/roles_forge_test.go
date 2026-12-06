package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/internal/write"
	pkgclient "github.com/bppdddqqqq/antler/pkg/client"
	"github.com/bppdddqqqq/antler/pkg/config"
)

// envForKind builds an Env whose `code` role is filled by a source of the
// given kind, so the adapter lookup can be exercised without a server.
func envForKind(t *testing.T, kind string) *Env {
	t.Helper()
	return &Env{
		Opts:  &Options{},
		Store: secret.Fake{"test-key": "tok"},
		Cfg: &config.Config{
			Resolution: &config.Resolution{
				Org: "test-org",
				Roles: map[config.Role]config.Source{
					config.RoleCode: {Name: "test-code", Kind: kind, Host: "code.example.invalid", CredentialKey: "test-key"},
				},
			},
		},
	}
}

func TestAKindWithNoAdapterRefusesByName(t *testing.T) {
	_, _, err := envForKind(t, "gerrit").code(config.RoleCode)
	if err == nil {
		t.Fatal("expected a refusal for a kind no adapter implements")
	}
	for _, want := range []string{`"test-code"`, `"gerrit"`, "no client implements"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("refusal %q does not mention %s", err, want)
		}
	}
}

// Every kind with an adapter now writes, so codeWriter's "can be read but
// cannot write yet" branch has no example left to exercise it.
//
// The branch stays: it is the gate's design, and the next forge will arrive
// reading before it writes, exactly as GitLab did. This test pins the state of
// affairs that makes it unreachable, so that adding a read-only adapter fails
// here -- where the message says the write gate needs a decision -- rather than
// silently shipping a forge whose writes are refused by a type assertion
// nobody remembered was there.
func TestEveryAdapterBackedKindNowWrites(t *testing.T) {
	for _, kind := range []string{"bitbucket", "gitlab"} {
		t.Run(kind, func(t *testing.T) {
			w, sender, _, err := envForKind(t, kind).codeWriter(config.RoleCode, flagLookup{})
			if err != nil {
				t.Fatalf("%s has an adapter and the write gate refused it: %v", kind, err)
			}
			if w == nil || sender == nil {
				t.Fatalf("%s was admitted without a writer (%v) or a Sender (%v)", kind, w != nil, sender != nil)
			}
		})
	}
}

// The other half of the same gate, and the one P1 could not have: its Ruling 1
// left CodeWriter implemented by nobody, so the assertion had only ever been
// seen to refuse. A gate that refuses everything is indistinguishable from a
// gate that is broken.
func TestAWritingAdapterIsAdmittedAndCarriesItsSender(t *testing.T) {
	w, sender, _, err := envForKind(t, "bitbucket").codeWriter(config.RoleCode, flagLookup{})
	if err != nil {
		t.Fatalf("bitbucket writes, and the gate refused it: %v", err)
	}
	if w == nil {
		t.Fatal("the gate admitted the source but returned no writer")
	}
	if sender == nil {
		t.Fatal("a writer with no Sender cannot send anything, and would fail at the first write")
	}
}

// gitlab has a forge adapter, so requireImplemented (which only asks
// whose contract fills the code role) must pass it -- but client() itself only ever built an
// *transport.Client for jira/bitbucket/confluence, so it must still refuse, and
// with wording distinct from "no client implements it at all": a client does
// exist, this command just cannot reach it yet.
func TestAGitlabCodeRoleIsAdapterBackedButNotYetReachableThroughClient(t *testing.T) {
	env := envForKind(t, "gitlab")

	if err := env.requireImplemented(config.RoleCode); err != nil {
		t.Fatalf("requireImplemented refused a kind with an adapter: %v", err)
	}

	_, _, err := env.client(config.RoleCode)
	if err == nil {
		t.Fatal("expected client() to refuse gitlab: it has no legacy client() path")
	}
	if strings.Contains(err.Error(), "no client implements") {
		t.Fatalf("client()'s gitlab refusal must not claim no client implements it -- one does, via the forge path: %v", err)
	}

	unimplemented := pkgclient.UnimplementedKindErr(config.Source{Name: "test-code", Kind: "gitlab"})
	if err.Error() == unimplemented.Error() {
		t.Fatalf("client()'s gitlab refusal must read differently from the truly-unimplemented message; both said: %v", err)
	}
}

// github has no adapter at all, so both gates must refuse it, and both with
// the same "no client implements" wording -- unlike gitlab, there is nothing
// here for either gate to disagree about.
func TestAnUnservedCodeRoleRefusesIdenticallyOnBothGates(t *testing.T) {
	env := envForKind(t, "gerrit")

	err := env.requireImplemented(config.RoleCode)
	if err == nil || !strings.Contains(err.Error(), "no client implements") {
		t.Fatalf("requireImplemented should refuse github as unimplemented, got: %v", err)
	}

	_, _, err2 := env.client(config.RoleCode)
	if err2 == nil || !strings.Contains(err2.Error(), "no client implements") {
		t.Fatalf("client() should refuse github as unimplemented, got: %v", err2)
	}
}

// requireImplemented gates nearly every Bitbucket command before it does
// anything else, so passing an adapter-backed kind must be free: a Store
// that fails every lookup pins that requireImplemented never asks it. A
// timing assertion would not be stable; this is.
func TestRequireImplementedNeverReadsACredentialForAnAdapterBackedKind(t *testing.T) {
	env := &Env{
		Opts:  &Options{},
		Store: secret.Fake{}, // every Get fails: nothing is in the map
		Cfg: &config.Config{
			Resolution: &config.Resolution{
				Org: "test-org",
				Roles: map[config.Role]config.Source{
					config.RoleCode: {Name: "test-code", Kind: "bitbucket", Host: "code.example.invalid", CredentialKey: "test-key"},
				},
			},
		},
	}
	if err := env.requireImplemented(config.RoleCode); err != nil {
		t.Fatalf("requireImplemented must accept an adapter-backed kind without touching the credential store: %v", err)
	}
}

// A verdict the forge cannot record is refused BEFORE the ceremony.
//
// "Before" is the whole point and is what this pins: no request is made, and --
// more importantly -- no confirmation prompt is drawn. Until Capabilities
// existed, `antler pr needs-work` against a GitLab source printed "Mark as needing
// work on PR #5?", waited for the user to type yes, and only then refused, for
// a reason the adapter knew before the prompt existed.
//
// The host is unroutable, so if the refusal ever moves after the first fetch
// this fails with a network error instead -- which is still a failure, and
// still says the order changed.
func TestAVerdictTheForgeCannotRecordIsRefusedBeforeAnythingHappens(t *testing.T) {
	env := envForKind(t, "gitlab")
	var out, errOut bytes.Buffer
	env.Stdout, env.Stderr = &out, &errOut
	err := runPRReview(env, flagLookup{}, []string{"5"}, "needs-work")
	if err == nil {
		t.Fatal("expected a refusal: gitlab records no needs-work verdict")
	}
	for _, want := range []string{"needs-work", "approved", "unapproved", "gitlab"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal %q should mention %q, so the reader knows what this forge does record", err, want)
		}
	}
	if strings.Contains(out.String(), "Type 'yes'") || strings.Contains(out.String(), "?") {
		t.Errorf("a confirmation prompt was drawn for an act that cannot happen:\n%s", out.String())
	}
}

// The same command against a forge that DOES record the verdict must get past
// the capability gate -- otherwise the test above would pass with a gate that
// refuses everything.
func TestAVerdictTheForgeDoesRecordGetsPastTheGate(t *testing.T) {
	env := envForKind(t, "bitbucket")
	var out, errOut bytes.Buffer
	env.Stdout, env.Stderr = &out, &errOut
	err := runPRReview(env, flagLookup{}, []string{"5"}, "needs-work")
	if err == nil {
		t.Fatal("expected a later step to fail, since only the capability gate should pass here")
	}
	if strings.Contains(err.Error(), "does not record") {
		t.Fatalf("bitbucket records needs-work, and the capability gate refused it: %v", err)
	}
}

// A Bitbucket Cloud source is refused for its CONTRACT, not its kind (#146).
// Kind "bitbucket" is implemented, for Data Center; telling a Cloud user "no
// client implements" it sent them looking for the wrong missing piece -- and
// that was what `antler tui` said at startup on such an organisation.
func TestABitbucketCloudCodeSourceIsRefusedForItsContract(t *testing.T) {
	env := envForKind(t, "bitbucket")
	src := env.Cfg.Resolution.Roles[config.RoleCode]
	src.Contract = "bitbucket-cloud"
	env.Cfg.Resolution.Roles[config.RoleCode] = src

	_, _, codeErr := env.code(config.RoleCode)
	// The writer is the gate `antler tui` reaches first on such a source.
	_, _, _, writerErr := env.codeWriterWithGate(config.RoleCode, write.Gate{})
	for name, err := range map[string]error{
		"code":               codeErr,
		"requireImplemented": env.requireImplemented(config.RoleCode),
		"codeWriter":         writerErr,
	} {
		if err == nil {
			t.Fatalf("%s admitted a Bitbucket Cloud source, which has no code adapter", name)
		}
		if !strings.Contains(err.Error(), `contract "bitbucket-cloud"`) || strings.Contains(err.Error(), "no client implements") {
			t.Errorf("%s: %q, want it to name the contract rather than blame the kind", name, err)
		}
	}
}
