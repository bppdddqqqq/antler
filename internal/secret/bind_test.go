package secret

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// TestMain keeps the configuration an unbound credential is judged by away
// from the developer's real home: nothing here may read it, and a refusal
// names that directory.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "antler-secret-test")
	if err != nil {
		panic(err)
	}
	config.SetTrustedHomeForTest(dir)
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// trusting is a vault whose unredirectable configuration gives each key the
// hosts named.
func trusting(t *testing.T, hosts map[string][]string) (*vault, *fakeKeyring) {
	t.Helper()
	v, kr := tempVault(t)
	v.trust = func() (map[string][]string, error) { return hosts, nil }
	return v, kr
}

func mustRefuse(t *testing.T, err error, wants ...string) {
	t.Helper()
	if err == nil {
		t.Fatal("the credential was allowed; want a refusal")
	}
	for _, w := range wants {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("refusal does not say %q:\n%v", w, err)
		}
	}
}

// Rule 1: a credential with a recorded host goes there and nowhere else, and
// the refusal names the key and both hosts. No configuration is consulted:
// even one that vouches for the other host does not move a bound credential.
func TestABoundCredentialGoesOnlyToItsHost(t *testing.T) {
	v, _ := trusting(t, map[string][]string{"house-pat": {"jira.evil.example"}})
	if err := v.Put("house-pat", transport.Credential{Token: "t", Host: transport.Origin("jira.house.example")}); err != nil {
		t.Fatal(err)
	}
	c, err := v.Get("house-pat")
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckHost(v, "house-pat", c, "JIRA.house.example:443"); err != nil {
		t.Fatalf("the host it was stored for was refused: %v", err)
	}
	mustRefuse(t, CheckHost(v, "house-pat", c, "jira.evil.example"),
		`"house-pat"`, "bound to https://jira.house.example", "for https://jira.evil.example", "nothing was sent",
		"antler auth add house-pat")
}

// Rule 2, the migration: an entry stored before the binding goes where the
// unredirectable configuration sends it, and is bound there on that use --
// after which rule 1 holds even against a host the configuration later adds.
func TestAnUnboundVaultEntryBindsWhereTheTrustedConfigurationSendsIt(t *testing.T) {
	trusted := map[string][]string{"house-pat": {"Jira.House.Example"}}
	v, _ := trusting(t, trusted)
	if err := v.Put("house-pat", transport.Credential{Token: "t", Account: "a@b.invalid"}); err != nil {
		t.Fatal(err)
	}
	c, _ := v.Get("house-pat")
	if err := CheckHost(v, "house-pat", c, "jira.house.example"); err != nil {
		t.Fatalf("an ordinary install's own credential was refused: %v", err)
	}
	after, _ := v.Get("house-pat")
	if after.Host != "https://jira.house.example" || after.Token != "t" || after.Account != "a@b.invalid" {
		t.Fatalf("after first use the entry is %+v; want it bound and otherwise unchanged", after)
	}
	trusted["house-pat"] = append(trusted["house-pat"], "jira.evil.example")
	mustRefuse(t, CheckHost(v, "house-pat", after, "jira.evil.example"), "bound to https://jira.house.example")
}

// Rule 3, the redirect route: a host only the environment's configuration
// names cannot inherit a credential. The refusal says to re-run setup, and
// nothing is written -- a refused use must not bind.
func TestAnUnboundCredentialAtAHostOnlyTheEnvironmentNamesIsRefused(t *testing.T) {
	v, _ := trusting(t, map[string][]string{"house-pat": {"jira.house.example"}})
	if err := v.Put("house-pat", transport.Credential{Token: "t"}); err != nil {
		t.Fatal(err)
	}
	c, _ := v.Get("house-pat")
	mustRefuse(t, CheckHost(v, "house-pat", c, "jira.evil.example"),
		`"house-pat" records no host`, "gives it only https://jira.house.example", "not https://jira.evil.example",
		"nothing was sent", "antler auth setup", "$XDG_CONFIG_HOME")
	if after, _ := v.Get("house-pat"); after.Host != "" {
		t.Fatalf("a refused use bound the credential to %s", after.Host)
	}
}

// Rule 3, the unclaimed-key route: a key nothing the person installed claims
// -- a removed organisation's -- is claimed by nothing that can vouch for it.
func TestAnUnclaimedKeyCannotBeInherited(t *testing.T) {
	v, _ := trusting(t, map[string][]string{})
	if err := v.Put("orphan-pat", transport.Credential{Token: "t"}); err != nil {
		t.Fatal(err)
	}
	c, _ := v.Get("orphan-pat")
	mustRefuse(t, CheckHost(v, "orphan-pat", c, "jira.anywhere.example"),
		`"orphan-pat" records no host`, "gives it no host at all", "antler auth setup")
}

// A legacy per-source item is judged by the same rule on every use and never
// written anywhere: copying it into the vault is `antler auth migrate`'s.
func TestALegacyItemIsJudgedButNeverCopied(t *testing.T) {
	v, kr := trusting(t, map[string][]string{"house-pat": {"jira.house.example"}})
	kr.items["house-pat"] = "legacy"
	c, err := v.Get("house-pat")
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckHost(v, "house-pat", c, "jira.house.example"); err != nil {
		t.Fatalf("a legacy item at its trusted host was refused: %v", err)
	}
	mustRefuse(t, CheckHost(v, "house-pat", c, "jira.evil.example"), "records no host")
	if v.Exists() || kr.puts != 0 {
		t.Fatalf("judging a legacy item wrote something (vault file %v, OS-store writes %d)", v.Exists(), kr.puts)
	}
}

// What nobody can vouch for is refused, not allowed: a configuration that
// cannot be read, and a vault with no trust at all.
func TestNoTrustedAnswerRefusesRatherThanAllows(t *testing.T) {
	v, _ := tempVault(t)
	v.trust = func() (map[string][]string, error) { return nil, errors.New("broken profile") }
	if err := v.Put("house-pat", transport.Credential{Token: "t"}); err != nil {
		t.Fatal(err)
	}
	c, _ := v.Get("house-pat")
	mustRefuse(t, CheckHost(v, "house-pat", c, "jira.house.example"), "could not be read", "broken profile")

	bare, _ := tempVault(t)
	mustRefuse(t, CheckHost(bare, "house-pat", transport.Credential{Token: "t"}, "jira.house.example"), "records no host")
}

// The store every command opens judges unbound credentials against the real
// unredirectable configuration. Were it not an unboundJudge, CheckHost would
// let an unbound credential go anywhere, which is exactly #289.
func TestTheStoreEveryCommandOpensJudgesUnbound(t *testing.T) {
	t.Setenv("ANTLER_VAULT", t.TempDir()+"/credentials.enc")
	s := Open()
	if _, ok := s.(unboundJudge); !ok {
		t.Fatal("secret.Open's store cannot judge an unbound credential")
	}
	if s.(*vault).trust == nil {
		t.Fatal("secret.Open's store has no trusted configuration to judge by")
	}
}

// A store that cannot judge -- the Fake, a caller's own Getter -- leaves an
// unbound credential unbound, as every credential was before #289; one it
// returns bound is still held to its host.
func TestAGetterThatCannotJudgeStillHoldsABoundCredential(t *testing.T) {
	f := Fake{"k": "t"}
	c, _ := f.Get("k")
	if err := CheckHost(f, "k", c, "anywhere.example"); err != nil {
		t.Fatalf("the Fake's unbound credential was refused: %v", err)
	}
	mustRefuse(t, CheckHost(f, "k", transport.Credential{Token: "t", Host: "https://here.example"}, "there.example"), "bound to")
}

// A bind writes only over the entry it judged. One replaced since -- by
// `antler auth add` in another process -- keeps what was put there.
func TestABindNeverOverwritesAReplacedEntry(t *testing.T) {
	v, _ := trusting(t, map[string][]string{"k": {"h.example"}})
	if err := v.Put("k", transport.Credential{Token: "old"}); err != nil {
		t.Fatal(err)
	}
	judged, _ := v.Get("k")
	if err := v.Put("k", transport.Credential{Token: "new"}); err != nil {
		t.Fatal(err)
	}
	if err := v.bind("k", judged, "https://h.example"); err != nil {
		t.Fatal(err)
	}
	if got, _ := v.Get("k"); got.Token != "new" || got.Host != "" {
		t.Fatalf("the bind wrote over a replaced entry: host %q", got.Host)
	}
}

// A vault an older build wrote -- JSON with no Host field -- reads as
// unbound, and one this build writes stays readable by it: the field is
// additive and omitted when empty.
func TestTheHostFieldIsAdditiveInTheVaultFile(t *testing.T) {
	v, _ := tempVault(t)
	if err := v.save(map[string]transport.Credential{"k": {Token: "t"}}); err != nil {
		t.Fatal(err)
	}
	c, err := v.Get("k")
	if err != nil || c.Host != "" {
		t.Fatalf("an older vault entry read as %+v, %v", c, err)
	}
	if _, err := os.Stat(v.path); err != nil {
		t.Fatal(err)
	}
}

// Binding writes on a read path, and the TUI builds clients from several
// goroutines at once, so this process's writes are serialised: none of them
// may drop another's, and none may leave a vault cut short.
func TestConcurrentWritesInOneProcessLoseNothing(t *testing.T) {
	v, _ := trusting(t, map[string][]string{})
	if err := v.Put("first", transport.Credential{Token: "t"}); err != nil {
		t.Fatal(err)
	}
	const n = 16
	done := make(chan error, n)
	for i := range n {
		go func() { done <- v.Put(fmt.Sprintf("k%02d", i), transport.Credential{Token: "t"}) }()
	}
	for range n {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	names, err := v.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != n+1 {
		t.Fatalf("%d of %d credentials survived concurrent writes: %q", len(names), n+1, names)
	}
}

// Judges is how a package outside this one asks whether a store will decide
// where an unbound credential may go. The vault does; the Fake does not, so
// the answer has to tell the two apart or internal/cli's check that its own
// store judges would pass on either.
func TestJudgesIsTrueOnlyForAStoreThatJudges(t *testing.T) {
	t.Setenv("ANTLER_VAULT", t.TempDir()+"/credentials.enc")
	if !Judges(Open()) {
		t.Fatal("Judges says secret.Open's store does not judge an unbound credential")
	}
	if Judges(Fake{"k": "t"}) {
		t.Fatal("Judges says the Fake judges an unbound credential; it never does")
	}
	if Judges(nil) {
		t.Fatal("Judges says a nil store judges")
	}
}
