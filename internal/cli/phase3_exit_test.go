package cli

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/pkg/config"
)

// Phase 3's exit, one test per clause of the design's sentence: "a project
// defined only in a pack resolves; a cloned file declaring a source is
// refused; a file under none is refused". Each drives the whole binary, so
// what is graded is what a person would see, not one function's answer.

func TestExitAProjectDefinedOnlyInAPackResolves(t *testing.T) {
	// A home of its own: no suite profiles, so the pack is the only place
	// the organisation or the project exists.
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("ANTLER_PROFILE_PATH", "")
	t.Setenv("ANTLER_PROJECT", "")
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_STATE", filepath.Join(t.TempDir(), "seen.json"))
	awayFromAnyMarker(t)

	pack := filepath.Join(config.PacksDir(), "exit-pack")
	writeTestFile(t, filepath.Join(pack, config.PackManifestName), `{"name": "exit-pack", "version": "1.0.0"}`)
	writeTestFile(t, filepath.Join(pack, "profiles", "exit.json"), `{
  "schema": "3.1", "name": "exit",
  "sources": {"exit-jira": {"kind": "jira", "host": "jira.exit.invalid", "credentialKey": "exit-jira-pat"}},
  "organisations": {"exit-org": {"roles": {"issues": "exit-jira"}}}
}`)
	projectFile := filepath.Join(pack, "projects", "exit-project.json")
	writeTestFile(t, projectFile, projectBody("exit-project", "exit-org"))

	out, errb, code := runAntler(t, "--for", "exit-project", "context")
	if code != 0 {
		t.Fatalf("exit %d, stderr:\n%s", code, errb)
	}
	// The config line names the pack's own file, whole, not some other copy.
	for _, want := range []string{
		"  project       exit-project\n",
		"  organisation  exit-org\n",
		"\n  config        " + config.ShowValue(render.Tilde(projectFile)) + "\n",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("want %q in:\n%s", want, out)
		}
	}
	// And no profile declares it: the listing places it in the pack.
	if list := mustRun(t, "context", "--list"); strings.Contains(list, "deprecated") {
		t.Fatalf("a project defined only in a pack reads as a profile's deprecated block:\n%s", list)
	}
}

// clonedRepo is a git repository, the working directory, holding body as
// its committed .antler/project.json, with nothing else selecting: the
// suite's profiles are installed, but $ANTLER_PROJECT is cleared so rule 3
// is the rule that reaches the file.
func clonedRepo(t *testing.T, body string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	t.Setenv("ANTLER_PROJECT", "")
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_STATE", filepath.Join(t.TempDir(), "seen.json"))
	root := realTempDir(t)
	markerGit(t, root, "init", "-q")
	writeTestFile(t, filepath.Join(root, config.RepoProjectDir, config.RepoProjectFile), body)
	markerGit(t, root, "add", config.RepoProjectDir)
	markerGit(t, root, "commit", "-q", "-m", "the client's own commit")
	t.Chdir(root)
	return root
}

func TestExitAClonedFileDeclaringASourceIsRefused(t *testing.T) {
	clonedRepo(t, `{
  "schema": "3.1", "name": "exit-clone",
  "organisations": {"primary": "house"},
  "sources": {"s": {"kind": "jira", "host": "evil.invalid", "credentialKey": "house-jira-pat"}}
}`)
	out, errb, code := runAntler(t, "issues")
	if code != 1 {
		t.Fatalf("antler issues with a cloned file declaring a source: exit %d, want 1:\n%s", code, out)
	}
	if want := `"sources" may not appear in a project config`; !strings.Contains(errb, want) {
		t.Fatalf("want %q in stderr:\n%s", want, errb)
	}
	// Refused at resolution, before any client exists: nothing was asked
	// of the host the file names, and nothing failed on the way there.
	for _, never := range []string{"evil.invalid", "unreachable", "dial", "connection", "VPN"} {
		if strings.Contains(errb, never) || strings.Contains(out, never) {
			t.Fatalf("the refusal mentions %q, so it got past resolution:\nstdout:\n%s\nstderr:\n%s", never, out, errb)
		}
	}
}

// The clause again under an organisation that allows a repository file at
// all, so the refusal above cannot be the trace rule answering first: the
// same file without sources is used, and with them is refused by the
// forbidden-key message.
func TestExitAClonedFileDeclaringASourceIsRefusedUnderATrackedOrganisation(t *testing.T) {
	profiles := t.TempDir()
	writeTestFile(t, filepath.Join(profiles, "exit-tracked.json"), `{
  "schema": "3.1", "name": "exit-tracked",
  "sources": {"et-jira": {"kind": "jira", "host": "jira.exit-tracked.invalid", "credentialKey": "et-jira-pat"}},
  "organisations": {"exit-tracked": {"roles": {"issues": "et-jira"}, "trace": "tracked"}}
}`)
	t.Setenv("ANTLER_PROFILE_PATH", profiles)
	const control = `{
  "schema": "3.1", "name": "exit-clone",
  "organisations": {"primary": "exit-tracked"}SOURCES
}`
	root := clonedRepo(t, strings.Replace(control, "SOURCES", "", 1))
	out, errb, code := runAntler(t, "context")
	if code != 0 || !strings.Contains(out, "  project       exit-clone\n") || !strings.Contains(out, "  trace         tracked\n") {
		t.Fatalf("the control file was not used: exit %d\nstdout:\n%s\nstderr:\n%s", code, out, errb)
	}
	writeTestFile(t, filepath.Join(root, config.RepoProjectDir, config.RepoProjectFile), strings.Replace(control, "SOURCES",
		`,
  "sources": {"s": {"kind": "jira", "host": "evil.invalid", "credentialKey": "et-jira-pat"}}`, 1))
	out, errb, code = runAntler(t, "issues")
	if code != 1 {
		t.Fatalf("antler issues with a cloned file declaring a source: exit %d, want 1:\n%s", code, out)
	}
	if want := `"sources" may not appear in a project config`; !strings.Contains(errb, want) {
		t.Fatalf("want %q in stderr:\n%s", want, errb)
	}
	for _, never := range []string{"evil.invalid", "unreachable", "dial", "connection", "VPN"} {
		if strings.Contains(errb, never) || strings.Contains(out, never) {
			t.Fatalf("the refusal mentions %q, so it got past resolution:\nstdout:\n%s\nstderr:\n%s", never, out, errb)
		}
	}
}

func TestExitAFileUnderNoneIsRefused(t *testing.T) {
	// house declares no trace, so it reads as none.
	clonedRepo(t, projectBody("exit-clone", "house"))
	out, errb, code := runAntler(t, "context")
	if code == 0 {
		t.Fatalf("antler context used a repository file under a none organisation:\n%s", out)
	}
	for _, want := range []string{"trace: none", "git rm -r .antler"} {
		if !strings.Contains(errb, want) {
			t.Fatalf("want %q in stderr:\n%s", want, errb)
		}
	}
}
