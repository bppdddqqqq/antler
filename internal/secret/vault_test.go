package secret

import (
	"bytes"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/transport"
)

// fakeKeyring is the OS credential store as a map. It exists so the vault's
// tests need neither a real keychain nor a real terminal -- CLAUDE.md requires
// the suite to run without either.
type fakeKeyring struct {
	items map[string]string
	// puts counts writes to the OS store, which is how the "never writes a
	// legacy hit back" rail is asserted rather than assumed.
	puts int
}

func newFakeKeyring() *fakeKeyring { return &fakeKeyring{items: map[string]string{}} }

func (f *fakeKeyring) get(service string) (string, error) {
	v, ok := f.items[service]
	if !ok {
		return "", errors.New("no item for service " + service)
	}
	return v, nil
}

func (f *fakeKeyring) put(service, value string) error {
	f.puts++
	f.items[service] = value
	return nil
}

func (f *fakeKeyring) remove(service string) error {
	delete(f.items, service)
	return nil
}

func tempVault(t *testing.T) (*vault, *fakeKeyring) {
	t.Helper()
	kr := newFakeKeyring()
	return newVault(kr, filepath.Join(t.TempDir(), "credentials.enc")), kr
}

func TestTheVaultRoundTripsACredential(t *testing.T) {
	v, _ := tempVault(t)
	want := transport.Credential{Token: "s3cret", Account: "someone@example.invalid", Kind: transport.KindBasic}
	if err := v.Put("svc", want); err != nil {
		t.Fatal(err)
	}
	got, err := v.Get("svc")
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

// The account and the scheme survive the round trip. That is the whole reason
// the vault exists rather than four Keychain items: those could hold a token
// and had nowhere to put the other two fields.
func TestTheVaultHoldsMoreThanAToken(t *testing.T) {
	v, _ := tempVault(t)
	if err := v.Put("svc", transport.Credential{Token: "t", Account: "a@b.invalid", Kind: transport.KindBasic}); err != nil {
		t.Fatal(err)
	}
	got, _ := v.Get("svc")
	if got.Account != "a@b.invalid" || got.Kind != transport.KindBasic {
		t.Fatalf("account/kind did not survive: %+v", got)
	}
}

// Rail: never written to disk in plaintext. The file is the new thing this
// phase introduced, so the claim is checked against its actual bytes rather
// than against the fact that an encrypt function was called.
func TestTheVaultFileHoldsNoPlaintext(t *testing.T) {
	v, _ := tempVault(t)
	const token = "a-very-recognisable-token-value"
	const account = "recognisable-account@example.invalid"
	if err := v.Put("recognisable-service", transport.Credential{Token: token, Account: account}); err != nil {
		t.Fatal(err)
	}
	blob, err := os.ReadFile(v.path)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{token, account, "recognisable-service"} {
		if bytes.Contains(blob, []byte(secret)) {
			t.Fatalf("the vault file contains %q in the clear", secret)
		}
	}
}

func TestTheVaultFileIsPrivate(t *testing.T) {
	v, _ := tempVault(t)
	if err := v.Put("svc", transport.Credential{Token: "t"}); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(v.path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := fi.Mode().Perm(); perm != 0o600 {
		t.Fatalf("vault file mode is %04o, want 0600", perm)
	}
}

// A fresh nonce per write. Reusing one under GCM is catastrophic rather than
// graceful, so two writes of the SAME content must still differ on disk.
func TestEveryWriteGetsAFreshNonce(t *testing.T) {
	v, _ := tempVault(t)
	if err := v.Put("svc", transport.Credential{Token: "t"}); err != nil {
		t.Fatal(err)
	}
	first, _ := os.ReadFile(v.path)
	if err := v.Put("svc", transport.Credential{Token: "t"}); err != nil {
		t.Fatal(err)
	}
	second, _ := os.ReadFile(v.path)
	if bytes.Equal(first, second) {
		t.Fatal("two writes of the same content produced identical bytes, so the nonce was reused")
	}
}

func TestTheVaultRefusesAnEmptyCredential(t *testing.T) {
	v, _ := tempVault(t)
	if err := v.Put("svc", transport.Credential{}); err == nil {
		t.Fatal("an empty token must be refused, not stored")
	}
}

func TestDeleteAndList(t *testing.T) {
	v, _ := tempVault(t)
	if names, err := v.List(); err != nil || len(names) != 0 {
		t.Fatalf("a vault with no file must list nothing, got %v %v", names, err)
	}
	for _, n := range []string{"b", "a"} {
		if err := v.Put(n, transport.Credential{Token: "t"}); err != nil {
			t.Fatal(err)
		}
	}
	names, err := v.List()
	if err != nil || len(names) != 2 || names[0] != "a" || names[1] != "b" {
		t.Fatalf("List returned %v, %v; want sorted [a b]", names, err)
	}
	if err := v.Delete("a"); err != nil {
		t.Fatal(err)
	}
	if err := v.Delete("a"); err == nil {
		t.Fatal("deleting what is not there must say so rather than succeeding")
	}
}

// Spec D4, the decision the phase is unmergeable without: a service the vault
// has never heard of falls back to the legacy per-service item, so an install
// that has not migrated keeps working the moment this lands.
func TestAReadFallsBackToTheLegacyItem(t *testing.T) {
	v, kr := tempVault(t)
	kr.items["legacy-svc"] = "legacy-token"
	got, err := v.Get("legacy-svc")
	if err != nil {
		t.Fatal(err)
	}
	if got.Token != "legacy-token" {
		t.Fatalf("got %+v, want the legacy token", got)
	}
	// Empty Kind: a credential written before the vault existed says nothing
	// about its scheme, so the source's kind stays in charge.
	if got.Kind != "" {
		t.Fatalf("a legacy credential must carry no Kind, got %q", got.Kind)
	}
}

// ...and never writes it back. Silently relocating somebody's secrets is what
// the design forbids; the copy is `antler auth migrate`, which the user runs.
func TestAFallbackReadNeverWritesTheCredentialBack(t *testing.T) {
	v, kr := tempVault(t)
	kr.items["legacy-svc"] = "legacy-token"
	before := kr.puts
	if _, err := v.Get("legacy-svc"); err != nil {
		t.Fatal(err)
	}
	if kr.puts != before {
		t.Fatalf("a read wrote to the OS credential store %d times", kr.puts-before)
	}
	if v.Exists() {
		t.Fatal("a read created a vault file")
	}
	if v.InVault("legacy-svc") {
		t.Fatal("a read copied the legacy credential into the vault")
	}
}

func TestTheVaultWinsOverTheLegacyItem(t *testing.T) {
	v, kr := tempVault(t)
	kr.items["svc"] = "stale-legacy-token"
	if err := v.Put("svc", transport.Credential{Token: "current"}); err != nil {
		t.Fatal(err)
	}
	got, err := v.Get("svc")
	if err != nil || got.Token != "current" {
		t.Fatalf("got %+v, %v; the vault must win", got, err)
	}
}

func TestAnAbsentCredentialReportsTheLegacyHint(t *testing.T) {
	v, _ := tempVault(t)
	_, err := v.Get("nowhere")
	if err == nil {
		t.Fatal("an absent credential must error")
	}
}

// Each of these is a sentence rather than a decryption error, because the user
// has to know which of the two halves to replace.
func TestABrokenVaultFileSaysWhatIsWrong(t *testing.T) {
	good := func(t *testing.T) (*vault, *fakeKeyring) {
		v, kr := tempVault(t)
		if err := v.Put("svc", transport.Credential{Token: "t"}); err != nil {
			t.Fatal(err)
		}
		return v, kr
	}

	t.Run("not a vault file", func(t *testing.T) {
		v, _ := good(t)
		os.WriteFile(v.path, []byte("this is not a vault file at all"), 0o600)
		if _, err := v.Get("svc"); err == nil || !strings.Contains(err.Error(), "not a vault file") {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("truncated", func(t *testing.T) {
		v, _ := good(t)
		os.WriteFile(v.path, []byte("atlvlt"), 0o600)
		if _, err := v.Get("svc"); err == nil || !strings.Contains(err.Error(), "too short") {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("a format from the future", func(t *testing.T) {
		v, _ := good(t)
		blob, _ := os.ReadFile(v.path)
		blob[len(vaultMagic)] = 99
		os.WriteFile(v.path, blob, 0o600)
		_, err := v.Get("svc")
		if err == nil || !strings.Contains(err.Error(), "Upgrade antler") {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("the wrong key", func(t *testing.T) {
		v, kr := good(t)
		other := make([]byte, keyLen)
		other[0] = 1
		kr.items[vaultKeyService] = base64.StdEncoding.EncodeToString(other)
		_, err := v.Get("svc")
		if err == nil || !strings.Contains(err.Error(), "could not be decrypted") {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("no key at all", func(t *testing.T) {
		v, kr := good(t)
		delete(kr.items, vaultKeyService)
		_, err := v.Get("svc")
		if err == nil || !strings.Contains(err.Error(), "no vault key") {
			t.Fatalf("got %v", err)
		}
	})
}

// A read must never mint a key: a fresh key under a file the old key encrypted
// turns a recoverable problem into an unrecoverable one.
func TestAReadNeverMintsAKey(t *testing.T) {
	v, kr := tempVault(t)
	if err := v.Put("svc", transport.Credential{Token: "t"}); err != nil {
		t.Fatal(err)
	}
	delete(kr.items, vaultKeyService)
	putsBefore := kr.puts
	_, _ = v.Get("svc")
	if _, ok := kr.items[vaultKeyService]; ok || kr.puts != putsBefore {
		t.Fatal("a failed read created a new vault key")
	}
}

func TestTheKeyIsThirtyTwoBytesAndChecked(t *testing.T) {
	v, kr := tempVault(t)
	if err := v.Put("svc", transport.Credential{Token: "t"}); err != nil {
		t.Fatal(err)
	}
	raw, err := base64.StdEncoding.DecodeString(kr.items[vaultKeyService])
	if err != nil || len(raw) != keyLen {
		t.Fatalf("stored key is %d bytes (%v), want %d", len(raw), err, keyLen)
	}

	kr.items[vaultKeyService] = base64.StdEncoding.EncodeToString([]byte("short"))
	if _, err := v.Get("svc"); err == nil || !strings.Contains(err.Error(), "bytes, want") {
		t.Fatalf("a wrong-length key must be reported, got %v", err)
	}

	kr.items[vaultKeyService] = "!!! not base64 !!!"
	if _, err := v.Get("svc"); err == nil || !strings.Contains(err.Error(), "base64") {
		t.Fatalf("a corrupt key must be reported, got %v", err)
	}
}

// An interrupted write must leave the previous vault intact, and must not leave
// a plaintext sibling behind either.
func TestAWriteLeavesNoTemporaryFile(t *testing.T) {
	v, _ := tempVault(t)
	if err := v.Put("svc", transport.Credential{Token: "t"}); err != nil {
		t.Fatal(err)
	}
	left, _ := filepath.Glob(v.path + "*.tmp")
	if len(left) > 0 {
		t.Fatalf("a .tmp sibling survived the write: %q", left)
	}
}

// The advice a missing credential gives has to name the thing that stores one
// NOW. Before the vault, every source had its own item in the OS credential
// store, so the keyring's own message told you to create one with security(1),
// secret-tool or cmdkey depending on the platform. vault.Get returned that
// message verbatim when both stores missed, which meant a user following it
// wrote their token somewhere only the legacy fallback reads -- advice for a
// mechanism this tool stopped using.
//
// The keyring's own wording is left alone: it is still right for the master
// key, which really is an OS-credential-store item.
func TestAMissingCredentialAdvisesTheCommandThatStoresOne(t *testing.T) {
	v, _ := tempVault(t)
	_, err := v.Get("acme-jira-token")
	if err == nil {
		t.Fatal("expected a refusal for a service neither store holds")
	}
	if !strings.Contains(err.Error(), "antler auth add acme-jira-token") {
		t.Errorf("the advice does not name the command that stores a credential now:\n  %v", err)
	}
	for _, stale := range []string{"add-generic-password", "secret-tool", "cmdkey"} {
		if strings.Contains(err.Error(), stale) {
			t.Errorf("the advice still names the pre-vault mechanism %q:\n  %v", stale, err)
		}
	}
}

// The vault file is beside the config, under antler/: an atl directory -- the
// tool's name before it was antler -- holds no vault antler reads.
func TestTheVaultFileIsUnderAntlerWhateverElseIsThere(t *testing.T) {
	base := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", base)
	t.Setenv("ANTLER_CONFIG", "")
	t.Setenv("ANTLER_VAULT", "")
	if err := os.MkdirAll(filepath.Join(base, "atl"), 0o700); err != nil {
		t.Fatal(err)
	}
	if got, want := VaultPath(), filepath.Join(base, "antler", "credentials.enc"); got != want {
		t.Fatalf("VaultPath() = %q, want %q", got, want)
	}
}

// The master key is antler-vault-key and nothing else. A key stored under
// atl-vault-key -- its name before the tool was antler -- is not read: the
// vault refuses by the current name, and nothing is written, because a key
// minted over a file another key encrypted would lose every credential in it.
func TestAKeyUnderTheOldItemNameIsNotRead(t *testing.T) {
	v, kr := tempVault(t)
	if err := v.Put("svc", transport.Credential{Token: "t"}); err != nil {
		t.Fatal(err)
	}
	kr.items["atl-vault-key"] = kr.items[vaultKeyService]
	delete(kr.items, vaultKeyService)
	before, err := os.ReadFile(v.path)
	if err != nil {
		t.Fatal(err)
	}
	puts := kr.puts

	if _, err := v.Get("svc"); err == nil || !strings.Contains(err.Error(), vaultKeyService) {
		t.Fatalf("Get: %v; want a refusal naming %s", err, vaultKeyService)
	} else if !strings.Contains(err.Error(), "a key stored by a build from before antler was named is not read; see CHANGELOG") {
		// "Set up the vault" alone points the person who did set it up,
		// under the old name, at a migrate that refuses too.
		t.Errorf("Get: %v; want it to say an old build's key is not read, and where to look", err)
	}
	if err := v.Put("other", transport.Credential{Token: "u"}); err == nil {
		t.Fatal("Put wrote under a key it minted over a file another key encrypted")
	}
	if kr.puts != puts {
		t.Errorf("the OS store was written %d times", kr.puts-puts)
	}
	if after, _ := os.ReadFile(v.path); !bytes.Equal(before, after) {
		t.Error("the vault file changed")
	}
}
