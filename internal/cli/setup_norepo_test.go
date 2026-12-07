package cli

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/setup"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// I2: a GitHub or GitLab workspace with no repository is not a dead end.
// `antler mine` and `antler pr list` read the repositories configured, and
// with none they had nothing to read and said so in words that named no
// command -- or told the person to open config.json.

func TestSetupAddSaysWhatNoRepositoryCosts(t *testing.T) {
	for _, c := range []struct {
		args []string
		want string // "" for no note
	}{
		{[]string{"--github"}, "no repository, so antler mine and antler pr list have nothing to read; " +
			"add one with antler setup edit work --repo owner/name"},
		{[]string{"--gitlab", "gitlab.com"}, "no repository, so antler mine and antler pr list have nothing to read; " +
			"add one with antler setup edit work --repo group/project"},
		{[]string{"--github", "--repo", "octo-org/octo-repo"}, ""},
		{[]string{"--bitbucket", "bitbucket.acme.example.invalid"}, ""},
	} {
		t.Run(strings.Join(c.args, " "), func(t *testing.T) {
			setupHome(t)
			env := workspaceEnv(t, detectServer(t, map[[2]string]httpAnswer{}))
			if err := runOn(env, setupAddRegistration(), append(append([]string{"add", "work"}, c.args...), "--dry-run")...); err != nil {
				t.Fatalf("%v\n%s", err, stdoutOf(env))
			}
			out := stdoutOf(env)
			if c.want == "" {
				if strings.Contains(out, "no repository") {
					t.Errorf("a note where none is due:\n%s", out)
				}
				return
			}
			if !strings.Contains(out, "\n  "+c.want+"\n") {
				t.Errorf("the summary lacks %q:\n%s", c.want, out)
			}
		})
	}
}

// A workspace that is not the default is acted for only with --for, so its
// next steps say so, with the command that makes it the default.
func TestASecondWorkspaceSaysHowToActForIt(t *testing.T) {
	setupHome(t)
	first := mustAntler(t, "setup", "add", "acme", "--github", "--repo", "acme/app", "--yes")
	if strings.Contains(first, "--for") || strings.Contains(first, "setup default") {
		t.Errorf("the default workspace was told how to become one:\n%s", first)
	}
	out := mustAntler(t, "setup", "add", "other", "--gitlab", "gitlab.com", "--repo", "grp/proj", "--yes")
	if want := "next: antler --for other mine, or make other the default: antler setup default other\n"; !strings.Contains(out, want) {
		t.Errorf("stdout lacks %q:\n%s", want, out)
	}
}

// The wizard's closing line is chosen from what it wrote: the first read
// that can answer, under --for when the workspace is not the default, or
// the step that makes one possible.
func TestTheWizardsTryLineFitsTheWorkspace(t *testing.T) {
	ws := func(name string, picks []setup.Pick, repos ...string) *setup.Workspace {
		t.Helper()
		w, err := setup.New(name, picks, "", repos)
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	jira := setup.Pick{Product: setup.Jira, Host: "acme.atlassian.net", Contract: "jira-cloud"}
	wiki := setup.Pick{Product: setup.Confluence, Host: "acme.atlassian.net", Contract: "confluence-cloud"}
	gh := setup.Pick{Product: setup.GitHub, Host: setup.GitHubHost, Contract: "github-saas-v3"}
	bb := setup.Pick{Product: setup.Bitbucket, Host: "bitbucket.acme.example.invalid", Contract: "bitbucket-dc-10"}
	for _, c := range []struct {
		name      string
		w         *setup.Workspace
		isDefault bool
		want      []string
	}{
		{"jira", ws("w", []setup.Pick{jira}), true, []string{"Try: antler mine"}},
		{"jira and bitbucket with no repository", ws("w", []setup.Pick{jira, bb}), true, []string{"Try: antler mine"}},
		{"confluence alone", ws("w", []setup.Pick{wiki}), true, []string{"Try: antler spaces"}},
		{"bitbucket with a repository", ws("w", []setup.Pick{bb}, "PROJ/app"), true, []string{"Try: antler pr list"}},
		{"bitbucket with none", ws("w", []setup.Pick{bb}), true, []string{"Try: antler setup edit w --repo PROJECT/slug"}},
		{"github with none", ws("w", []setup.Pick{gh}), true, []string{"Try: antler setup edit w --repo owner/name"}},
		{"github with a repository", ws("w", []setup.Pick{gh}, "o/r"), true, []string{"Try: antler mine"}},
		{"not the default", ws("w", []setup.Pick{gh}, "o/r"), false,
			[]string{"Try: antler --for w mine", "  or make w the default: antler setup default w"}},
		{"not the default, and nothing to read", ws("w", []setup.Pick{gh}), false,
			[]string{"Try: antler setup edit w --repo owner/name", "  then make w the default (antler setup default w), or pass --for w"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := tryLines(c.w, c.isDefault)
			if strings.Join(got, "\n") != strings.Join(c.want, "\n") {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

// The wizard on GitHub, Enter at the repository question: the question says
// what skipping costs, the preview says it again, and the closing line is the
// step that adds one rather than a command with nothing to read.
func TestTheWizardSaysWhatSkippingTheRepositoryCosts(t *testing.T) {
	dir := profileHome(t)
	answers := fixtureAnswers(t)
	auth := "Bearer ghtok"
	answers[[2]string{"api.github.com", "/user"}] = httpAnswer{Status: 200, ContentType: "application/json", Auth: auth,
		Body: `{"login":"octo-example","name":"Octo Example"}`}
	answers[[2]string{"api.github.com", "/user/repos?affiliation=owner&per_page=30"}] = httpAnswer{Status: 200,
		ContentType: "application/json", Auth: auth, Body: `[]`}
	env, log := wizardEnv(t, detectServer(t, answers), []string{"ghtok"}, []string{"3", "", "", "", "y"})
	if err := runSetup(env, Spec{}, flagLookup{}, nil); err != nil {
		t.Fatalf("%v\nstdout:\n%s", err, log.stdout())
	}
	if !log.asked("Enter to skip, which leaves antler mine and antler pr list nothing to read") {
		t.Errorf("prompts %q", log.prompts)
	}
	out := log.stdout()
	if !strings.Contains(out, "no repository, so antler mine and antler pr list have nothing to read; add one with antler setup edit github --repo owner/name") {
		t.Errorf("the preview lacks the note:\n%s", out)
	}
	if !strings.HasSuffix(out, "Try: antler setup edit github --repo owner/name\n") {
		t.Errorf("stdout does not end with the step that adds one:\n%s", out)
	}
	readProfile(t, dir, "github")
}

// The errors with no repository name a command that adds one: setup edit,
// for a workspace setup can edit, and otherwise antler config set, which
// reaches any organisation. Nothing is sent first.
func TestNoRepositoryErrorsNameARunnableCommand(t *testing.T) {
	for _, c := range []struct {
		name, host, key string
		add             []string
		reg             registration
		args            []string
		want            string
	}{
		{"github mine", "api.github.com", "api-github-com", []string{"--github"}, mineRegistration(), []string{"mine"},
			"add one with:  antler setup edit work --repo owner/name"},
		{"gitlab mine", "gitlab.com", "gitlab-com", []string{"--gitlab", "gitlab.com"}, mineRegistration(), []string{"mine"},
			"add one with:  antler setup edit work --repo group/project"},
		{"github pr list", "api.github.com", "api-github-com", []string{"--github"}, prsRegistration(), []string{"list"},
			"add one with:  antler setup edit work --repo owner/name"},
	} {
		t.Run(c.name, func(t *testing.T) {
			setupHome(t)
			awayFromAnyMarker(t)
			mustAntler(t, append([]string{"setup", "add", "work"}, append(c.add, "--yes")...)...)
			srv := detectServer(t, map[[2]string]httpAnswer{})
			env := workspaceEnv(t, srv)
			if err := env.Store.Put(c.key, transport.Credential{Token: "NOTAREALTOKEN", Kind: transport.KindBearer,
				Host: transport.Origin(c.host)}); err != nil {
				t.Fatal(err)
			}
			err := runOn(env, c.reg, c.args...)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want %q", err, c.want)
			}
			if strings.Contains(err.Error(), "config.json") {
				t.Errorf("it still says to edit a file: %v", err)
			}
			if n := len(srv.Seen()); n != 0 {
				t.Errorf("%d requests sent", n)
			}
		})
	}

	// A profile setup cannot edit -- here one on $ANTLER_PROFILE_PATH -- gets
	// the config set the terminal UI names.
	profileHome(t)
	awayFromAnyMarker(t)
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "hub.json"), hubOnlyProfile)
	t.Setenv("ANTLER_PROFILE_PATH", dir)
	env := workspaceEnv(t, detectServer(t, map[[2]string]httpAnswer{}))
	err := runOn(env, prsRegistration(), "list")
	if want := `add one with:  antler config set github.repos '["owner/repo"]'`; err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %v, want %q", err, want)
	}
}
