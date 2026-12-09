package cli

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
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
		[]string{"1 2", "", "https://example.atlassian.net/browse/KEY-1", "person@example.invalid", "1", "", "y"})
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
				[]string{"1 2", "", "example.atlassian.net", "person@example.invalid", "", "", "y"})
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
		[]string{"1 2", "", "example.atlassian.net", "person@example.invalid", "", "", "y"})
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
		[]string{"1 2", "", "example.atlassian.net", "person@example.invalid", "", "", "n"})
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
	env, log := wizardEnv(t, srv, []string{""}, []string{"3", "", "", "example", "acme", "y"})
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
	env, log := wizardEnv(t, srv, []string{"ghtok"}, []string{"3", "", "1", "", "y"})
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
	env, log := wizardEnv(t, srv, []string{"bad", "good"}, []string{"1", "", "jira.acme.example.invalid", "", "", "", "y"})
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
		[]string{"1 2", "", "example.atlassian.net", "person@example.invalid", "", "", "y"})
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
	env, log := wizardEnv(t, srv, []string{"tok"}, []string{"1", "", "jira.acme.example.invalid", "", "n", "", "", "y"})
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
	env, log := wizardEnv(t, srv, []string{""}, []string{"3 4", "4 5", "3", "", "", "", "n"})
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

// C1: Enter at both questions is no workspace at all. It is said, and both
// are asked again; Ctrl-D then stops the wizard.
func TestNothingChosenIsAskedAgain(t *testing.T) {
	profileHome(t)
	env, log := wizardEnv(t, nil, nil, []string{"", "", "<EOF>"})
	err := runSetup(env, Spec{}, flagLookup{}, nil)
	if !errors.Is(err, io.EOF) {
		t.Fatalf("err = %v, want the stop\nstdout:\n%s", err, log.stdout())
	}
	out := log.stdout()
	if !strings.Contains(out, "choose at least one of Jira, Confluence, GitHub, GitLab, Bitbucket or Jenkins") {
		t.Errorf("stdout:\n%s", out)
	}
	if n := strings.Count(out, setupProductsQuestion); n != 2 {
		t.Errorf("the product question was asked %d times, want 2\n%s", n, out)
	}
	if n := countPrompts(log, "number (Enter for neither)"); n != 1 {
		t.Errorf("the builds question was asked %d times, want 1: %q", n, log.prompts)
	}
}

// C1: GitHub Actions runs only beside GitHub, so without it the choice is
// never offered and there is no wrong pair to refuse.
func TestActionsIsOfferedOnlyWithGitHub(t *testing.T) {
	profileHome(t)
	env, log := wizardEnv(t, nil, nil, []string{"1", "<EOF>"})
	err := runSetup(env, Spec{}, flagLookup{}, nil)
	if !errors.Is(err, io.EOF) {
		t.Fatalf("err = %v, want the stop\nstdout:\n%s", err, log.stdout())
	}
	out := log.stdout()
	// Only the builds question's own options are graded: the first
	// question's note names GitHub Actions for everyone.
	_, builds, _ := strings.Cut(out, "What runs your builds?")
	if !strings.HasPrefix(builds, "\n  1) Jenkins\n") || strings.Contains(builds, "GitHub Actions") {
		t.Errorf("stdout:\n%s", out)
	}
}

// A stranger who came for Jenkins finds it on no line of the first question,
// so the question says where it is, and what to answer when it is all they
// use, before they decide it is not supported.
func TestTheFirstQuestionSaysBuildsAreAskedNext(t *testing.T) {
	profileHome(t)
	env, log := wizardEnv(t, nil, nil, []string{"<EOF>"})
	if err := runSetup(env, Spec{}, flagLookup{}, nil); !errors.Is(err, io.EOF) {
		t.Fatalf("err = %v, want the stop\nstdout:\n%s", err, log.stdout())
	}
	want := "  6) Bitbucket (your company's own server)\n" +
		"Jenkins or GitHub Actions? The next question asks what runs your builds; for Jenkins alone, press Enter here.\n"
	if !strings.Contains(log.stdout(), want) {
		t.Errorf("stdout lacks %q:\n%s", want, log.stdout())
	}
}

// jenkinsHost is the measured Jenkins moved off example.com, whose names are
// an example's placeholders that no token is asked for (I1).
const jenkinsHost = "jenkins.acme.example.invalid"

// jenkinsRoot is the request jenkinsv2 lists a server's root with.
var jenkinsRoot = "/api/json?" + url.Values{"tree": {"jobs[name,_class,color,disabled,buildable,url," +
	"property[branch[_class]],lastBuild[number,result,building,timestamp,duration]]"}}.Encode()

// jenkinsRootListing holds a folder, an organisation folder (which counts as
// one) and a job (which does not), two of them named with what a person's
// folder names hold: a space and letters outside ASCII.
const jenkinsRootListing = `{"jobs":[{"_class":"com.cloudbees.hudson.plugins.folder.Folder","name":"Team Alpha"},` +
	`{"_class":"jenkins.branch.OrganizationFolder","name":"týmová"},` +
	`{"_class":"org.jenkinsci.plugins.workflow.job.WorkflowJob","name":"loose-job"}]}`

// jenkinsAnswers is jenkinsHost: the measured anonymous whoAmI, the sign-in
// as u-123 (Jenkins' documented /me shape, unmeasured), and root as the
// signed-in answer to the root listing.
func jenkinsAnswers(t *testing.T, root httpAnswer) map[[2]string]httpAnswer {
	t.Helper()
	answers := rehost(fixtureAnswers(t), "jenkins.example.com", jenkinsHost)
	auth := basicAuth("u-123", "jtok")
	answers[[2]string{jenkinsHost, "/me/api/json"}] = httpAnswer{Status: 200, ContentType: "application/json", Auth: auth,
		Body: `{"id":"u-123","fullName":"Pat Sample"}`}
	root.Auth = auth
	answers[[2]string{jenkinsHost, jenkinsRoot}] = root
	return answers
}

func jenkinsListing(body string) httpAnswer {
	return httpAnswer{Status: 200, ContentType: "application/json", Body: body}
}

// C1, C2: Jenkins on its own is a workspace, as Confluence alone is. Its
// address is detected anonymously, its user id and token signed in with, and
// the root's folders -- an organisation folder among them, a job not --
// offered by number and written exactly as Jenkins names them (Review Focus 1).
func TestTheWizardConnectsJenkinsAlone(t *testing.T) {
	dir := profileHome(t)
	srv := detectServer(t, jenkinsAnswers(t, jenkinsListing(jenkinsRootListing)))
	env, log := wizardEnv(t, srv, []string{"jtok"}, []string{"", "1", jenkinsHost, "u-123", "1,2", "", "y"})
	if err := runSetup(env, Spec{}, flagLookup{}, nil); err != nil {
		t.Fatalf("%v\nstdout:\n%s", err, log.stdout())
	}
	raw, w := readProfile(t, dir, "acme")
	if len(w.Sources) != 1 || w.Sources[0].Name != "acme-jenkins" || w.Sources[0].Contract != "jenkins-2" ||
		w.Roles[config.RoleCI] != "acme-jenkins" {
		t.Errorf("profile:\n%s", raw)
	}
	if want := []string{"Team Alpha", "týmová"}; !reflect.DeepEqual(w.JenkinsFolders, want) || !strings.Contains(raw, `"týmová"`) {
		t.Errorf("folders %q, want %q:\n%s", w.JenkinsFolders, want, raw)
	}
	vaultHas(t, env, "jenkins-acme-example-invalid", "jtok", "u-123", "https://"+jenkinsHost)
	out := log.stdout()
	for _, want := range []string{"✓ Signed in as u-123 (Pat Sample) · Jenkins: 2 folders", "  1) Team Alpha\n  2) týmová\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "loose-job") {
		t.Errorf("a job was offered as a folder:\n%s", out)
	}
	if !strings.HasSuffix(out, "Try: antler ci jobs\n") {
		t.Errorf("stdout does not end with the first read:\n%s", out)
	}
}

// Review Focus 1: a typed answer is split on commas only, so a folder name
// with a space in it stays one name.
func TestTypedFolderNamesSplitOnCommasOnly(t *testing.T) {
	dir := profileHome(t)
	srv := detectServer(t, jenkinsAnswers(t, jenkinsListing(jenkinsRootListing)))
	env, log := wizardEnv(t, srv, []string{"jtok"}, []string{"", "1", jenkinsHost, "u-123", "Team Alpha, beta", "", "y"})
	if err := runSetup(env, Spec{}, flagLookup{}, nil); err != nil {
		t.Fatalf("%v\nstdout:\n%s", err, log.stdout())
	}
	raw, w := readProfile(t, dir, "acme")
	if want := []string{"Team Alpha", "beta"}; !reflect.DeepEqual(w.JenkinsFolders, want) {
		t.Errorf("folders %q, want %q:\n%s", w.JenkinsFolders, want, raw)
	}
}

// Review Focus 4: a token that signs in but may not list the root is still a
// token that signed in. The folders are typed instead, after one sentence
// saying why.
func TestAFolderListingThatFailsFallsBackToTypedNames(t *testing.T) {
	dir := profileHome(t)
	srv := detectServer(t, jenkinsAnswers(t, httpAnswer{Status: 403, ContentType: "text/html;charset=utf-8",
		Body: "<!DOCTYPE html><html><body>Access Denied</body></html>"}))
	env, log := wizardEnv(t, srv, []string{"jtok"}, []string{"", "1", jenkinsHost, "u-123", "team", "", "y"})
	if err := runSetup(env, Spec{}, flagLookup{}, nil); err != nil {
		t.Fatalf("%v\nstdout:\n%s", err, log.stdout())
	}
	out := log.stdout()
	if !strings.Contains(out, "✓ Signed in as u-123 (Pat Sample)\n") || !strings.Contains(out, "could not list Jenkins' folders (") {
		t.Errorf("stdout:\n%s", out)
	}
	if !log.asked("Which Jenkins folders should antler list? (names, separated by commas; Enter to skip)") {
		t.Errorf("prompts %q", log.prompts)
	}
	raw, w := readProfile(t, dir, "acme")
	if want := []string{"team"}; !reflect.DeepEqual(w.JenkinsFolders, want) {
		t.Errorf("folders %q, want %q:\n%s", w.JenkinsFolders, want, raw)
	}
	vaultHas(t, env, "jenkins-acme-example-invalid", "jtok", "u-123", "https://"+jenkinsHost)
}

// C2.4: a root with no folder has none to offer. Nothing is asked, nothing is
// written, and the way to list its jobs is named.
func TestAJenkinsWithNoFoldersSaysHowToList(t *testing.T) {
	dir := profileHome(t)
	srv := detectServer(t, jenkinsAnswers(t, jenkinsListing(
		`{"jobs":[{"_class":"org.jenkinsci.plugins.workflow.job.WorkflowJob","name":"loose-job"}]}`)))
	env, log := wizardEnv(t, srv, []string{"jtok"}, []string{"", "1", jenkinsHost, "u-123", "", "y"})
	if err := runSetup(env, Spec{}, flagLookup{}, nil); err != nil {
		t.Fatalf("%v\nstdout:\n%s", err, log.stdout())
	}
	if log.asked("Jenkins folders") {
		t.Errorf("asked for folders: %q", log.prompts)
	}
	out := log.stdout()
	if !strings.Contains(out, "  Jenkins at "+jenkinsHost+" has no folders at its root, so none is set; list its jobs with antler ci jobs --all\n") {
		t.Errorf("stdout:\n%s", out)
	}
	if !strings.HasSuffix(out, "Try: antler ci jobs --all\n") {
		t.Errorf("stdout does not end with the first read:\n%s", out)
	}
	raw, w := readProfile(t, dir, "acme")
	if w.JenkinsFolders != nil || strings.Contains(raw, `"jenkins": {`) {
		t.Errorf("profile:\n%s", raw)
	}
}

// githubAnswers is api.github.com: the measured anonymous probe, and the
// sign-in and repository listing octo-example's token reads.
func githubAnswers(t *testing.T) map[[2]string]httpAnswer {
	t.Helper()
	answers := fixtureAnswers(t)
	auth := "Bearer ghtok"
	answers[[2]string{"api.github.com", "/user"}] = httpAnswer{Status: 200, ContentType: "application/json", Auth: auth,
		Body: `{"login":"octo-example","name":"Octo Example"}`}
	answers[[2]string{"api.github.com", "/user/repos?affiliation=owner&per_page=30"}] = httpAnswer{Status: 200,
		ContentType: "application/json", Auth: auth,
		Body: `[{"name":"tool","full_name":"octo-example/tool"},{"name":"site","full_name":"octo-example/site"}]`}
	return answers
}

// workflowsOfTool is the request githubv3 lists octo-example/tool's
// workflows with.
const workflowsOfTool = "/repos/octo-example/tool/actions/workflows?per_page=100"

// runsOfTool is the request it reads their newest runs with, after them.
const runsOfTool = "/repos/octo-example/tool/actions/runs?per_page=100"

// actionsTokenLine is C4's line under the GitHub token's header.
const actionsTokenLine = "  GitHub Actions reads with this token too: give it Actions (read), Contents (read), Pull requests (read) " +
	"and Metadata (read) on the repositories antler covers; Actions (write) only for re-run, dispatch and cancel\n"

// C3, C4: Actions asks no address and no token of its own. What GitHub's
// token needs for it is said before the token is asked for, and the token,
// still only in memory, reads the first repository's workflows as a check.
func TestTheWizardConnectsGitHubWithActions(t *testing.T) {
	dir := profileHome(t)
	answers := githubAnswers(t)
	answers[[2]string{"api.github.com", workflowsOfTool}] = httpAnswer{Status: 200, ContentType: "application/json",
		Auth: "Bearer ghtok", Body: `{"total_count":2,"workflows":[` +
			`{"id":1,"name":"Go","path":".github/workflows/go.yml","state":"active"},` +
			`{"id":2,"name":"Release","path":".github/workflows/release.yml","state":"active"}]}`}
	// Jobs reads the repository's newest runs for each workflow's last one.
	answers[[2]string{"api.github.com", runsOfTool}] = httpAnswer{Status: 200, ContentType: "application/json",
		Auth: "Bearer ghtok", Body: `{"total_count":0,"workflow_runs":[]}`}
	env, log := wizardEnv(t, detectServer(t, answers), []string{"ghtok"}, []string{"3", "2", "1", "", "y"})
	log.at = func(prompt string) {
		if strings.Contains(prompt, "token (not echoed)") && !strings.Contains(log.stdout(), actionsTokenLine) {
			t.Errorf("the token was asked for before what it needs for GitHub Actions was said:\n%s", log.stdout())
		}
	}
	if err := runSetup(env, Spec{}, flagLookup{}, nil); err != nil {
		t.Fatalf("%v\nstdout:\n%s", err, log.stdout())
	}
	out := log.stdout()
	for _, want := range []string{"  2) GitHub Actions (experimental)\n", actionsTokenLine,
		"✓ GitHub Actions: 2 workflows in octo-example/tool\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "GitHub Actions reads with the GitHub token") {
		t.Errorf("the preview repeats what the check already showed:\n%s", out)
	}
	raw, w := readProfile(t, dir, "github")
	if i := sourceIndex(w, setup.Actions); i < 0 || w.Sources[i].Name != "github-actions" ||
		w.Sources[i].CredentialKey != "api-github-com" || w.Roles[config.RoleCI] != "github-actions" {
		t.Errorf("profile:\n%s", raw)
	}
	vaultHas(t, env, "api-github-com", "ghtok", "", "https://api.github.com")
}

// C3: the check warns and never blocks. The token is GitHub's, already
// signed in with, and can be widened later without running setup again.
func TestAnActionsCheckThatFailsStillConnects(t *testing.T) {
	dir := profileHome(t)
	answers := githubAnswers(t)
	answers[[2]string{"api.github.com", workflowsOfTool}] = httpAnswer{Status: 404, ContentType: "application/json",
		Auth: "Bearer ghtok", Body: `{"message":"Not Found","documentation_url":"https://docs.github.com/rest","status":"404"}`}
	env, log := wizardEnv(t, detectServer(t, answers), []string{"ghtok"}, []string{"3", "2", "1", "", "y"})
	if err := runSetup(env, Spec{}, flagLookup{}, nil); err != nil {
		t.Fatalf("%v\nstdout:\n%s", err, log.stdout())
	}
	out := log.stdout()
	for _, want := range []string{"! GitHub Actions could not read octo-example/tool's workflows: ",
		"The GitHub token needs Actions: read and Contents: read (https://github.com/settings/tokens); GitHub Actions is connected anyway.\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, ".. The GitHub token") {
		t.Errorf("the server's full stop was kept before the sentence's own:\n%s", out)
	}
	raw, w := readProfile(t, dir, "github")
	if sourceIndex(w, setup.Actions) < 0 || w.Roles[config.RoleCI] != "github-actions" {
		t.Errorf("profile:\n%s", raw)
	}
}

// Review Focus 3: a second GitHub workspace finds GitHub's token already in
// the vault. Setup never reads a stored token to check it, so no token is
// asked, nothing is sent to Actions, and the preview says what the token
// needs instead.
func TestActionsOnAStoredGitHubTokenSendsNoCheck(t *testing.T) {
	dir := profileHome(t)
	srv := detectServer(t, fixtureAnswers(t))
	env, log := wizardEnv(t, srv, nil, []string{"3", "2", "octo-example/tool", "", "y"})
	if err := env.Store.Put("api-github-com", transport.Credential{Token: "NOTAREALTOKEN", Kind: transport.KindBearer,
		Host: "https://api.github.com"}); err != nil {
		t.Fatal(err)
	}
	if err := runSetup(env, Spec{}, flagLookup{}, nil); err != nil {
		t.Fatalf("%v\nstdout:\n%s", err, log.stdout())
	}
	for _, r := range srv.Seen() {
		if strings.Contains(r.URL.Path, "/actions/") || r.Header.Get("Authorization") != "" {
			t.Errorf("sent %s %s%s", r.Method, r.Host, r.URL.RequestURI())
		}
	}
	out := log.stdout()
	if !strings.Contains(out, `GitHub Actions reads with the GitHub token (credential "api-github-com")`) ||
		strings.Contains(out, "GitHub Actions reads with this token too") || strings.Contains(out, "✓ GitHub Actions") {
		t.Errorf("stdout:\n%s", out)
	}
	raw, w := readProfile(t, dir, "github")
	if sourceIndex(w, setup.Actions) < 0 {
		t.Errorf("profile:\n%s", raw)
	}
}

// askFolders as the menu's Edit will ask it, with the folders a workspace
// has: Enter keeps them as they are, - clears them, and an answer that is no
// folder -- a number past the list, a path -- is said and asked again.
func TestAskFoldersKeepsClearsAndRefuses(t *testing.T) {
	profileHome(t)
	listed := []string{"Team Alpha", "týmová"}
	for _, c := range []struct {
		name  string
		def   []string
		lines []string
		want  []string
		said  string
	}{
		{"Enter keeps", []string{"a, b", "c"}, []string{""}, []string{"a, b", "c"}, ""},
		{"- clears", []string{"a"}, []string{"-"}, []string{}, ""},
		{"- with nothing to clear", nil, []string{"-"}, nil, ""},
		{"a number past the list", nil, []string{"3", "2"}, []string{"týmová"}, "3 is not one of the numbers listed"},
		{"a path", nil, []string{"team/repo", "team"}, []string{"team"}, `"team/repo" is not a top-level Jenkins folder`},
	} {
		t.Run(c.name, func(t *testing.T) {
			env, log := wizardEnv(t, nil, nil, c.lines)
			got, err := env.askFolders(listed, c.def, "")
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("got %#v, want %#v", got, c.want)
			}
			if c.said != "" && !strings.Contains(log.stdout(), c.said) {
				t.Errorf("stdout lacks %q:\n%s", c.said, log.stdout())
			}
		})
	}
}

// An address whose whoAmI answers something that decides nothing (the Jenkins
// project's own server answers a static {}) is not confirmed as Jenkins: the
// wizard says so and asks, and a yes connects it on Jenkins' one contract.
func TestAnUndecidedJenkinsIsConnectedOnlyOnAYes(t *testing.T) {
	dir := profileHome(t)
	answers := rehost(fixtureAnswers(t), "ci.jenkins.io", jenkinsHost)
	auth := basicAuth("u-123", "jtok")
	answers[[2]string{jenkinsHost, "/me/api/json"}] = httpAnswer{Status: 200, ContentType: "application/json", Auth: auth,
		Body: `{"id":"u-123","fullName":"Pat Sample"}`}
	root := jenkinsListing(jenkinsRootListing)
	root.Auth = auth
	answers[[2]string{jenkinsHost, jenkinsRoot}] = root
	srv := detectServer(t, answers)
	env, log := wizardEnv(t, srv, []string{"jtok"}, []string{"", "1", jenkinsHost, "y", "u-123", "1", "", "y"})
	if err := runSetup(env, Spec{}, flagLookup{}, nil); err != nil {
		t.Fatalf("%v\nstdout:\n%s", err, log.stdout())
	}
	out := log.stdout()
	if !strings.Contains(out, "Could not confirm Jenkins answers at "+jenkinsHost) {
		t.Errorf("stdout lacks the doubt:\n%s", out)
	}
	if countPrompts(log, "Connect anyway?") != 1 {
		t.Errorf("prompts = %q", log.prompts)
	}
	raw, w := readProfile(t, dir, "acme")
	if i := sourceIndex(w, setup.Jenkins); i < 0 || w.Sources[i].Contract != "jenkins-2" || w.Sources[i].Host != jenkinsHost {
		t.Errorf("profile:\n%s", raw)
	}
}
