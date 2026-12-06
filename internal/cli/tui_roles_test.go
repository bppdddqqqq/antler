package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/internal/tui"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/wiki"
)

// Roadmap task 3.4 (E4): antler tui starts for any organisation that fills
// one role it can show. These are organisations a stranger has on day one --
// Jira alone, or GitHub before any repository is written down -- each the
// only one installed, in a home of its own.

// jiraOnlyProfile fills the issues role alone, with a project.
const jiraOnlyProfile = `{"schema":"3.7","name":"tracker",
  "sources":{"tracker-jira":{"kind":"jira","host":"jira.example.invalid","credentialKey":"tracker-cred"}},
  "organisations":{"tracker":{"roles":{"issues":"tracker-jira"},"defaults":{"jira":{"project":"PROJ"}}}}}`

// hubOnlyProfile is GitHub for code and issues, naming no repository.
const hubOnlyProfile = `{"schema":"3.7","name":"hub",
  "sources":{"hub-github":{"kind":"github","host":"api.github.com","credentialKey":"hub-cred","contract":"github-saas-v3","public":true}},
  "organisations":{"hub":{"roles":{"issues":"hub-github","code":"hub-github"}}}}`

// hubOneRepoProfile is GitHub for issues and code with one repository, and
// github.project naming its owner -- the shape a GitLab project with one
// repository is given its issue tab in.
const hubOneRepoProfile = `{"schema":"3.7","name":"hub",
  "sources":{"hub-github":{"kind":"github","host":"api.github.com","credentialKey":"hub-cred","contract":"github-saas-v3","public":true}},
  "organisations":{"hub":{"roles":{"issues":"hub-github","code":"hub-github"},
    "defaults":{"github":{"project":"hub-org","repos":["hub-org/repo-one"]}}}}}`

// labOneRepoProfile is the same organisation on gitlab.com.
const labOneRepoProfile = `{"schema":"3.7","name":"lab",
  "sources":{"lab-gitlab":{"kind":"gitlab","host":"gitlab.com","credentialKey":"lab-cred","contract":"gitlab-saas-v4","public":true}},
  "organisations":{"lab":{"roles":{"issues":"lab-gitlab","code":"lab-gitlab"},
    "defaults":{"gitlab":{"project":"lab-group","repos":["lab-group/repo-one"]}}}}}`

// labProfile is gitlab.com for the code role alone, naming no repository.
const labProfile = `{"schema":"3.7","name":"lab",
  "sources":{"lab-gitlab":{"kind":"gitlab","host":"gitlab.com","credentialKey":"lab-cred","contract":"gitlab-saas-v4","public":true}},
  "organisations":{"lab":{"roles":{"code":"lab-gitlab"}}}}`

// danglingProfile names a source nothing declares, so its one role resolves
// to nothing: an organisation that fills no role at all.
const danglingProfile = `{"schema":"3.7","name":"dangling","sources":{},
  "organisations":{"dangling":{"roles":{"issues":"nobody"}}}}`

// soloHome is an empty machine with profile installed as the only one, and
// the working directory a fresh one, so no marker or repository file of this
// checkout's takes part. Every directory antler writes to is a temporary one.
func soloHome(t *testing.T, name, profile string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("ANTLER_PROFILE_PATH", "")
	t.Setenv("ANTLER_PROJECT", "")
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_STATE", filepath.Join(t.TempDir(), "seen.json"))
	t.Setenv("ANTLER_CACHE", t.TempDir())
	writeTestFile(t, filepath.Join(home, "antler", "profiles", name+".json"), profile)
	t.Chdir(t.TempDir())
}

// soloTUI is antler tui's real body for org, with its adapters stubbed
// through the seam and the program replaced by a capture. A nil code or
// issues is a role the organisation does not fill.
func soloTUI(t *testing.T, org string, code forge.Code, issues tracker.Issues) *boardRun {
	t.Helper()
	c, err := config.Assemble(config.ResolveInput{For: org})
	if err != nil {
		t.Fatal(err)
	}
	if c.ResolutionErr != nil {
		t.Fatal(c.ResolutionErr)
	}
	b := &boardRun{stubs: map[string]*orgStubs{org: {code: code, issues: issues}}}
	b.env = &Env{
		Cfg: c, Opts: &Options{MaxChars: 6000},
		Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}, Stdin: strings.NewReader(""),
		Store:      secret.Fake{},
		StdinIsTTY: true,
		tuiAdapters: func(o string) (forge.Code, tracker.Issues, wiki.Wiki, error) {
			b.seamCalls = append(b.seamCalls, o)
			s := b.stubs[o]
			return s.code, s.issues, nil, nil
		},
		tuiRun: func(o tui.Options) error { b.ran, b.opts = true, o; return nil },
	}
	return b
}

func jqlIssues() *tuiStubIssues {
	return &tuiStubIssues{caps: tracker.Capabilities{
		Features: []string{tracker.FeatureRawQuery, tracker.FeatureAssigneeByLogin},
		Language: tracker.LanguageJQL}}
}

func hubCode() *activityStubCode {
	return &activityStubCode{tuiStubCode{caps: forge.Capabilities{Verdicts: []string{"approved"},
		Features: []string{forge.FeatureAuthorMine}}}}
}

// E4's first half: a Jira-only organisation used to get `organisation
// "tracker" fills no "code" role, so there is nothing to ask.` Now it starts,
// with its issue list and nothing of a code host -- no tab, and no hint for a
// role it does not fill.
func TestTheTUIStartsForAnOrganisationFillingOnlyTheIssuesRole(t *testing.T) {
	soloHome(t, "tracker", jiraOnlyProfile)
	b := soloTUI(t, "tracker", nil, jqlIssues())
	if err := b.run(); err != nil {
		t.Fatalf("antler tui refused a Jira-only organisation: %v", err)
	}
	if !b.ran {
		t.Fatal("the program was not started")
	}
	if b.opts.Code != nil || b.opts.Issues == nil {
		t.Fatalf("handed code %v, issues %v; want issues alone", b.opts.Code, b.opts.Issues)
	}
	if got := titlesOf(b.opts); !slices.Equal(got, []string{"Overview", "PROJ"}) {
		t.Fatalf("sections %v, want the Overview and the project's issue list", got)
	}
	if len(b.opts.Repos) != 0 || b.opts.NoRepos != "" || len(b.opts.Dropped) != 0 {
		t.Fatalf("repos %v, no-repos hint %q, dropped %v: a role it does not fill says nothing",
			b.opts.Repos, b.opts.NoRepos, b.opts.Dropped)
	}
	if b.opts.OverviewNeeds != nil || b.opts.OverviewWork == nil {
		t.Fatal("the Overview reads Needs you, which needs a code host, or does not read My issues")
	}
}

// E4's second half: GitHub with no repos used to get "no repos configured.
// Add one to ... or pass --repo", and `antler tui --repo` repeated it, since
// --repo belongs to --pr. Now it starts, and the program is handed the exact
// command that configures one, for the pull-request menu to show.
func TestTheTUIStartsForACodeHostNamingNoRepository(t *testing.T) {
	soloHome(t, "hub", hubOnlyProfile)
	b := soloTUI(t, "hub", hubCode(), jqlIssues())
	if err := b.run(); err != nil {
		t.Fatalf("antler tui refused a code host naming no repository: %v", err)
	}
	if b.opts.Code == nil || len(b.opts.Repos) != 0 || b.opts.Repo != (forge.RepoRef{}) {
		t.Fatalf("handed code %v, repos %v, repo %v", b.opts.Code, b.opts.Repos, b.opts.Repo)
	}
	want := `antler config set github.repos '["owner/repo"]'`
	if b.opts.NoRepos != want {
		t.Fatalf("no-repos hint %q, want %q", b.opts.NoRepos, want)
	}
	if strings.Contains(b.opts.NoRepos, "--repo") {
		t.Fatal("the hint offers --repo, which antler tui refuses without --pr")
	}
	// No read that needs a repository is attempted: Needs you scans every
	// configured one and would fail on the first line, and My PRs lists them.
	if b.opts.OverviewNeeds != nil {
		t.Fatal("the Overview scans Needs you with no repository to scan")
	}
}

// The same organisation through the real adapters, not the seam: an unfilled
// role is a nil adapter, and nothing here reaches a host.
func TestTheTUIStartsForACodeHostNamingNoRepositoryThroughItsRealAdapters(t *testing.T) {
	soloHome(t, "hub", hubOnlyProfile)
	c, err := config.Assemble(config.ResolveInput{For: "hub"})
	if err != nil || c.ResolutionErr != nil {
		t.Fatalf("resolution: %v %v", err, c.ResolutionErr)
	}
	env := &Env{Cfg: c, Opts: &Options{MaxChars: 6000}, Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{},
		Stdin: strings.NewReader(""), Store: secret.Fake{"hub-cred": "NOTAREALTOKEN"}}
	opts := captureTUI(t, env)
	if opts.Code == nil || opts.Issues == nil || opts.Wiki != nil {
		t.Fatalf("code %v, issues %v, wiki %v", opts.Code, opts.Issues, opts.Wiki)
	}
	if opts.NoRepos == "" {
		t.Fatal("no hint for a code host naming no repository")
	}
}

// The hint names the key that reaches the organisation, and the placeholder
// the host's repositories are spelled in.
func TestTheNoRepositoryHintFitsTheHostAndTheScope(t *testing.T) {
	for _, tc := range []struct {
		name, profile, org, want string
		project                  bool
	}{
		{"github", hubOnlyProfile, "hub", `antler config set github.repos '["owner/repo"]'`, false},
		{"gitlab", labProfile, "lab", `antler config set gitlab.repos '["group/project"]'`, false},
		{"bitbucket with a project", `{"schema":"3.7","name":"bb",
		  "sources":{"bb-code":{"kind":"bitbucket","host":"code.example.invalid","credentialKey":"bb-cred"}},
		  "organisations":{"bb":{"roles":{"code":"bb-code"},"defaults":{"bitbucket":{"project":"PROJ"}}}}}`, "bb",
			`antler config set bitbucket.repos '["repo-slug"]'`, false},
		{"bitbucket with no project", `{"schema":"3.7","name":"bb",
		  "sources":{"bb-code":{"kind":"bitbucket","host":"code.example.invalid","credentialKey":"bb-cred"}},
		  "organisations":{"bb":{"roles":{"code":"bb-code"}}}}`, "bb",
			`antler config set bitbucket.repos '["PROJECT/repo-slug"]'`, false},
		// A project resolved: its own settings, which beat the organisation's
		// defaults and never reach another organisation the way a bare
		// section does (docs/configuration.md, "Where a project key belongs").
		{"github in a project", hubOnlyProfile, "hub",
			`antler config set projects.widgets.settings.github.repos '["owner/repo"]'`, true},
		// A name `antler config set` would split at its dot, or a shell would
		// split at its space: the kind's own section reaches the
		// organisation too, and is a command that runs.
		{"github in a project whose name holds a dot", hubOnlyProfile, "hub",
			`antler config set github.repos '["owner/repo"]'`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			soloHome(t, tc.org, tc.profile)
			forName := tc.org
			if tc.project {
				forName = "widgets"
				if strings.Contains(tc.name, "dot") {
					forName = "web.site"
				}
				writeTestFile(t, filepath.Join(config.UserProjectDir(), forName+".json"),
					`{"schema":"3.1","name":"`+forName+`","organisations":{"primary":"`+tc.org+`"}}`)
			}
			b := soloTUI(t, forName, hubCode(), nil)
			b.stubs[tc.org] = b.stubs[forName]
			if err := b.run(); err != nil {
				t.Fatal(err)
			}
			if b.opts.NoRepos != tc.want {
				t.Fatalf("hint %q, want %q", b.opts.NoRepos, tc.want)
			}
		})
	}
}

// A repository configured anywhere -- here, the person's own config -- is no
// hint.
func TestARepositoryInYourConfigIsNoHint(t *testing.T) {
	soloHome(t, "hub", hubOnlyProfile)
	path := filepath.Join(t.TempDir(), "config.json")
	writeTestFile(t, path, `{"github":{"repos":["owner/one"]}}`)
	t.Setenv("ANTLER_CONFIG", path)
	b := soloTUI(t, "hub", hubCode(), jqlIssues())
	if err := b.run(); err != nil {
		t.Fatal(err)
	}
	if b.opts.NoRepos != "" || len(b.opts.Repos) != 1 || b.opts.OverviewNeeds == nil {
		t.Fatalf("hint %q, repos %v, needs set %v", b.opts.NoRepos, b.opts.Repos, b.opts.OverviewNeeds != nil)
	}
}

// An organisation that fills no role antler tui can show is still refused,
// in one sentence naming what is missing and where it goes -- before any
// adapter is built.
func TestTheTUIRefusesAnOrganisationFillingNoRoleItCanShow(t *testing.T) {
	soloHome(t, "dangling", danglingProfile)
	b := soloTUI(t, "dangling", nil, nil)
	err := b.run()
	if err == nil || b.ran {
		t.Fatalf("antler tui started on an organisation filling no role (err %v)", err)
	}
	for _, want := range []string{`organisation "dangling"`, "issues, code, wiki or ci", `"roles"`, "dangling.json", "antler context"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal %q does not name %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "\n") {
		t.Errorf("the refusal is more than one line:\n%s", err)
	}
	if len(b.seamCalls) != 0 {
		t.Errorf("adapters were built for %v before the refusal", b.seamCalls)
	}
}

// A section somebody wrote for a role the organisation does not fill is
// refused by its title, as a wiki one always was -- not handed to the program
// as a tab that fails on its first load. Before the acting organisation was
// loaded tolerantly that could not happen; now it can.
func TestADeclaredSectionForAnUnfilledRoleIsRefusedByItsTitle(t *testing.T) {
	for _, tc := range []struct {
		name, org, profile, section, want string
		code                              forge.Code
		issues                            tracker.Issues
	}{
		{"code", "tracker", jiraOnlyProfile, `{"title":"Open PRs","role":"code","code":{"state":"open"}}`,
			`tui section "Open PRs" needs the code role, which this organisation does not fill`, nil, jqlIssues()},
		{"issues", "lab", labProfile, `{"title":"Bugs","role":"issues","issues":{"project":"X"}}`,
			`tui section "Bugs" needs the issues role, which this organisation does not fill`, hubCode(), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			soloHome(t, tc.org, tc.profile)
			path := filepath.Join(t.TempDir(), "config.json")
			writeTestFile(t, path, `{"tui":{"sections":[`+tc.section+`]}}`)
			t.Setenv("ANTLER_CONFIG", path)
			b := soloTUI(t, tc.org, tc.code, tc.issues)
			err := b.run()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
			if b.ran {
				t.Fatal("the program was started with a tab nothing can fill")
			}
		})
	}
}

// roleBoardDocument is what a one-role organisation hands the program, for
// internal/tui's TestAnOrganisationFillingOneRoleDrawsWhatItCan: the board,
// which roles have an adapter, the repositories, the hint, and which
// Overview seams are set.
func roleBoardDocument(t *testing.T, o tui.Options) string {
	t.Helper()
	repos := []string{}
	for _, r := range o.Repos {
		repos = append(repos, r.String())
	}
	raw, err := json.MarshalIndent(struct {
		Sections      []config.Section     `json:"sections"`
		Fills         map[string]bool      `json:"fills"`
		Repos         []string             `json:"repos"`
		NoRepos       string               `json:"noRepos"`
		NoProject     string               `json:"noProject"`
		OverviewNeeds bool                 `json:"overviewNeeds"`
		OverviewWork  bool                 `json:"overviewWork"`
		Dropped       []tui.DroppedSection `json:"dropped"`
		BoardNotes    []string             `json:"boardNotes"`
	}{o.Sections, map[string]bool{"issues": o.Issues != nil, "code": o.Code != nil, "wiki": o.Wiki != nil},
		repos, o.NoRepos, o.NoProject, o.OverviewNeeds != nil, o.OverviewWork != nil, o.Dropped, o.BoardNotes}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return string(raw) + "\n"
}

// The CLI half of the frame goldens: what each organisation hands the
// program, written to tests/fixtures/tui/boards/, which internal/tui draws.
// Regenerate with -update, then internal/tui's half, and read both diffs.
func TestAnOrganisationFillingOneRoleHandsTheTUIABoard(t *testing.T) {
	boardsDir, err := filepath.Abs(filepath.Join("..", "..", "tests", "fixtures", "tui", "boards"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		file, org, profile string
		code               forge.Code
		issues             tracker.Issues
	}{
		{"jira-only", "tracker", jiraOnlyProfile, nil, jqlIssues()},
		{"github-no-repos", "hub", hubOnlyProfile, hubCode(), jqlIssues()},
		{"github-one-repo", "hub", hubOneRepoProfile, hubCode(), jqlIssues()},
	} {
		t.Run(tc.file, func(t *testing.T) {
			soloHome(t, tc.org, tc.profile)
			b := soloTUI(t, tc.org, tc.code, tc.issues)
			if err := b.run(); err != nil {
				t.Fatal(err)
			}
			got := roleBoardDocument(t, b.opts)
			path := filepath.Join(boardsDir, tc.file+".json")
			if *update {
				writeTestFile(t, path, got)
			}
			want, err := os.ReadFile(path)
			if err != nil || string(want) != got {
				t.Fatalf("%s's board:\n got %s\nwant %s (%v)", tc.file, got, want, err)
			}
		})
	}
}

// A one-repository GitHub organisation derived no issue tab where a
// one-project GitLab one does (P4-D's J): GitHub's github.project is an owner,
// which P4-D stopped reading as the listing's repository, and nothing took its
// place. Both hosts now take the one configured repository as the project, so
// both start on the same tabs: the Overview, the repository's issues, its pull
// requests. Two repositories still name no single project, on either.
func TestAOneRepositoryOrganisationGetsAnIssueTabOnGitHubAsOnGitLab(t *testing.T) {
	for _, c := range []struct {
		org, profile, repo string
	}{
		{"hub", hubOneRepoProfile, "hub-org/repo-one"},
		{"lab", labOneRepoProfile, "lab-group/repo-one"},
	} {
		t.Run(c.org, func(t *testing.T) {
			soloHome(t, c.org, c.profile)
			b := soloTUI(t, c.org, hubCode(), jqlIssues())
			if err := b.run(); err != nil {
				t.Fatal(err)
			}
			if got := titlesOf(b.opts); !slices.Equal(got, []string{"Overview", c.repo, "repo-one"}) {
				t.Errorf("sections %v, want the Overview, %s's issues and its pull requests", got, c.repo)
			}
			if b.opts.JiraProject != c.repo {
				t.Errorf("the issue lists default to project %q, want %q", b.opts.JiraProject, c.repo)
			}
		})
	}
	// Two repositories are no single project, on GitHub as on GitLab.
	soloHome(t, "hub", strings.Replace(hubOneRepoProfile, `"repos":["hub-org/repo-one"]`, `"repos":["hub-org/repo-one","hub-org/repo-two"]`, 1))
	b := soloTUI(t, "hub", hubCode(), jqlIssues())
	if err := b.run(); err != nil {
		t.Fatal(err)
	}
	if b.opts.JiraProject != "" {
		t.Errorf("two repositories default the issue lists to %q, want none", b.opts.JiraProject)
	}
}
