package cli

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/internal/setup"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// Two workspaces a menu test starts from: acme on its own Jira, other on
// github.com. Neither was made by setup, and neither needs to have been.
const (
	acmeWorkspace = `{
  "schema": "3.7",
  "name": "acme",
  "sources": {
    "acme-jira": {"kind": "jira", "host": "jira.example.com", "credentialKey": "jira-example-com", "contract": "jira-dc-11"}
  },
  "organisations": {"acme": {"roles": {"issues": "acme-jira"}}}
}
`
	otherWorkspace = `{
  "schema": "3.7",
  "name": "other",
  "sources": {
    "other-github": {"kind": "github", "host": "api.github.com", "credentialKey": "api-github-com", "contract": "github-saas-v3", "public": true}
  },
  "organisations": {"other": {"roles": {"issues": "other-github", "code": "other-github"}}}
}
`
)

// installWorkspaces writes each profile into dir and, when def is set, a
// config.json naming it the default. Called before wizardEnv, which reads
// the configuration as it then stands.
func installWorkspaces(t *testing.T, dir, def string, profiles map[string]string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, body := range profiles {
		if err := os.WriteFile(filepath.Join(dir, name+".json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if def != "" {
		if err := os.WriteFile(config.Path(), []byte(`{"defaultOrganisation": "`+def+`"}`+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func storeToken(t *testing.T, env *Env, key, host string) {
	t.Helper()
	if err := env.Store.Put(key, transport.Credential{Token: "NOTAREALTOKEN", Kind: transport.KindBearer, Host: transport.Origin(host)}); err != nil {
		t.Fatal(err)
	}
}

// D8 as ruled: the menu shows state before asking anything, and asks no
// server for it -- a VPN that is down cannot stall the first screen.
func TestTheMenuListsWorkspacesWithoutAskingAServer(t *testing.T) {
	dir := profileHome(t)
	installWorkspaces(t, dir, "acme", map[string]string{"acme": acmeWorkspace, "other": otherWorkspace})
	srv := detectServer(t, map[[2]string]httpAnswer{})
	env, log := wizardEnv(t, srv, nil, []string{"q"})
	storeToken(t, env, "jira-example-com", "jira.example.com")
	if err := runSetup(env, Spec{}, flagLookup{}, nil); err != nil {
		t.Fatalf("%v\n%s", err, log.stdout())
	}
	out := log.stdout()
	var acme, other string
	for _, l := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(l, "  acme "):
			acme = l
		case strings.HasPrefix(l, "  other "):
			other = l
		}
	}
	if !strings.Contains(acme, "(default)") || !strings.Contains(acme, "Jira") ||
		!strings.Contains(acme, "own server") || !strings.Contains(acme, "token stored") {
		t.Errorf("acme's row: %q\n%s", acme, out)
	}
	if strings.Contains(other, "(default)") || !strings.Contains(other, "GitHub") ||
		!strings.Contains(other, "github.com") || !strings.Contains(other, "no token") {
		t.Errorf("other's row: %q\n%s", other, out)
	}
	for _, want := range []string{"a) Add a workspace", "x) Start from an example", "i) Import a profile file",
		"e) Edit", "d) Delete", "f) Make default", "t) Test sign-in", "q) Quit"} {
		if !strings.Contains(out, want) {
			t.Errorf("the menu lacks %q:\n%s", want, out)
		}
	}
	if n := len(srv.Seen()); n != 0 {
		t.Errorf("the menu sent %d requests before anything was chosen", n)
	}
}

// A4: an example is read into the model and its values offered as the
// answers; nothing is written before the one preview's yes.
func TestStartFromAnExampleWritesOnceAfterThePreview(t *testing.T) {
	dir := profileHome(t)
	srv := detectServer(t, fixtureAnswers(t))
	env, log := wizardEnv(t, srv, []string{""}, []string{"x", "2", "", "owner/repo", "", "y", "q"})
	env.examplesDirForTest = filepath.Join("..", "..", "examples", "profiles")
	log.at = func(prompt string) {
		if strings.HasPrefix(prompt, "Write these?") {
			if entries, _ := os.ReadDir(dir); len(entries) != 0 {
				t.Errorf("%d files existed before the preview's yes", len(entries))
			}
		}
	}
	if err := env.menu(context.Background()); err != nil {
		t.Fatalf("%v\n%s", err, log.stdout())
	}
	raw, w := readProfile(t, dir, "github")
	if got := w.Repos["github"]; len(got) != 1 || got[0] != "owner/repo" {
		t.Errorf("repos %v:\n%s", got, raw)
	}
	if strings.Contains(raw, "your-account") || strings.Contains(raw, "an example to start from") {
		t.Errorf("a placeholder survived:\n%s", raw)
	}
	if !log.asked("Which repositories should antler cover?") || !strings.Contains(log.stdout(), "github.json") {
		t.Errorf("prompts %q\n%s", log.prompts, log.stdout())
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("%d profiles written, want 1", len(entries))
	}
}

// M3, A2: gitlab.com is a product choice, not an address to type, from an
// example as from the first question.
func TestStartingFromTheGitLabExampleAsksNoAddress(t *testing.T) {
	dir := profileHome(t)
	srv := detectServer(t, fixtureAnswers(t))
	env, log := wizardEnv(t, srv, []string{""}, []string{"x", "gitlab-com.json", "", "grp/proj", "", "y", "q"})
	env.examplesDirForTest = filepath.Join("..", "..", "examples", "profiles")
	if err := env.menu(context.Background()); err != nil {
		t.Fatalf("%v\n%s", err, log.stdout())
	}
	if log.asked("address") {
		t.Errorf("asked for gitlab.com's address: %q", log.prompts)
	}
	raw, w := readProfile(t, dir, "gitlab")
	if len(w.Sources) != 1 || w.Sources[0].Host != "gitlab.com" || w.Repos["gitlab"][0] != "grp/proj" {
		t.Errorf("profile:\n%s", raw)
	}
}

// Review Focus 4 from the menu: a profile setup cannot read back is refused
// with the reason and where to look, the menu carries on, and the file is
// left byte for byte.
func TestEditRefusesAProfileItCannotReadBack(t *testing.T) {
	dir := profileHome(t)
	const two = `{"schema": "3.7", "name": "two",
  "sources": {"two-jira": {"kind": "jira", "host": "jira.example.com", "credentialKey": "jira-example-com"}},
  "organisations": {"two": {"roles": {"issues": "two-jira"}}, "twin": {"roles": {"issues": "two-jira"}}}}
`
	installWorkspaces(t, dir, "", map[string]string{"two": two})
	env, log := wizardEnv(t, nil, nil, []string{"e", "1", "q"})
	if err := env.menu(context.Background()); err != nil {
		t.Fatalf("%v\n%s", err, log.stdout())
	}
	out := log.stdout()
	if !strings.Contains(out, "cannot be edited here") || !strings.Contains(out, "antler profile show") {
		t.Errorf("stdout:\n%s", out)
	}
	if !strings.Contains(out, "2 organisations") {
		t.Errorf("the reason is not said:\n%s", out)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "two.json")); string(got) != two {
		t.Error("the profile changed")
	}
}

// The anti-goal: deleting a workspace never deletes a credential as a
// by-product. The token is its own question, offered only for a key no
// remaining source uses.
func TestDeleteAsksSeparatelyAboutTheToken(t *testing.T) {
	for _, c := range []struct {
		answer string
		kept   bool
	}{{"n", true}, {"y", false}} {
		t.Run("token "+c.answer, func(t *testing.T) {
			dir := profileHome(t)
			installWorkspaces(t, dir, "", map[string]string{"acme": acmeWorkspace, "other": otherWorkspace})
			env, log := wizardEnv(t, nil, nil, []string{"d", "acme", "y", c.answer, "q"})
			storeToken(t, env, "jira-example-com", "jira.example.com")
			if err := env.menu(context.Background()); err != nil {
				t.Fatalf("%v\n%s", err, log.stdout())
			}
			if _, err := os.Stat(filepath.Join(dir, "acme.json")); err == nil {
				t.Errorf("acme.json is still there\n%s", log.stdout())
			}
			if !log.asked("Also remove its token from the vault? (jira-example-com)") {
				t.Errorf("prompts %q", log.prompts)
			}
			v, _ := env.vault()
			if _, held := vaultHolds(v, "jira-example-com"); held != c.kept {
				t.Errorf("the vault holds the key: %v, want %v\n%s", held, c.kept, log.stdout())
			}
			if got, _ := os.ReadFile(filepath.Join(dir, "other.json")); string(got) != otherWorkspace {
				t.Error("other.json changed")
			}
		})
	}
}

// Deleting the default asks what replaces it -- the anti-goal forbids
// choosing for the person -- and says it in the summary before the yes.
func TestDeletingTheDefaultAsksForItsSuccessor(t *testing.T) {
	dir := profileHome(t)
	installWorkspaces(t, dir, "acme", map[string]string{"acme": acmeWorkspace, "other": otherWorkspace})
	env, log := wizardEnv(t, nil, nil, []string{"d", "acme", "other", "y", "q"})
	if err := env.menu(context.Background()); err != nil {
		t.Fatalf("%v\n%s", err, log.stdout())
	}
	cfg, err := config.Load(config.Path())
	if err != nil || cfg.DefaultOrganisation != "other" {
		t.Fatalf("defaultOrganisation = %q (%v)\n%s", cfg.DefaultOrganisation, err, log.stdout())
	}
	out := log.stdout()
	i, j := strings.Index(out, `defaultOrganisation = "other"`), strings.Index(out, "removed ")
	if i < 0 || j < 0 || i > j {
		t.Errorf("the new default was not in the summary before the removal:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(dir, "acme.json")); err == nil {
		t.Error("acme.json is still there")
	}
	// No token was held, so none is offered.
	if log.asked("Also remove") {
		t.Errorf("prompts %q", log.prompts)
	}
}

// D8's Edit through the menu: one change, shown, written on its yes -- and
// a rename asked for is A14's sentence, not an edit.
func TestTheMenuEditsOneThingAndSaysARenameIsNot(t *testing.T) {
	dir := profileHome(t)
	installWorkspaces(t, dir, "", map[string]string{"acme": acmeWorkspace})
	env, log := wizardEnv(t, nil, nil, []string{"e", "acme", "rename", "e", "1", "4", "abc", "y", "q"})
	if err := env.menu(context.Background()); err != nil {
		t.Fatalf("%v\n%s", err, log.stdout())
	}
	out := log.stdout()
	if !strings.Contains(out, "Renaming is a new workspace and a delete") {
		t.Errorf("stdout:\n%s", out)
	}
	if !strings.Contains(out, "replaces profile \"acme\"") || !strings.Contains(out, `defaults {"jira":{"project":"ABC"}}`) {
		t.Errorf("the summary does not show the change:\n%s", out)
	}
	raw, w := readProfile(t, dir, "acme")
	if w.JiraProject != "ABC" || w.Sources[0].CredentialKey != "jira-example-com" {
		t.Errorf("profile:\n%s", raw)
	}
}

// M2: in Edit, Enter at the address question keeps the address the
// workspace has -- asked nothing, written nothing -- and says so; an example's
// placeholder is never kept that way, and three Enters there leave the address
// as it was, said as unchanged rather than as a product left out.
func TestEditingAnAddressKeepsItOnEnter(t *testing.T) {
	const own = `{"schema": "3.7", "name": "acme",
  "sources": {"acme-jira": {"kind": "jira", "host": "jira.acme.example.invalid", "credentialKey": "jira-acme-example-invalid", "contract": "jira-dc-11"}},
  "organisations": {"acme": {"roles": {"issues": "acme-jira"}}}}
`
	for _, c := range []struct {
		name, profile string
		lines         []string
		want, never   string
		offered       bool // whether the current host is Enter's answer
	}{
		{"its own address", own, []string{"e", "acme", "1", "", "q"},
			"Jira's address is unchanged (jira.acme.example.invalid).", "left out", true},
		{"an example's placeholder", acmeWorkspace, []string{"e", "acme", "1", "", "", "", "q"},
			"Jira's address is unchanged.", "left out", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := profileHome(t)
			installWorkspaces(t, dir, "", map[string]string{"acme": c.profile})
			srv := detectServer(t, map[[2]string]httpAnswer{})
			env, log := wizardEnv(t, srv, nil, c.lines)
			if err := env.menu(context.Background()); err != nil {
				t.Fatalf("%v\n%s", err, log.stdout())
			}
			out := log.stdout()
			if !strings.Contains(out, c.want) || strings.Contains(out, c.never) {
				t.Errorf("stdout:\n%s", out)
			}
			for _, p := range log.prompts {
				if strings.HasPrefix(p, "Your Jira address") && strings.Contains(p, "[") != c.offered {
					t.Errorf("prompt %q: the current host offered as Enter's answer = %v, want %v", p, !c.offered, c.offered)
				}
			}
			if got, _ := os.ReadFile(filepath.Join(dir, "acme.json")); string(got) != c.profile {
				t.Error("the profile changed")
			}
			if n := len(srv.Seen()); n != 0 {
				t.Errorf("%d requests sent", n)
			}
		})
	}
}

// M6, the anti-goal: the import's preview names the file it will write,
// before the yes, as every other preview does.
func TestTheMenusImportNamesTheFileItWillWrite(t *testing.T) {
	dir := profileHome(t)
	example, err := filepath.Abs(filepath.Join("..", "..", "examples", "profiles", "github.json"))
	if err != nil {
		t.Fatal(err)
	}
	env, log := wizardEnv(t, nil, nil, []string{"i", example, "n", "q"})
	if err := env.menu(context.Background()); err != nil {
		t.Fatalf("%v\n%s", err, log.stdout())
	}
	want := "  write   " + render.Tilde(filepath.Join(dir, "github.json")) + "  (new profile \"github\")\n"
	out := log.stdout()
	if i, j := strings.Index(out, want), strings.Index(out, "nothing was written"); i < 0 || j < i {
		t.Errorf("stdout lacks %q before the answer:\n%s", want, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "github.json")); err == nil {
		t.Error("written on a no")
	}
}

// An example imported over an organisation already installed is refused by
// profile import's own rules, and the installed file is left byte for byte.
func TestImportingAnExampleOverAnInstalledOrganisationIsRefused(t *testing.T) {
	dir := profileHome(t)
	mine := strings.ReplaceAll(otherWorkspace, `"other"`, `"github"`)
	mine = strings.ReplaceAll(mine, "other-github", "mine-github")
	installWorkspaces(t, dir, "", map[string]string{"github": mine})
	example, err := filepath.Abs(filepath.Join("..", "..", "examples", "profiles", "github.json"))
	if err != nil {
		t.Fatal(err)
	}
	env, log := wizardEnv(t, nil, nil, []string{"i", example, "y", "q"})
	if err := env.menu(context.Background()); err != nil {
		t.Fatalf("%v\n%s", err, log.stdout())
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "github.json")); string(got) != mine {
		t.Errorf("the installed profile changed:\n%s\n%s", got, log.stdout())
	}
	if !strings.Contains(log.stdout(), `profile "github", organisations github`) {
		t.Errorf("what the file declares was not shown first:\n%s", log.stdout())
	}
	if !strings.Contains(log.stdout(), `profile "github" is already installed`) {
		t.Errorf("the refusal was not said:\n%s", log.stdout())
	}
}

// An example's placeholder host is a hint, never the answer Enter gives:
// `your-site.atlassian.net` can be a stranger's real site, and the probe
// after the address, then the token after the probe, would go there.
func TestEnterAtAnExamplesAddressQuestionAsksAgainAndSendsNothing(t *testing.T) {
	profileHome(t)
	srv := detectServer(t, fixtureAnswers(t))
	// x, the first example, Enter for no builds, then Enter at every address
	// question (Jira's three tries, then Confluence's), then out of the menu.
	env, log := wizardEnv(t, srv, nil, []string{"x", "1", "", "", "", "", "", "", "", "q"})
	env.examplesDirForTest = filepath.Join("..", "..", "examples", "profiles")
	log.at = func(prompt string) {
		if strings.HasPrefix(prompt, "Write these?") || strings.Contains(prompt, "token") {
			t.Errorf("went on to %q", prompt)
		}
	}
	_ = env.menu(context.Background())
	if n := len(srv.Seen()); n != 0 {
		t.Errorf("%d requests sent after Enter at the address question", n)
	}
	var asked int
	for _, p := range log.prompts {
		if strings.HasPrefix(p, "Your Jira address") || strings.HasPrefix(p, "Your Confluence address") {
			asked++
			if strings.Contains(p, "[your-site.atlassian.net]") {
				t.Errorf("the placeholder is offered as the default: %q", p)
			}
			if !strings.Contains(p, "your-site.atlassian.net") {
				t.Errorf("the placeholder is not even shown as a hint: %q", p)
			}
		}
	}
	if asked != 6 {
		t.Errorf("the address was asked %d times, want 6\n%q", asked, log.prompts)
	}
}

// actionsWorkspace is a GitHub workspace that already runs its builds on
// GitHub Actions: the one a second CI is refused on.
const actionsWorkspace = `{
  "schema": "3.7",
  "name": "other",
  "sources": {
    "other-github": {"kind": "github", "host": "api.github.com", "credentialKey": "api-github-com", "contract": "github-saas-v3", "public": true},
    "other-actions": {"kind": "github", "host": "api.github.com", "credentialKey": "api-github-com", "contract": "github-actions-saas-v3", "public": true}
  },
  "organisations": {"other": {"roles": {"issues": "other-github", "code": "other-github", "ci": "other-actions"}}}
}
`

// C7: Edit adds Jenkins with its folders typed (no token is held, so no
// listing), and asks for no secret.
func TestTheMenuAddsJenkinsWithTypedFolders(t *testing.T) {
	dir := profileHome(t)
	installWorkspaces(t, dir, "", map[string]string{"other": otherWorkspace})
	srv := detectServer(t, rehost(fixtureAnswers(t), "jenkins.example.com", jenkinsHost))
	env, log := wizardEnv(t, srv, nil, []string{"e", "other", "2", "Jenkins", jenkinsHost, "team", "y", "q"})
	if err := env.menu(context.Background()); err != nil {
		t.Fatalf("%v\n%s", err, log.stdout())
	}
	raw, w := readProfile(t, dir, "other")
	if i := sourceIndex(w, setup.Jenkins); i < 0 || w.Sources[i].Name != "other-jenkins" || w.Roles[config.RoleCI] != "other-jenkins" ||
		!reflect.DeepEqual(w.JenkinsFolders, []string{"team"}) {
		t.Errorf("profile:\n%s", raw)
	}
	if out := log.stdout(); !strings.Contains(out, "antler auth add other-jenkins --account <your Jenkins user id>") {
		t.Errorf("the summary lacks the auth step:\n%s", out)
	}
	for _, p := range log.prompts {
		if strings.Contains(strings.ToLower(p), "token") {
			t.Errorf("a secret was asked for: %q", p)
		}
	}
}

func TestTheMenuAddsActionsWithTheNote(t *testing.T) {
	dir := profileHome(t)
	installWorkspaces(t, dir, "", map[string]string{"other": otherWorkspace})
	env, log := wizardEnv(t, nil, nil, []string{"e", "other", "2", "GitHub Actions (experimental)", "y", "q"})
	if err := env.menu(context.Background()); err != nil {
		t.Fatalf("%v\n%s", err, log.stdout())
	}
	raw, w := readProfile(t, dir, "other")
	i := sourceIndex(w, setup.Actions)
	if i < 0 || w.Sources[i].CredentialKey != "api-github-com" || w.Sources[i].Host != setup.GitHubHost {
		t.Errorf("profile:\n%s", raw)
	}
	if out := log.stdout(); !strings.Contains(out, "GitHub Actions reads with the GitHub token") {
		t.Errorf("the summary lacks the Actions note:\n%s", out)
	}
}

func TestTheMenuRefusesASecondCI(t *testing.T) {
	dir := profileHome(t)
	installWorkspaces(t, dir, "", map[string]string{"other": actionsWorkspace})
	srv := detectServer(t, rehost(fixtureAnswers(t), "jenkins.example.com", jenkinsHost))
	env, log := wizardEnv(t, srv, nil, []string{"e", "other", "2", "Jenkins", jenkinsHost, "", "q"})
	if err := env.menu(context.Background()); err != nil {
		t.Fatalf("%v\n%s", err, log.stdout())
	}
	if out := log.stdout(); !strings.Contains(out, "not both") {
		t.Errorf("stdout:\n%s", out)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "other.json")); string(got) != actionsWorkspace {
		t.Error("the profile changed")
	}
}

func TestTheMenuChangesJenkinsFolders(t *testing.T) {
	const withJenkins = `{"schema": "3.7", "name": "ci",
  "sources": {"ci-jenkins": {"kind": "jenkins", "host": "jenkins.acme.example.invalid", "credentialKey": "jenkins-acme-example-invalid", "contract": "jenkins-2"}},
  "organisations": {"ci": {"roles": {"ci": "ci-jenkins"}, "defaults": {"jenkins": {"folders": ["team"]}}}}}
`
	dir := profileHome(t)
	installWorkspaces(t, dir, "", map[string]string{"ci": withJenkins, "other": otherWorkspace})
	env, log := wizardEnv(t, nil, nil, []string{"e", "ci", "6", "-", "y", "e", "other", "6", "q"})
	if err := env.menu(context.Background()); err != nil {
		t.Fatalf("%v\n%s", err, log.stdout())
	}
	raw, w := readProfile(t, dir, "ci")
	if w.JenkinsFolders == nil || len(w.JenkinsFolders) != 0 || strings.Contains(raw, "team") {
		t.Errorf("folders %#v:\n%s", w.JenkinsFolders, raw)
	}
	if out := log.stdout(); !strings.Contains(out, "this workspace has no Jenkins, so no Jenkins folders") {
		t.Errorf("stdout:\n%s", out)
	}
}

// Spec C7 on the menu's route: the same note, before the one yes.
func TestTheMenuDropJenkinsSaysWhatGoesWithIt(t *testing.T) {
	dir := profileHome(t)
	installWorkspaces(t, dir, "", map[string]string{"acme": jenkinsWithHandRepos})
	env, log := wizardEnv(t, nil, nil, []string{"e", "acme", "3", "2", "n", "q"})
	if err := env.menu(context.Background()); err != nil {
		t.Fatalf("%v\n%s", err, log.stdout())
	}
	if out := log.stdout(); !strings.Contains(out, wantDropNote) {
		t.Errorf("stdout lacks %q:\n%s", wantDropNote, out)
	}
}
