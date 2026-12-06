package tui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// roleBoard is what internal/cli's TestAnOrganisationFillingOneRoleHandsTheTUIABoard
// records an organisation filling some of the roles hands the program.
type roleBoard struct {
	Sections      []config.Section `json:"sections"`
	Fills         map[string]bool  `json:"fills"`
	Repos         []string         `json:"repos"`
	NoRepos       string           `json:"noRepos"`
	NoProject     string           `json:"noProject"`
	OverviewNeeds bool             `json:"overviewNeeds"`
	OverviewWork  bool             `json:"overviewWork"`
	Dropped       []DroppedSection `json:"dropped"`
	BoardNotes    []string         `json:"boardNotes"`
}

func readRoleBoard(t *testing.T, name string) roleBoard {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "tests", "fixtures", "tui", "boards", name+".json"))
	if err != nil {
		t.Fatalf("%v -- run internal/cli's TestAnOrganisationFillingOneRoleHandsTheTUIABoard with -update first", err)
	}
	var b roleBoard
	if err := json.Unmarshal(raw, &b); err != nil {
		t.Fatal(err)
	}
	return b
}

// roleBoardOptions is demoOptions shaped as the board says: an adapter only
// for a role the organisation fills, its repositories and hint, and the
// Overview seams internal/cli set -- each answering from the fakes, as the
// real ones answer from the host.
func roleBoardOptions(t *testing.T, b roleBoard) Options {
	t.Helper()
	opts := demoOptions(t)
	if !b.Fills["code"] {
		opts.Code = nil
	}
	if !b.Fills["issues"] {
		opts.Issues = nil
	}
	if !b.Fills["wiki"] {
		opts.Wiki = nil
	}
	opts.Repos, opts.Repo, opts.Project = nil, forge.RepoRef{}, ""
	for _, r := range b.Repos {
		opts.Repos = append(opts.Repos, forge.ParseRepoRef(r))
	}
	if len(opts.Repos) > 0 {
		opts.Repo = opts.Repos[0]
	}
	opts.NoRepos, opts.NoProject = b.NoRepos, b.NoProject
	opts.Sections, opts.Dropped, opts.BoardNotes = b.Sections, b.Dropped, b.BoardNotes
	opts.SectionIssues = sectionQueryStub
	if b.OverviewWork {
		issues := opts.Issues != nil
		opts.OverviewWork = func(context.Context) (OverviewWork, error) {
			var w OverviewWork
			if issues {
				w.Issues = []tracker.Issue{issueFor("PROJ-100", "The first ticket", "In Progress", "High", "Ann")}
			}
			return w, nil
		}
	}
	if b.OverviewNeeds {
		opts.OverviewNeeds = func(context.Context) (NotificationReport, error) { return NotificationReport{}, nil }
	}
	return opts
}

// Roadmap task 3.4's goldens: a Jira-only organisation and a GitHub one
// naming no repository, each as internal/cli hands it over. Both start, show
// what they fill and nothing of what they do not, and the second says what
// to configure where its pull requests would be. The boards are read from the
// corpus internal/cli writes, so a change to what is handed over fails here as
// a frame.
//
// Regenerate with: go test ./internal/tui/ -run TestAnOrganisationFillingOneRoleDrawsWhatItCan -update
func TestAnOrganisationFillingOneRoleDrawsWhatItCan(t *testing.T) {
	t.Run("jira-only", func(t *testing.T) {
		s := ovSession(t, roleBoardOptions(t, readRoleBoard(t, "jira-only")), 100, 24)
		s.assertFrame(t)
		sc := s.screen()
		sc.assertMatchesGolden(t, "board-jira-only")
		if sc.contains("My PRs") || sc.contains("Needs you") {
			t.Fatalf("the Overview draws a widget for a role the organisation does not fill:\n%s", sc)
		}
		s.press("l")
		s.assertFrame(t)
		s.screen().assertMatchesGolden(t, "board-jira-only-tab")
		// The menu offers the issues alone: no row that would fail on Enter.
		s.press("0")
		s.assertFrame(t)
		sc = s.screen()
		sc.assertMatchesGolden(t, "board-jira-only-menu")
		if sc.contains("pull requests") || sc.contains("Confluence") {
			t.Fatalf("the menu offers a role the organisation does not fill:\n%s", sc)
		}
		// And the key for one it does not fill says so, without an error, in
		// the words the help gives that key -- never the name of a product
		// the organisation never configured (the PTY walk's GitHub and Jira
		// Cloud corpora: 3 said "confluence:" and 2 "bitbucket:").
		s.press("2")
		s.assertFrame(t)
		sc = s.screen()
		if !sc.contains("the code host: this organisation fills no such role") || sc.contains("bitbucket") {
			t.Fatalf("2 on an organisation with no code host did not say why in its own words:\n%s", sc)
		}
		sc.assertMatchesGolden(t, "board-jira-only-no-code")
		s.press("3")
		if sc := s.screen(); !sc.contains("the wiki: this organisation fills no such role") || sc.contains("confluence") {
			t.Fatalf("3 on an organisation with no wiki did not say why in its own words:\n%s", sc)
		}
	})
	t.Run("github-no-repos", func(t *testing.T) {
		b := readRoleBoard(t, "github-no-repos")
		if b.NoRepos == "" {
			t.Fatal("the corpus carries no hint; internal/cli's half changed")
		}
		opts := roleBoardOptions(t, b)
		var copied string
		opts.copyFn = func(text string) (string, error) { copied = text; return "pbcopy", nil }
		s := ovSession(t, opts, 100, 24)
		s.assertFrame(t)
		sc := s.screen()
		sc.assertMatchesGolden(t, "board-github-no-repos")
		if !sc.contains("no repository configured") {
			t.Fatalf("My PRs does not say why it is empty:\n%s", sc)
		}
		// The pull-request menu: the row says so, and its detail shows the
		// exact command, unwrapped at this width.
		s.press("2")
		s.assertFrame(t)
		sc = s.screen()
		sc.assertMatchesGolden(t, "board-github-no-repos-prs-menu")
		if !sc.contains(b.NoRepos) {
			t.Fatalf("the pull-request menu does not show %q:\n%s", b.NoRepos, sc)
		}
		if sc.contains("--repo") {
			t.Fatalf("the menu offers --repo, which antler tui refuses without --pr:\n%s", sc)
		}
		// Enter puts it on the status line, where y copies it whole: the
		// pane wraps it at a narrower width, and a command pasted in two
		// halves does not run.
		s.press("enter")
		if last := s.screen()[23]; !strings.Contains(last, b.NoRepos) {
			t.Fatalf("Enter did not put the command on the status line: %q", last)
		}
		s.press("y")
		if copied != b.NoRepos {
			t.Fatalf("y copied %q, want %q", copied, b.NoRepos)
		}
		// "Repos in the project" names no project either, and says how to
		// name one rather than "pass --project <owner>" (G-P5's parked item).
		if b.NoProject == "" {
			t.Fatal("the corpus carries no project command; internal/cli's half changed")
		}
		s.press("j", "enter")
		s.assertFrame(t)
		if sc := s.screen(); !sc.contains(b.NoProject) || sc.contains("--project") {
			t.Fatalf("Repos in the project does not say how to name one:\n%s", sc)
		}
	})
}

// A code host naming no repository, and no other role: internal/cli hands the
// Overview no seam to read at all, and My PRs still says why -- not
// "loading..." for ever, not a count of nothing, and not "nothing to show".
func TestMyPRsSaysWhyWhenThereIsNothingToRead(t *testing.T) {
	opts := demoOptions(t)
	opts.Issues, opts.Wiki, opts.Repos, opts.Repo = nil, nil, nil, forge.RepoRef{}
	opts.NoRepos = `antler config set gitlab.repos '["group/project"]'`
	opts.Sections = []config.Section{OverviewSection()}
	s := ovSession(t, opts, 100, 24)
	s.assertFrame(t)
	sc := s.screen()
	if !sc.contains("no repository configured: " + opts.NoRepos) {
		t.Fatalf("My PRs does not say why:\n%s", sc)
	}
	for _, not := range []string{"loading", "My PRs 0", "nothing to show"} {
		if sc.contains(not) {
			t.Fatalf("the Overview says %q:\n%s", not, sc)
		}
	}
}

// A code section somebody wrote, on a code host naming no repository, fails
// its tab saying so -- and, with the hint internal/cli handed over, with the
// command that fixes it, as the menu does.
func TestACodeSectionWithNoRepositoryNamesTheCommand(t *testing.T) {
	opts := demoOptions(t)
	opts.Repos, opts.Repo = nil, forge.RepoRef{}
	opts.NoRepos = `antler config set github.repos '["owner/repo"]'`
	k := cacheKey{joined: "test/section"}
	msg, ok := loadCodeSection(opts, config.Section{Title: "Open PRs", Role: config.RoleCode}, k).(loadedMsg)
	if !ok || msg.err == nil {
		t.Fatalf("a code section with no repository loaded %+v", msg)
	}
	if !strings.Contains(msg.err.Error(), "no repositories are configured") || !strings.Contains(msg.err.Error(), opts.NoRepos) {
		t.Fatalf("the section's error %q does not name the command", msg.err)
	}
}

// A GitHub organisation with one repository gets that repository's issue tab,
// as a GitLab one always did (P4-D's J): the board internal/cli hands over
// for it, drawn -- the Overview, then the issues, then the pull requests.
//
// Regenerate with: go test ./internal/tui/ -run TestAOneRepositoryGitHubBoardHasAnIssueTab -update
func TestAOneRepositoryGitHubBoardHasAnIssueTab(t *testing.T) {
	b := readRoleBoard(t, "github-one-repo")
	s := ovSession(t, roleBoardOptions(t, b), 100, 24)
	s.assertFrame(t)
	if tabs := s.screen().row(0); !strings.Contains(tabs, "hub-org/repo-one") || !strings.Contains(tabs, "repo-one") {
		t.Fatalf("the tab row %q has no issue tab beside the pull requests", tabs)
	}
	s.press("l")
	s.assertFrame(t)
	sc := s.screen()
	if !sc.contains("PROJ-100") {
		t.Fatalf("the issue tab lists no issue:\n%s", sc)
	}
	sc.assertMatchesGolden(t, "board-github-one-repo-tab")
}
