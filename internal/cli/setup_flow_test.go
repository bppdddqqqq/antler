package cli

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/setup"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// The first run's reads after the probes, answered only to the credential
// the test types. The bodies are each product's documented shape (the sign-in
// is unmeasured, A15): Jira Cloud's myself carries an accountId, Data
// Center's a name.
func basicAuth(account, token string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(account+":"+token))
}

func readFixture(t *testing.T, parts ...string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(append([]string{"..", "..", "tests", "fixtures"}, parts...)...))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// cloudSiteAnswers is example.atlassian.net: the measured anonymous probes,
// and the three reads a signed-in first run makes, each for auth alone.
func cloudSiteAnswers(t *testing.T, auth string) map[[2]string]httpAnswer {
	t.Helper()
	answers := fixtureAnswers(t)
	const site = "example.atlassian.net"
	answers[[2]string{site, "/rest/api/2/myself"}] = httpAnswer{Status: 200, ContentType: "application/json", Auth: auth,
		Body: `{"accountId":"5b10a2844c20165700ede21g","displayName":"Person Example","active":true}`}
	answers[[2]string{site, "/rest/api/2/project/search?maxResults=30&orderBy=key"}] = httpAnswer{Status: 200,
		ContentType: "application/json", Auth: auth, Body: readFixture(t, "jira", "projects-cloud-search.json")}
	answers[[2]string{site, "/wiki/rest/api/space?limit=50&type=global"}] = httpAnswer{Status: 200,
		ContentType: "application/json", Auth: auth,
		Body: `{"results":[{"key":"DOCS","name":"Docs"},{"key":"TEAM","name":"Team"}],"_links":{}}`}
	return answers
}

// vaultHas is whether the env's vault holds key with exactly token, for
// account at host -- compared here, so a failure says which part differs and
// never prints the token.
func vaultHas(t *testing.T, env *Env, key, token, account, host string) {
	t.Helper()
	c, err := env.Store.Get(key)
	if err != nil {
		t.Fatalf("the vault holds no %s: %v", key, err)
	}
	if c.Token != token {
		t.Errorf("%s holds a different token from the one typed", key)
	}
	if c.Account != account || c.Host != host {
		t.Errorf("%s is for account %q at %q, want %q at %q", key, c.Account, c.Host, account, host)
	}
}

func vaultEmpty(t *testing.T, env *Env) {
	t.Helper()
	if keys, err := env.Store.List(); err != nil || len(keys) != 0 {
		t.Errorf("the vault holds %v (%v)", keys, err)
	}
}

// readProfile is an installed profile's bytes and its model, failing unless
// setup could read it back without loss.
func readProfile(t *testing.T, dir, name string) (string, *setup.Workspace) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	w, err := setup.Editable(raw)
	if err != nil {
		t.Fatalf("%s.json is not one setup reads back: %v\n%s", name, err, raw)
	}
	if _, err := config.ParseProfile(raw, name+".json"); err != nil {
		t.Fatal(err)
	}
	return string(raw), w
}

// rehost serves every answer for from at to instead. The measured Data
// Center Jira is jira.example.com, an example's placeholder, which no token is
// asked for or sent to (I1); a sign-in test serves it under .invalid.
func rehost(answers map[[2]string]httpAnswer, from, to string) map[[2]string]httpAnswer {
	for k, a := range answers {
		if k[0] == from {
			delete(answers, k)
			answers[[2]string{to, k[1]}] = a
		}
	}
	return answers
}

func countPrompts(log *wizardLog, sub string) int {
	n := 0
	for _, p := range log.prompts {
		if strings.Contains(p, sub) {
			n++
		}
	}
	return n
}

func TestTheFirstRunConnectsJiraAndConfluenceOnOneCloudSite(t *testing.T) {
	dir := profileHome(t)
	srv := detectServer(t, cloudSiteAnswers(t, basicAuth("person@example.invalid", "tok")))
	env, log := wizardEnv(t, srv, []string{"tok"},
		[]string{"1 2", "https://example.atlassian.net/browse/KEY-1", "person@example.invalid", "1", "", "y"})
	if err := runSetup(env, Spec{}, flagLookup{}, nil); err != nil {
		t.Fatalf("%v\nstdout:\n%s", err, log.stdout())
	}
	if n := countPrompts(log, "email"); n != 1 {
		t.Errorf("asked for an email %d times; prompts %q", n, log.prompts)
	}
	if n := countPrompts(log, "token"); n != 1 {
		t.Errorf("asked for a token %d times; prompts %q", n, log.prompts)
	}
	if log.asked("Confluence address") {
		t.Errorf("asked for Confluence's address on a site already found to have it")
	}
	raw, w := readProfile(t, dir, "example")
	if len(w.Sources) != 2 || w.Sources[0].CredentialKey != "example-atlassian-net" ||
		w.Sources[1].CredentialKey != "example-atlassian-net" {
		t.Errorf("the two sources do not share one key:\n%s", raw)
	}
	if w.JiraProject != "ALPHA" || w.Sources[0].Contract != "jira-cloud" || w.Sources[1].Contract != "confluence-cloud" {
		t.Errorf("profile:\n%s", raw)
	}
	cfg, err := config.Load(config.Path())
	if err != nil || cfg.DefaultOrganisation != "example" {
		t.Errorf("defaultOrganisation = %q (%v)", cfg.DefaultOrganisation, err)
	}
	vaultHas(t, env, "example-atlassian-net", "tok", "person@example.invalid", "https://example.atlassian.net")
	out := log.stdout()
	for _, want := range []string{
		"✓ Signed in as 5b10a2844c20165700ede21g (Person Example) · Jira: 2+ projects · Confluence: 2 spaces",
		"Confluence answers on example.atlassian.net too",
		"  1) ALPHA  Alpha",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout lacks %q:\n%s", want, out)
		}
	}
	if !strings.HasSuffix(out, "Try: antler mine\n") {
		t.Errorf("stdout does not end with the next step:\n%s", out)
	}
	if strings.Contains(out, "tok\n") || strings.Contains(raw, "tok\"") {
		t.Errorf("the token was printed or written")
	}
	// The wizard's Env sees the workspace it wrote, for the menu after it.
	if _, ok := env.Cfg.Catalog.Organisations["example"]; !ok {
		t.Errorf("env.Cfg was not reassembled after the write")
	}
}

// Phase 3 review M5: D7's line about the plugin printed whenever `claude` was
// on PATH, the plugin's own users included. It is offered only while Claude
// Code's bookkeeping lists no antler plugin -- read from the file, never by
// running claude.
func TestThePluginLineIsOfferedOnlyWhileThePluginIsNotInstalled(t *testing.T) {
	const line = "Claude Code: antler is also a Claude Code plugin"
	bin := t.TempDir()
	ran := filepath.Join(t.TempDir(), "ran")
	// A claude that records any run: the check must not start it.
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\ntouch '"+ran+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, tc := range []struct {
		name      string
		installed string // installed_plugins.json, "" for none
		want      bool
	}{
		{"no bookkeeping", "", true},
		{"another plugin only", `{"version": 2, "plugins": {"other@market": [{"scope": "user"}]}}`, true},
		{"the plugin installed", `{"version": 2, "plugins": {"antler@antler": [{"scope": "user"}]}}`, false},
		{"from another marketplace", `{"version": 2, "plugins": {"antler@elsewhere": [{"scope": "user"}]}}`, false},
		{"unreadable bookkeeping", `{not json`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plugins := t.TempDir()
			t.Setenv("CLAUDE_PLUGINS_DIR", plugins)
			if tc.installed != "" {
				if err := os.WriteFile(filepath.Join(plugins, "installed_plugins.json"), []byte(tc.installed), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			profileHome(t)
			srv := detectServer(t, cloudSiteAnswers(t, basicAuth("person@example.invalid", "tok")))
			env, log := wizardEnv(t, srv, []string{"tok"},
				[]string{"1 2", "example.atlassian.net", "person@example.invalid", "", "", "y"})
			if err := runSetup(env, Spec{}, flagLookup{}, nil); err != nil {
				t.Fatalf("%v\nstdout:\n%s", err, log.stdout())
			}
			if got := strings.Contains(log.stdout(), line); got != tc.want {
				t.Errorf("the plugin line printed = %v, want %v\nstdout:\n%s", got, tc.want, log.stdout())
			}
		})
	}
	if _, err := os.Stat(ran); err == nil {
		t.Errorf("the check ran claude")
	}
}

// legacyWatch is a vault that notes each Get for a key the vault itself does
// not hold: on a real machine that Get falls back to the OS credential store,
// a keychain prompt per key that setup has no reason to set off.
type legacyWatch struct {
	vaultStore
	asked []string
}

func (w *legacyWatch) Get(key string) (transport.Credential, error) {
	if !w.InVault(key) {
		w.asked = append(w.asked, key)
	}
	return w.vaultStore.Get(key)
}

// M8: the wizard asks the vault, never the OS credential store behind it --
// the email question included, which used to look up a stored account
// through the store's fallback.
func TestTheWizardNeverAsksTheOSCredentialStore(t *testing.T) {
	profileHome(t)
	srv := detectServer(t, cloudSiteAnswers(t, basicAuth("person@example.invalid", "tok")))
	env, log := wizardEnv(t, srv, []string{"tok"},
		[]string{"1 2", "example.atlassian.net", "person@example.invalid", "", "", "y"})
	v, err := env.vault()
	if err != nil {
		t.Fatal(err)
	}
	watch := &legacyWatch{vaultStore: v}
	env.Store = watch
	if err := runSetup(env, Spec{}, flagLookup{}, nil); err != nil {
		t.Fatalf("%v\nstdout:\n%s", err, log.stdout())
	}
	if len(watch.asked) != 0 {
		t.Errorf("asked the OS credential store for %v", watch.asked)
	}
	vaultHas(t, env, "example-atlassian-net", "tok", "person@example.invalid", "https://example.atlassian.net")
}

// The anti-goal: the preview's no leaves every file and the vault as they
// were, after every question was answered and the token typed.
func TestNothingIsWrittenBeforeThePreviewsYes(t *testing.T) {
	dir := profileHome(t)
	srv := detectServer(t, cloudSiteAnswers(t, basicAuth("person@example.invalid", "tok")))
	env, log := wizardEnv(t, srv, []string{"tok"},
		[]string{"1 2", "example.atlassian.net", "person@example.invalid", "", "", "n"})
	if err := runSetup(env, Spec{}, flagLookup{}, nil); err != nil {
		t.Fatalf("%v\nstdout:\n%s", err, log.stdout())
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("the profile directory holds %d files", len(entries))
	}
	if _, err := os.Stat(config.Path()); err == nil {
		t.Errorf("%s was written", config.Path())
	}
	vaultEmpty(t, env)
	if !strings.Contains(log.stdout(), "nothing was written") {
		t.Errorf("stdout:\n%s", log.stdout())
	}
}

// Review focus 3: a name in use is said and asked again, never suffixed, and
// the profile using it is left byte for byte.
func TestTheWizardReasksATakenName(t *testing.T) {
	dir := profileHome(t)
	taken := []byte(`{"schema":"3.7","name":"other","sources":{"other-gh":{"kind":"github","host":"api.github.com","credentialKey":"other-token","public":true}},` +
		`"organisations":{"example":{"roles":{"code":"other-gh"}}}}` + "\n")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "other.json"), taken, 0o600); err != nil {
		t.Fatal(err)
	}
	srv := detectServer(t, fixtureAnswers(t))
	env, log := wizardEnv(t, srv, []string{""}, []string{"3", "", "example", "acme", "y"})
	if err := env.addFlow(context.Background(), nil); err != nil {
		t.Fatalf("%v\nstdout:\n%s", err, log.stdout())
	}
	if !strings.Contains(log.stdout(), `"example" is already used by an organisation in`) {
		t.Errorf("stdout:\n%s", log.stdout())
	}
	if countPrompts(log, "Name this workspace") != 2 {
		t.Errorf("prompts %q", log.prompts)
	}
	readProfile(t, dir, "acme")
	if got, _ := os.ReadFile(filepath.Join(dir, "other.json")); string(got) != string(taken) {
		t.Errorf("other.json changed:\n%s", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "example.json")); err == nil {
		t.Error("example.json was written")
	}
	// Not the first workspace, so the default is not the wizard's to set.
	if cfg, _ := config.Load(config.Path()); cfg != nil && cfg.DefaultOrganisation != "" {
		t.Errorf("defaultOrganisation = %q", cfg.DefaultOrganisation)
	}
	// Enter at the token is a skip, said, and left for antler auth add.
	if out := log.stdout(); !strings.Contains(out, "skipped, nothing entered") ||
		!strings.Contains(out, "next: antler auth add acme-github") {
		t.Errorf("stdout:\n%s", out)
	}
	vaultEmpty(t, env)
}

// A2: github.com is the only GitHub, so it costs no address question; the
// repositories are offered from the signed-in account's own.
func TestGitHubAsksNoAddress(t *testing.T) {
	dir := profileHome(t)
	answers := fixtureAnswers(t)
	auth := "Bearer ghtok"
	answers[[2]string{"api.github.com", "/user"}] = httpAnswer{Status: 200, ContentType: "application/json", Auth: auth,
		Body: `{"login":"octo-example","name":"Octo Example"}`}
	answers[[2]string{"api.github.com", "/user/repos?affiliation=owner&per_page=30"}] = httpAnswer{Status: 200,
		ContentType: "application/json", Auth: auth,
		Body: `[{"name":"tool","full_name":"octo-example/tool"},{"name":"site","full_name":"octo-example/site"}]`}
	srv := detectServer(t, answers)
	env, log := wizardEnv(t, srv, []string{"ghtok"}, []string{"3", "1", "", "y"})
	if err := runSetup(env, Spec{}, flagLookup{}, nil); err != nil {
		t.Fatalf("%v\nstdout:\n%s", err, log.stdout())
	}
	if log.asked("address") {
		t.Errorf("asked for an address: %q", log.prompts)
	}
	raw, w := readProfile(t, dir, "github")
	if len(w.Sources) != 1 || w.Sources[0].Host != "api.github.com" || !w.Sources[0].Public {
		t.Errorf("profile:\n%s", raw)
	}
	if got := w.Repos["github"]; len(got) != 1 || got[0] != "octo-example/tool" {
		t.Errorf("repos %v:\n%s", got, raw)
	}
	vaultHas(t, env, "api-github-com", "ghtok", "", "https://api.github.com")
	for _, want := range []string{"✓ Signed in as octo-example (Octo Example)",
		"issue a token at https://github.com/settings/tokens", "  1) octo-example/tool"} {
		if !strings.Contains(log.stdout(), want) {
			t.Errorf("stdout lacks %q:\n%s", want, log.stdout())
		}
	}
}

// D3 step 4: a refused token is one sentence and another try, and only the
// token that signed in is stored -- after the preview, never before.
func TestASignInRefusalOffersAnotherToken(t *testing.T) {
	dir := profileHome(t)
	answers := rehost(fixtureAnswers(t), "jira.example.com", "jira.acme.example.invalid")
	auth := "Bearer good"
	answers[[2]string{"jira.acme.example.invalid", "/rest/api/2/myself"}] = httpAnswer{Status: 200, ContentType: "application/json",
		Auth: auth, Body: `{"name":"person","displayName":"Person Example"}`}
	answers[[2]string{"jira.acme.example.invalid", "/rest/api/2/project"}] = httpAnswer{Status: 200, ContentType: "application/json",
		Auth: auth, Body: readFixture(t, "jira", "projects-dc.json")}
	srv := detectServer(t, answers)
	env, log := wizardEnv(t, srv, []string{"bad", "good"}, []string{"1", "jira.acme.example.invalid", "", "", "", "y"})
	log.at = func(prompt string) {
		if strings.HasPrefix(prompt, "Write these?") {
			vaultEmpty(t, env)
		}
	}
	if err := runSetup(env, Spec{}, flagLookup{}, nil); err != nil {
		t.Fatalf("%v\nstdout:\n%s", err, log.stdout())
	}
	out := log.stdout()
	if !strings.Contains(out, "✗ jira.acme.example.invalid did not accept that token") || !log.asked("Try another token?") {
		t.Errorf("stdout:\n%s\nprompts %q", out, log.prompts)
	}
	if !strings.Contains(out, "✓ Signed in as person (Person Example) · Jira: 3 projects") {
		t.Errorf("stdout:\n%s", out)
	}
	vaultHas(t, env, "jira-acme-example-invalid", "good", "", "https://jira.acme.example.invalid")
	_, w := readProfile(t, dir, "acme")
	if w.Sources[0].Contract != "jira-dc-11" {
		t.Errorf("contract %q", w.Sources[0].Contract)
	}
}

// The profile the wizard writes says nothing of the token: the summary is
// read from the document, and the credential is only ever in the vault.
func TestTheWizardsProfileHoldsNoToken(t *testing.T) {
	dir := profileHome(t)
	srv := detectServer(t, cloudSiteAnswers(t, basicAuth("person@example.invalid", "s3cr3t-value")))
	env, log := wizardEnv(t, srv, []string{"s3cr3t-value"},
		[]string{"1 2", "example.atlassian.net", "person@example.invalid", "", "", "y"})
	if err := runSetup(env, Spec{}, flagLookup{}, nil); err != nil {
		t.Fatalf("%v", err)
	}
	raw, _ := readProfile(t, dir, "example")
	cfg, _ := os.ReadFile(config.Path())
	for what, text := range map[string]string{"stdout": log.stdout(), "the profile": raw, "config.json": string(cfg)} {
		if strings.Contains(text, "s3cr3t-value") {
			t.Errorf("%s carries the token", what)
		}
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatal(err)
	}
}

// A sign-in that meets a web page -- a sign-in portal in front of the API, a
// VPN that went down between the probe and the token -- is not the token's
// fault: it is asked again with the same token, and one never checked is not
// stored.
func TestASignInThatMeetsAWebPageIsNotBlamedOnTheToken(t *testing.T) {
	dir := profileHome(t)
	answers := rehost(fixtureAnswers(t), "jira.example.com", "jira.acme.example.invalid")
	answers[[2]string{"jira.acme.example.invalid", "/rest/api/2/myself"}] = httpAnswer{Status: 200, ContentType: "text/html",
		Auth: "Bearer tok", Body: "<!DOCTYPE html><html><body>Sign in</body></html>"}
	srv := detectServer(t, answers)
	env, log := wizardEnv(t, srv, []string{"tok"}, []string{"1", "jira.acme.example.invalid", "", "n", "", "", "y"})
	if err := runSetup(env, Spec{}, flagLookup{}, nil); err != nil {
		t.Fatalf("%v\nstdout:\n%s", err, log.stdout())
	}
	if n := countPrompts(log, "Try again?"); n != 2 || log.asked("Try another token?") || countPrompts(log, "token (not echoed)") != 1 {
		t.Errorf("prompts %q", log.prompts)
	}
	out := log.stdout()
	if !strings.Contains(out, "✗ could not sign in to jira.acme.example.invalid") || !strings.Contains(out, "next: antler auth add acme-jira") {
		t.Errorf("stdout:\n%s", out)
	}
	vaultEmpty(t, env)
	readProfile(t, dir, "acme")
}

// A1: the answer must be one workspace. Two code hosts, or GitLab twice,
// are said and the question asked again; nothing is asked about either.
func TestTheProductQuestionIsAskedAgainUntilItIsOneWorkspace(t *testing.T) {
	profileHome(t)
	srv := detectServer(t, fixtureAnswers(t))
	env, log := wizardEnv(t, srv, []string{""}, []string{"3 4", "4 5", "3", "", "", "n"})
	if err := runSetup(env, Spec{}, flagLookup{}, nil); err != nil {
		t.Fatalf("%v\nstdout:\n%s", err, log.stdout())
	}
	out := log.stdout()
	for _, want := range []string{"a workspace has one code host", "a workspace has one GitLab", "nothing was written"} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout lacks %q:\n%s", want, out)
		}
	}
	if countPrompts(log, "numbers") != 3 {
		t.Errorf("prompts %q", log.prompts)
	}
}
