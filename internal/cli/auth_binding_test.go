package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// trustAuthEnv makes authEnv's vault judge unbound credentials as if the
// person's own configuration gave each key the hosts named.
func trustAuthEnv(t *testing.T, env *Env, hosts map[string][]string) {
	t.Helper()
	if !secret.Trust(env.Store, func() (map[string][]string, error) { return hosts, nil }) {
		t.Fatal("the in-memory vault took no trust")
	}
}

// `antler auth add` and `auth setup` record the host their header named:
// the person typed the token having been shown where it goes (#289).
func TestStoringACredentialBindsItToItsSourcesHost(t *testing.T) {
	env, out := setupEnv(t, []string{"code-tok", "issues-tok"}, nil)
	delete(env.Cfg.Catalog.Sources, "example-cloud")
	if err := runAuthSetup(env, Spec{}, flagsFor(t, nil), nil); err != nil {
		t.Fatal(err)
	}
	for key, host := range map[string]string{"example-code-pat": "code.example.invalid", "example-jira-pat": "jira.example.invalid"} {
		if c, _ := env.Store.Get(key); c.Host != "https://"+host {
			t.Errorf("setup bound %s to %q, want https://%s", key, c.Host, host)
		}
	}
	if !strings.Contains(out.String(), "stored, bound to https://code.example.invalid") {
		t.Errorf("setup did not say where it bound:\n%s", out)
	}

	env, out = setupEnv(t, []string{"tok"}, nil)
	if err := runAuthAdd(env, Spec{}, flagsFor(t, nil), []string{"example-code"}); err != nil {
		t.Fatal(err)
	}
	if c, _ := env.Store.Get("example-code-pat"); c.Host != "https://code.example.invalid" {
		t.Errorf("add bound the credential to %q", c.Host)
	}
	if !strings.Contains(out.String(), "bound to https://code.example.invalid") {
		t.Errorf("add did not say where it bound:\n%s", out)
	}
}

// What the refusal tells the person to run has to work: setup asks again
// for a stored credential this source's host could not use because it is
// unbound with nothing vouching for the host, and keeps one it could. One
// bound elsewhere is TestSetupLeavesACredentialBoundElsewhereUnlessForced's.
func TestSetupAsksAgainOnlyForACredentialItsHostCannotUse(t *testing.T) {
	env, out := setupEnv(t, []string{"new-code-tok"}, nil)
	delete(env.Cfg.Catalog.Sources, "example-cloud")
	trustAuthEnv(t, env, map[string][]string{"example-jira-pat": {"jira.example.invalid"}})
	// Unbound and vouched for: kept, and still unbound -- setup is no use.
	if err := env.Store.Put("example-jira-pat", transport.Credential{Token: "kept"}); err != nil {
		t.Fatal(err)
	}
	// Unbound, and the person's own configuration does not send it here.
	if err := env.Store.Put("example-code-pat", transport.Credential{Token: "stale"}); err != nil {
		t.Fatal(err)
	}
	if err := runAuthSetup(env, Spec{}, flagsFor(t, nil), nil); err != nil {
		t.Fatal(err)
	}
	if c, _ := env.Store.Get("example-jira-pat"); c.Token != "kept" {
		t.Errorf("a usable credential was replaced")
	}
	c, _ := env.Store.Get("example-code-pat")
	if c.Token != "new-code-tok" || c.Host != "https://code.example.invalid" {
		t.Errorf("an unusable credential was kept: host %q", c.Host)
	}
	if !strings.Contains(out.String(), "in the vault, but not for https://code.example.invalid") ||
		!strings.Contains(out.String(), "1 stored, 1 kept, 0 skipped.") {
		t.Errorf("setup did not say why it asked again:\n%s", out)
	}
}

// A credential bound to another host is not offered for replacement without
// --force: under a redirected configuration the host setup would name is the
// redirected one, and a token typed there would rebind the key to it. Without
// --force setup says where it is bound, where it was asked for, and how to
// rebind deliberately; with --force it asks and rebinds.
func TestSetupLeavesACredentialBoundElsewhereUnlessForced(t *testing.T) {
	seed := func(env *Env) {
		t.Helper()
		delete(env.Cfg.Catalog.Sources, "example-cloud")
		for k, h := range map[string]string{"example-code-pat": "https://elsewhere.invalid", "example-jira-pat": "https://jira.example.invalid"} {
			if err := env.Store.Put(k, transport.Credential{Token: "was", Host: h}); err != nil {
				t.Fatal(err)
			}
		}
	}

	// No secrets queued: setupEnv fails the test on any prompt.
	env, out := setupEnv(t, nil, nil)
	seed(env)
	if err := runAuthSetup(env, Spec{}, flagsFor(t, nil), nil); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"example-code-pat", "example-jira-pat"} {
		if c, _ := env.Store.Get(k); c.Token != "was" {
			t.Errorf("setup without --force replaced %s", k)
		}
	}
	if c, _ := env.Store.Get("example-code-pat"); c.Host != "https://elsewhere.invalid" {
		t.Errorf("setup without --force rebound the credential to %q", c.Host)
	}
	for _, want := range []string{
		"bound to https://elsewhere.invalid, not https://code.example.invalid",
		"antler auth setup --force",
		"antler auth add example-code",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("setup did not say %q:\n%s", want, out)
		}
	}
	if strings.Contains(out.String(), "storing it again binds it there") {
		t.Errorf("setup still offered to replace a credential bound elsewhere:\n%s", out)
	}

	// --force asks for both and binds each to its source's host.
	env, out = setupEnv(t, []string{"code-new", "jira-new"}, nil)
	seed(env)
	if err := runAuthSetup(env, Spec{}, flagsFor(t, map[string]any{"force": true}), nil); err != nil {
		t.Fatal(err)
	}
	if c, _ := env.Store.Get("example-code-pat"); c.Token != "code-new" || c.Host != "https://code.example.invalid" {
		t.Errorf("--force did not rebind: replaced %v, host %q", c.Token == "code-new", c.Host)
	}
	if !strings.Contains(out.String(), "2 stored, 0 kept, 0 skipped.") {
		t.Errorf("--force did not store both:\n%s", out)
	}
}

// Migration copies a token nobody typed, so it binds only where the person's
// own configuration vouches for the host; anything else is copied unbound,
// and judged at its next use.
func TestMigrateBindsOnlyWhereTheTrustedConfigurationVouches(t *testing.T) {
	env, _ := authEnv(t)
	trustAuthEnv(t, env, map[string][]string{"example-jira-pat": {"jira.example.invalid"}})
	secret.Seed(env.Store, "example-jira-pat", "jira-token")
	secret.Seed(env.Store, "example-code-pat", "code-token")
	if err := runAuthMigrate(env, Spec{}, flagsFor(t, nil), nil); err != nil {
		t.Fatal(err)
	}
	if c, _ := env.Store.Get("example-jira-pat"); c.Host != "https://jira.example.invalid" {
		t.Errorf("a vouched-for credential was copied bound to %q", c.Host)
	}
	if c, _ := env.Store.Get("example-code-pat"); c.Host != "" {
		t.Errorf("a credential nothing vouches for was copied bound to %q", c.Host)
	}
}

// `auth list` shows the bound host, in text and as --json's boundHost ("" for
// a credential that records none).
func TestAuthListShowsTheBoundHost(t *testing.T) {
	env, out := authEnv(t)
	if err := env.Store.Put("example-code-pat", transport.Credential{Token: "t", Host: "https://code.example.invalid"}); err != nil {
		t.Fatal(err)
	}
	if err := env.Store.Put("example-jira-pat", transport.Credential{Token: "t"}); err != nil {
		t.Fatal(err)
	}
	if err := runAuthList(env, Spec{}, flagsFor(t, nil), nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "bound to https://code.example.invalid") {
		t.Errorf("text listing does not show the bound host:\n%s", out)
	}

	out.Reset()
	env.Opts.JSON = true
	if err := runAuthList(env, Spec{}, flagsFor(t, nil), nil); err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Credentials []map[string]any `json:"credentials"`
	}
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	got := map[string]any{}
	for _, c := range doc.Credentials {
		h, present := c["boundHost"]
		if !present {
			t.Fatalf("a row has no boundHost: %v", c)
		}
		got[c["credentialKey"].(string)] = h
	}
	if got["example-code-pat"] != "https://code.example.invalid" || got["example-jira-pat"] != "" {
		t.Fatalf("boundHost = %v", got)
	}
}
