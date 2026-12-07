package cli

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	pkgclient "github.com/bppdddqqqq/antler/pkg/client"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// I1: a credential is never asked for, bound to, or sent to an example's
// placeholder host. The shipped examples name your-site.atlassian.net and
// *.example.com, each of which resolves to somebody's server, and antler's own
// next steps used to lead a person from `profile import` straight to typing a
// token for one.

// placeholderEnv is a terminal Env over one shipped example, imported as the
// person would, with every prompt failing the test when asked (wizardEnv with
// no answers) and every client aimed at a server that fails on any request.
func placeholderEnv(t *testing.T, example string) (*Env, *fakeHosts) {
	t.Helper()
	setupHome(t)
	mustAntler(t, "profile", "import", examplePath(example))
	srv := detectServer(t, map[[2]string]httpAnswer{})
	env, _ := wizardEnv(t, srv, nil, nil)
	return env, srv
}

func TestAuthAddRefusesAnExamplesPlaceholderBeforeAnyPrompt(t *testing.T) {
	for _, c := range []struct{ example, source, want string }{
		{"atlassian-cloud.json", "atlassian-confluence",
			"atlassian-confluence still points at the example's placeholder your-site.atlassian.net; " +
				"set your own address first: antler setup edit atlassian --confluence <your site>"},
		// The other source on the shared key is refused in its own name and
		// its own product's flag, where it answered as atlassian-confluence
		// and named --confluence (W2).
		{"atlassian-cloud.json", "atlassian-jira",
			"atlassian-jira still points at the example's placeholder your-site.atlassian.net; " +
				"set your own address first: antler setup edit atlassian --jira <your site>"},
		{"jira-confluence-dc.json", "datacenter-jira",
			"datacenter-jira still points at the example's placeholder jira.example.com; " +
				"set your own address first: antler setup edit datacenter --jira <your site>"},
		{"jira-confluence-dc.json", "bitbucket-dc-token",
			"datacenter-bitbucket still points at the example's placeholder bitbucket.example.com; " +
				"set your own address first: antler setup edit datacenter --bitbucket <your site>"},
	} {
		t.Run(c.example+" "+c.source, func(t *testing.T) {
			env, srv := placeholderEnv(t, c.example)
			err := runOn(env, authAddRegistration(), "add", c.source)
			if err == nil || err.Error() != c.want {
				t.Fatalf("err = %v\nwant %s", err, c.want)
			}
			if out := stdoutOf(env); out != "" {
				t.Errorf("printed before refusing:\n%s", out)
			}
			vaultEmpty(t, env)
			if n := len(srv.Seen()); n != 0 {
				t.Errorf("%d requests sent", n)
			}
		})
	}
}

// auth setup skips each such source with the same sentence and carries on
// with the rest: one source moved to a real address is still asked for.
func TestAuthSetupSkipsAnExamplesPlaceholderAndCarriesOn(t *testing.T) {
	env, srv := placeholderEnv(t, "jira-confluence-dc.json")
	if err := runOn(env, authSetupRegistration(), "setup"); err != nil {
		t.Fatalf("%v\n%s", err, stdoutOf(env))
	}
	out := stdoutOf(env)
	for _, want := range []string{
		"datacenter-bitbucket still points at the example's placeholder bitbucket.example.com; set your own address first: antler setup edit datacenter --bitbucket <your site>\n",
		"datacenter-confluence still points at the example's placeholder confluence.example.com; set your own address first: antler setup edit datacenter --confluence <your site>\n",
		"datacenter-jira still points at the example's placeholder jira.example.com; set your own address first: antler setup edit datacenter --jira <your site>\n",
		"0 stored, 0 kept, 3 skipped.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "issue a token") {
		t.Errorf("a token was offered for a placeholder:\n%s", out)
	}
	vaultEmpty(t, env)
	if n := len(srv.Seen()); n != 0 {
		t.Errorf("%d requests sent", n)
	}

	// The same machine once Jira has a real address: Jira is asked for, the
	// other two are still skipped.
	mustAntler(t, "setup", "edit", "datacenter", "--jira", "jira.acme.example.invalid", "--deployment", "dc", "--yes")
	env, _ = wizardEnv(t, srv, []string{"jira-tok"}, nil)
	if err := runOn(env, authSetupRegistration(), "setup"); err != nil {
		t.Fatalf("%v\n%s", err, stdoutOf(env))
	}
	if out := stdoutOf(env); !strings.Contains(out, "1 stored, 0 kept, 2 skipped.") {
		t.Errorf("stdout:\n%s", out)
	}
	vaultHas(t, env, "jira-dc-token", "jira-tok", "", "https://jira.acme.example.invalid")
}

// setup edit's next step for a source still on a placeholder is the edit
// that replaces it, never antler auth add -- for every such source, not only
// the first to name a shared key.
func TestSetupEditsNextStepForAPlaceholderIsTheAddress(t *testing.T) {
	for _, c := range []struct {
		example, workspace string
		want               []string
	}{
		{"atlassian-cloud.json", "atlassian", []string{
			"next: atlassian-confluence still points at the example's placeholder your-site.atlassian.net; set your own address first: antler setup edit atlassian --confluence <your site>\n",
			"next: atlassian-jira still points at the example's placeholder your-site.atlassian.net; set your own address first: antler setup edit atlassian --jira <your site>\n",
		}},
		{"jira-confluence-dc.json", "datacenter", []string{
			"next: datacenter-jira still points at the example's placeholder jira.example.com; set your own address first: antler setup edit datacenter --jira <your site>\n",
			"next: datacenter-bitbucket still points at the example's placeholder bitbucket.example.com; set your own address first: antler setup edit datacenter --bitbucket <your site>\n",
			"next: datacenter-confluence still points at the example's placeholder confluence.example.com; set your own address first: antler setup edit datacenter --confluence <your site>\n",
		}},
	} {
		t.Run(c.example, func(t *testing.T) {
			_, _, store := setupHome(t)
			mustAntler(t, "profile", "import", examplePath(c.example))
			out := mustAntler(t, "setup", "edit", c.workspace, "--project", "ABC", "--yes")
			for _, want := range c.want {
				if !strings.Contains(out, want) {
					t.Errorf("stdout lacks %q:\n%s", want, out)
				}
			}
			if strings.Contains(out, "antler auth add") {
				t.Errorf("a token step for a placeholder:\n%s", out)
			}
			if keys, _ := store.List(); len(keys) != 0 {
				t.Errorf("vault holds %v", keys)
			}
		})
	}
}

// auth setup on the Cloud example: one key for both sources, skipped once.
func TestAuthSetupSkipsTheCloudExamplesPlaceholder(t *testing.T) {
	env, srv := placeholderEnv(t, "atlassian-cloud.json")
	if err := runOn(env, authSetupRegistration(), "setup"); err != nil {
		t.Fatalf("%v\n%s", err, stdoutOf(env))
	}
	out := stdoutOf(env)
	for _, want := range []string{
		"still points at the example's placeholder your-site.atlassian.net; set your own address first: antler setup edit atlassian --",
		"0 stored, 0 kept, 1 skipped.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout lacks %q:\n%s", want, out)
		}
	}
	vaultEmpty(t, env)
	if n := len(srv.Seen()); n != 0 {
		t.Errorf("%d requests sent", n)
	}
}

// The menu's "Start from an example" with the Data Center example, each
// address typed from its hint: each is detected, anonymously, and none is
// asked a token -- no email, no token prompt at all -- and the workspace's
// next steps are the edits that replace them.
func TestStartingFromTheDataCenterExampleAsksNoTokenForItsPlaceholders(t *testing.T) {
	dir := profileHome(t)
	srv := detectServer(t, fixtureAnswers(t))
	env, log := wizardEnv(t, srv, nil, []string{"x", "jira-confluence-dc.json", "",
		"jira.example.com", "confluence.example.com", "bitbucket.example.com", "ABC", "PROJ/app", "", "y", "q"})
	env.examplesDirForTest = filepath.Join("..", "..", "examples", "profiles")
	if err := env.menu(context.Background()); err != nil {
		t.Fatalf("%v\n%s", err, log.stdout())
	}
	if log.asked("token") || log.asked("email") {
		t.Errorf("asked %q", log.prompts)
	}
	out := log.stdout()
	for _, h := range []string{"jira.example.com", "confluence.example.com", "bitbucket.example.com"} {
		if !strings.Contains(out, h+" is the example's placeholder, not your server, so no token is asked for it") {
			t.Errorf("no word on %s:\n%s", h, out)
		}
	}
	if !strings.Contains(out, "next: datacenter-bitbucket still points at the example's placeholder bitbucket.example.com; "+
		"set your own address first: antler setup edit datacenter --bitbucket <your site>") {
		t.Errorf("stdout:\n%s", out)
	}
	vaultEmpty(t, env)
	readProfile(t, dir, "datacenter")
	for _, r := range srv.Seen() {
		if r.Header.Get("Authorization") != "" || r.Header.Get("PRIVATE-TOKEN") != "" {
			t.Errorf("%s%s carried a credential", r.Host, r.URL.RequestURI())
		}
	}
}

// The wizard's token step: an address typed from the Data Center example's
// hint is detected (anonymously, as every address is) and then asked no
// token; the summary's next step is the edit that replaces it.
func TestTheWizardAsksNoTokenForAnExamplesPlaceholder(t *testing.T) {
	profileHome(t)
	srv := detectServer(t, fixtureAnswers(t))
	env, log := wizardEnv(t, srv, nil, []string{"1", "", "jira.example.com", "", "", "y"})
	if err := runSetup(env, Spec{}, flagLookup{}, nil); err != nil {
		t.Fatalf("%v\nstdout:\n%s", err, log.stdout())
	}
	if log.asked("token") || log.asked("email") {
		t.Errorf("asked %q", log.prompts)
	}
	out := log.stdout()
	for _, want := range []string{
		"jira.example.com is the example's placeholder, not your server, so no token is asked for it",
		"next: example-jira still points at the example's placeholder jira.example.com; set your own address first: antler setup edit example --jira <your site>",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout lacks %q:\n%s", want, out)
		}
	}
	vaultEmpty(t, env)
	for _, r := range srv.Seen() {
		if r.Header.Get("Authorization") != "" || r.URL.Path != "/rest/api/2/serverInfo" {
			t.Errorf("sent %s %s%s beyond the anonymous probe", r.Method, r.Host, r.URL.RequestURI())
		}
	}
}

// Every read builds its client through newClient, so that is where a
// credential is kept from a placeholder: refused before the store is read,
// naming the edit, even with a token bound there by an older antler.
func TestNoClientIsBuiltForAnExamplesPlaceholder(t *testing.T) {
	env, srv := placeholderEnv(t, "atlassian-cloud.json")
	if err := env.Store.Put("atlassian-cloud-token", transport.Credential{Token: "NOTAREALTOKEN", Account: "a@example.invalid",
		Kind: transport.KindBasic, Host: "https://your-site.atlassian.net"}); err != nil {
		t.Fatal(err)
	}
	src := env.Cfg.Catalog.Sources["atlassian-jira"]
	const want = "atlassian-jira still points at the example's placeholder your-site.atlassian.net; " +
		"set your own address first: antler setup edit atlassian --jira <your site>"
	if _, err := env.newClient(pkgclient.Target(src)); err == nil || err.Error() != want {
		t.Fatalf("env.newClient: %v\nwant %s", err, want)
	}
	// The free form, which whoami builds through, refuses too; it has no
	// catalog to name the workspace from.
	if _, err := newClient(pkgclient.Target(src), env.Store); err == nil ||
		!strings.Contains(err.Error(), "still points at the example's placeholder your-site.atlassian.net") {
		t.Fatalf("newClient: %v", err)
	}
	if n := len(srv.Seen()); n != 0 {
		t.Errorf("%d requests sent", n)
	}
}

// The site a Cloud token is for is named before it is typed: the page the
// header names is the account's, at id.atlassian.com, and says nothing of
// where the token will go.
func TestTheCloudTokenHeaderNamesTheSite(t *testing.T) {
	env, out := setupEnv(t, []string{"tok"}, []string{"you@example.invalid"})
	cloudOnly(env, "example-cloud")
	if err := runAuthAdd(env, Spec{}, flagsFor(t, nil), []string{"example-cloud"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "example-cloud (jira)\n  for example.atlassian.net; issue a token at https://id.atlassian.com/") {
		t.Errorf("stdout:\n%s", out)
	}
}
