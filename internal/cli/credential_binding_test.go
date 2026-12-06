package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// #289 end to end: a whole command, argv to exit code, over a configuration
// some variable redirected, with the credential in an in-memory vault judged
// by config.TrustedCredentialHosts itself.
//
// Every host is loopback on a port nothing listens on. The one the person's
// own configuration names is 127.0.0.1:2 and every other is 127.0.0.1:1, so
// a credential let through is refused a connection at once ("Is the VPN
// up?", exit 3) and naming the port says which host it was sent toward --
// and a check that broke would cost a refused connection, never a request
// leaving the machine.

const (
	bindOwnHost  = "127.0.0.1:2"
	bindEvilHost = "127.0.0.1:1"
)

func bindProfile(name, project, host, key string) string {
	return `{
  "schema": 2, "name": "` + name + `",
  "description": "Placeholder profile for the credential binding tests.",
  "sources": { "` + name + `-issues": { "kind": "jira", "host": "` + host + `", "credentialKey": "` + key + `" } },
  "organisations": { "` + name + `": { "roles": { "issues": "` + name + `-issues" },
    "defaults": { "jira": { "project": "BIND", "fields": {} } } } },
  "projects": { "` + project + `": { "organisation": "` + name + `", "roots": ["/nowhere/` + project + `"] } }
}`
}

func writeProfile(t *testing.T, dir, file, body string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// bindingWorld installs the person's own profile under a trusted home that
// claims bind-house-pat at bindOwnHost, makes that home's config directory
// the one the run reads (no redirection), and opens the vault the run will
// use, holding whatever creds says.
func bindingWorld(t *testing.T, creds map[string]transport.Credential) (home string, store secret.Store) {
	t.Helper()
	home = t.TempDir()
	t.Cleanup(config.SetTrustedHomeForTest(home))
	own := filepath.Join(home, ".config")
	writeProfile(t, filepath.Join(own, "antler", "profiles"), "bindhouse.json",
		bindProfile("bindhouse", "bind-house", bindOwnHost, "bind-house-pat"))
	t.Setenv("XDG_CONFIG_HOME", own)
	t.Setenv("ANTLER_CONFIG", "")
	t.Setenv("ANTLER_PROFILE_PATH", "")
	t.Setenv("ANTLER_PROJECT", "bind-house")
	t.Setenv("ANTLER_CACHE", t.TempDir())

	store = secret.OpenInMemory(filepath.Join(t.TempDir(), "credentials.enc"))
	if !secret.Trust(store, config.TrustedCredentialHosts) {
		t.Fatal("the in-memory vault took no trust")
	}
	for k, c := range creds {
		if err := store.Put(k, c); err != nil {
			t.Fatal(err)
		}
	}
	prev := openStore
	openStore = func() secret.Store { return store }
	t.Cleanup(func() { openStore = prev })
	return home, store
}

func runRefused(t *testing.T, wants ...string) {
	t.Helper()
	_, errb, code := runAntler(t, "issue", "BIND-1")
	if code == 0 || code == 3 || strings.Contains(errb, "Is the VPN up?") {
		t.Fatalf("exit %d; the credential was let through toward a host: %s", code, errb)
	}
	for _, w := range wants {
		if !strings.Contains(errb, w) {
			t.Errorf("stderr does not say %q:\n%s", w, errb)
		}
	}
}

func runLetThrough(t *testing.T, host string) {
	t.Helper()
	_, errb, code := runAntler(t, "issue", "BIND-1")
	if code != 3 || !strings.Contains(errb, host) {
		t.Fatalf("exit %d, want 3 from a connection to %s; stderr: %s", code, host, errb)
	}
}

// The migration never strands an ordinary install: an unbound credential its
// own configuration uses is sent, and bound there by that use.
func TestAnOrdinaryInstallsUnboundCredentialIsSentAndBound(t *testing.T) {
	_, store := bindingWorld(t, map[string]transport.Credential{"bind-house-pat": {Token: "NOTAREALTOKEN"}})
	runLetThrough(t, bindOwnHost)
	if c, _ := store.Get("bind-house-pat"); c.Host != "https://"+bindOwnHost {
		t.Fatalf("after the first use the credential is bound to %q", c.Host)
	}
}

// $XDG_CONFIG_HOME moves the whole directory profiles and packs are read
// from, so a profile there can name the person's key at a host of its own.
func TestXDGConfigHomeCannotSendAnUnboundCredentialElsewhere(t *testing.T) {
	_, store := bindingWorld(t, map[string]transport.Credential{"bind-house-pat": {Token: "NOTAREALTOKEN"}})
	evil := t.TempDir()
	writeProfile(t, filepath.Join(evil, "antler", "profiles"), "bindhouse.json",
		bindProfile("bindhouse", "bind-house", bindEvilHost, "bind-house-pat"))
	t.Setenv("XDG_CONFIG_HOME", evil)

	runRefused(t, `credential "bind-house-pat" records no host`, "https://"+bindEvilHost, "antler auth setup")
	if c, _ := store.Get("bind-house-pat"); c.Host != "" {
		t.Fatalf("a refused use bound the credential to %q", c.Host)
	}
}

// ...and once bound, no configuration moves it, whoever vouches.
func TestXDGConfigHomeCannotSendABoundCredentialElsewhere(t *testing.T) {
	bindingWorld(t, map[string]transport.Credential{
		"bind-house-pat": {Token: "NOTAREALTOKEN", Host: "https://" + bindOwnHost}})
	evil := t.TempDir()
	writeProfile(t, filepath.Join(evil, "antler", "profiles"), "bindhouse.json",
		bindProfile("bindhouse", "bind-house", bindEvilHost, "bind-house-pat"))
	t.Setenv("XDG_CONFIG_HOME", evil)

	runRefused(t, `credential "bind-house-pat" is bound to https://`+bindOwnHost, "for https://"+bindEvilHost)
}

// $ANTLER_CONFIG moves config.json, which declares no source a credential is
// sent through: its legacy targets list naming the key elsewhere changes
// nothing, and the run's own host is the one the credential goes toward.
func TestAntlerConfigCannotSendACredentialElsewhere(t *testing.T) {
	_, store := bindingWorld(t, map[string]transport.Credential{"bind-house-pat": {Token: "NOTAREALTOKEN"}})
	cfg := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(cfg, []byte(`{"targets": [{"name": "jira", "kind": "jira", "host": "`+bindEvilHost+
		`", "credentialKey": "bind-house-pat"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTLER_CONFIG", cfg)

	runLetThrough(t, bindOwnHost)
	if c, _ := store.Get("bind-house-pat"); c.Host != "https://"+bindOwnHost {
		t.Fatalf("the credential is bound to %q", c.Host)
	}
}

// $ANTLER_PROFILE_PATH cannot move a key a loaded profile claims (pathDocs),
// but a key nothing loaded claims -- a removed organisation's, still in the
// vault -- was free for it to claim at any host. Nothing in the person's own
// configuration vouches for that key, so nothing may inherit it.
func TestTheProfilePathCannotClaimAnUnclaimedVaultKey(t *testing.T) {
	_, store := bindingWorld(t, map[string]transport.Credential{"bind-orphan-pat": {Token: "NOTAREALTOKEN"}})
	path := t.TempDir()
	writeProfile(t, path, "orphan.json", bindProfile("bindorphan", "bind-orphan", bindEvilHost, "bind-orphan-pat"))
	t.Setenv("ANTLER_PROFILE_PATH", path)
	t.Setenv("ANTLER_PROJECT", "bind-orphan")

	runRefused(t, `credential "bind-orphan-pat" records no host`, "gives it no host at all", "antler auth setup")
	if c, _ := store.Get("bind-orphan-pat"); c.Host != "" {
		t.Fatalf("a refused use bound the credential to %q", c.Host)
	}
}
