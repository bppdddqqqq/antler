package cli

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The PTY walk's synthetic corpora (dev/tui-walk.py, tests/fixtures/replay-*)
// are recordings in the shape of GitHub's, GitLab's and an Atlassian Cloud
// site's APIs, each beside the profile it answers for. The walk drives the TUI
// over them; the tests here drive the command line over the same bytes,
// because what the walk found wrong on them was the command line's reading of
// the configuration, which the TUI only showed.

// recordingName is a replay key: transport's replayKey leads with the method.
// A corpus's profile.json is not one.
var recordingName = regexp.MustCompile(`^[A-Z]+_.*\.json$`)

// corpusRun runs argv against one corpus as the walk does: the corpus's own
// profile, its one organisation selected by name, and its recordings
// flattened into one directory, which is what the replay seam reads -- the
// corpus keeps them one directory per screen for a reader.
func corpusRun(t *testing.T, corpus, org string, argv ...string) (string, int) {
	t.Helper()
	return corpusRunWith(t, corpus, org, nil, argv...)
}

// corpusRunWith is corpusRun with recordings of the test's own beside the
// corpus's, named by replay key: a case too large to commit, built where it
// is read.
func corpusRunWith(t *testing.T, corpus, org string, extra map[string][]byte, argv ...string) (string, int) {
	t.Helper()
	src := filepath.Join("..", "..", "tests", "fixtures", corpus)
	dir := t.TempDir()
	for name, raw := range extra {
		if err := os.WriteFile(filepath.Join(dir, name), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !recordingName.MatchString(d.Name()) {
			return err
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir, d.Name()), raw, 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_STATE", filepath.Join(t.TempDir(), "seen.json"))
	t.Setenv("ANTLER_CACHE", t.TempDir())
	t.Setenv("ANTLER_PROFILE_PATH", src)
	t.Setenv("ANTLER_PROJECT", org)
	t.Setenv("ANTLER_HTTP_REPLAY", dir)
	var out, errOut bytes.Buffer
	code := Execute(argv, &out, &errOut)
	return out.String() + dropSeamNotice(errOut.String()), code
}

// A GitHub code host naming its owner as github.project -- the command the
// TUI's "Repos in the project" hands a person who has none -- and its
// repositories in full, owner/repo, as examples/profiles/github.json spells
// them. Each repository already carries its owner, so joining the project on
// as well asked GitHub for walk-org/walk-org/repo-one: every listing that went
// through repoLabel failed, which on the Overview was Needs you and My PRs.
func TestARepositoryThatCarriesItsOwnerIsNotJoinedToTheProjectAgain(t *testing.T) {
	out, code := corpusRun(t, "replay-github", "walk-github", "status", "-n", "20")
	if code != 0 || strings.Contains(out, "walk-org/walk-org") {
		t.Fatalf("exit %d, want 0 with no doubled owner:\n%s", code, out)
	}
	if !strings.Contains(out, "Synthetic oak change to the parser") {
		t.Fatalf("status does not list my pull request walk-org/repo-one#12:\n%s", out)
	}
}

// The same configuration's issues. On GitHub, github.project is the OWNER the
// code role lists the repositories of, never a repository, so reading it as the
// issue listing's project asked for the issues of "walk-org" and was refused
// as not owner/repo -- antler issues, and the TUI's issue tab named by it. A
// GitHub issue lives in a repository, as a GitLab one lives in a project: the
// configured repositories are the answer, one of them alone or all of them.
func TestGitHubsProjectIsTheOwnerAndNotTheIssueListingsRepository(t *testing.T) {
	out, code := corpusRun(t, "replay-github", "walk-github", "issues", "-n", "50")
	if code != 0 || strings.Contains(out, "not addressable") {
		t.Fatalf("exit %d, want 0 listing the configured repositories' issues:\n%s", code, out)
	}
	for _, want := range []string{"walk-org/repo-one#21", "walk-org/repo-two#5"} {
		if !strings.Contains(out, want) {
			t.Errorf("antler issues does not list %s:\n%s", want, out)
		}
	}
}

// Jira Cloud's boards are refused by name, before any request: jirav2 serves
// Cloud too, and its board reading has been measured on Data Center only, so
// the Cloud adapter does not declare the feature. The corpus holds no board
// recording, so a request would fail as a missing one rather than as this
// refusal. The TUI's half -- no Boards row on Cloud's Issues menu, no board
// tabs in the project's slot -- is the PTY walk's, over the same corpus.
func TestTheCloudCorpusRefusesBoardsByName(t *testing.T) {
	out, code := corpusRun(t, "replay-jira-cloud", "walk-cloud", "board", "list")
	if code == 0 || !strings.Contains(out, "boards are read on Jira Data Center only") {
		t.Fatalf("exit %d, want the refusal naming Data Center:\n%s", code, out)
	}
	if strings.Contains(out, "has no recording") {
		t.Fatalf("board list asked the server before refusing:\n%s", out)
	}
	// And the same site's issues are read, so the refusal is about boards
	// and not about the corpus.
	out, code = corpusRun(t, "replay-jira-cloud", "walk-cloud", "issues", "-n", "50")
	if code != 0 || !strings.Contains(out, "CLD-42") {
		t.Fatalf("exit %d, want CLD's issues:\n%s", code, out)
	}
}
