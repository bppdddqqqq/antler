package cli

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/state"
	"github.com/bppdddqqqq/antler/pkg/config"
)

// markerGit runs git in dir with no user or system config, so a developer's
// own settings cannot change what the test sees.
func markerGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// markerRepo is a git repository with a subdirectory, under the fixture
// profile, with nothing selecting a project -- so what --init records is what
// --for chose. It answers the repository's root, resolved the way git names it.
func markerRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	profileDir := fixtureProfileDir(t, "example.json")
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	markerGit(t, root, "init", "-q")
	markerGit(t, root, "commit", "-q", "--allow-empty", "-m", "root")
	if err := os.MkdirAll(filepath.Join(root, "sub", "dir"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTLER_PROFILE_PATH", profileDir)
	t.Setenv("ANTLER_PROJECT", "")
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	// Its own registry, so a clone one test pins is not in the next one's
	// listing.
	t.Setenv("ANTLER_STATE", filepath.Join(t.TempDir(), "seen.json"))
	return root
}

func readMarkerFor(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("no marker at %s: %v", path, err)
	}
	var m struct {
		For     string `json:"for"`
		Project string `json:"project"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("%s: %v\n%s", path, err, raw)
	}
	if m.Project != "" {
		t.Fatalf("--init wrote the old spelling:\n%s", raw)
	}
	return m.For
}

// The toolchain's own case: an organisation that declares no projects. --init
// used to refuse it, because it could record only a project.
func TestContextInitPinsAnOrganisationChosenWithFor(t *testing.T) {
	root := markerRepo(t)
	t.Chdir(filepath.Join(root, "sub", "dir"))

	out, errb, code := runAntler(t, "--for", "org:example", "context", "--init")
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errb)
	}
	if got := readMarkerFor(t, filepath.Join(root, ".antler.json")); got != "org:example" {
		t.Fatalf("marker records %q, want org:example", got)
	}
	if _, err := os.Stat(filepath.Join(root, "sub", "dir", ".antler.json")); err == nil {
		t.Fatal("--init wrote into the subdirectory it ran from, not the repository root")
	}
	if !strings.Contains(out, "because --for flag") {
		t.Fatalf("did not say why it recorded what it did:\n%s", out)
	}

	out, errb, code = runAntler(t, "context")
	if code != 0 {
		t.Fatalf("exit %d after --init, stderr: %s", code, errb)
	}
	if !strings.Contains(out, "organisation  example") || !strings.Contains(out, ".antler.json at") {
		t.Fatalf("the marker did not select the organisation:\n%s", out)
	}
}

func TestContextInitPinsAProjectQualified(t *testing.T) {
	root := markerRepo(t)
	t.Chdir(root)
	if _, errb, code := runAntler(t, "--for", "example-project", "context", "--init"); code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errb)
	}
	if got := readMarkerFor(t, filepath.Join(root, ".antler.json")); got != "project:example-project" {
		t.Fatalf("marker records %q, want project:example-project", got)
	}
}

// A linked worktree already resolves through its main checkout's marker, so
// one of its own would be a second answer the next worktree would not have.
func TestContextInitRefusesInALinkedWorktreeAndNamesTheMainCheckout(t *testing.T) {
	root := markerRepo(t)
	wt := filepath.Join(filepath.Dir(root), filepath.Base(root)+"-wt")
	markerGit(t, root, "worktree", "add", "-q", wt)
	t.Cleanup(func() { os.RemoveAll(wt) })
	t.Chdir(wt)

	for verb, retry := range map[string]string{
		"--init":  "cd " + root + " && antler --for org:example context --init",
		"--clear": "cd " + root + " && antler context --clear",
	} {
		_, errb, code := runAntler(t, "--for", "org:example", "context", verb)
		if code == 0 {
			t.Fatalf("%s succeeded in a linked worktree", verb)
		}
		if !strings.Contains(errb, "linked worktree of "+root) || !strings.Contains(errb, retry) {
			t.Fatalf("%s did not point at the main checkout:\n%s", verb, errb)
		}
	}
	if _, err := os.Stat(filepath.Join(wt, ".antler.json")); err == nil {
		t.Fatal("a marker was written into the worktree")
	}
}

func TestContextClearRemovesThePin(t *testing.T) {
	root := markerRepo(t)
	t.Chdir(filepath.Join(root, "sub"))
	if _, errb, code := runAntler(t, "--for", "org:example", "context", "--init"); code != 0 {
		t.Fatalf("--init: exit %d, stderr: %s", code, errb)
	}
	out, errb, code := runAntler(t, "context", "--clear")
	if code != 0 {
		t.Fatalf("--clear: exit %d, stderr: %s", code, errb)
	}
	if !strings.Contains(out, "removed "+filepath.Join(root, ".antler.json")) {
		t.Fatalf("did not say what it removed:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(root, ".antler.json")); err == nil {
		t.Fatal("the marker is still there")
	}
	if _, errb, code := runAntler(t, "context", "--clear"); code == 0 || !strings.Contains(errb, "no .antler.json in") {
		t.Fatalf("a second --clear: exit %d, stderr: %s", code, errb)
	}
}

// A marker naming an organisation that is no longer installed fails
// resolution for every command in the clone; --clear is the way out, so it
// must not need a resolution to run.
func TestContextClearWorksWhenTheMarkerNoLongerResolves(t *testing.T) {
	root := markerRepo(t)
	if err := os.WriteFile(filepath.Join(root, ".antler.json"), []byte(`{"for": "org:gone"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	if _, _, code := runAntler(t, "context"); code == 0 {
		t.Fatal("a marker naming a missing organisation resolved")
	}
	if _, errb, code := runAntler(t, "context", "--clear"); code != 0 {
		t.Fatalf("--clear: exit %d, stderr: %s", code, errb)
	}
}

func TestContextInitAndClearAreRefusedTogether(t *testing.T) {
	root := markerRepo(t)
	t.Chdir(root)
	_, errb, code := runAntler(t, "--for", "org:example", "context", "--init", "--clear")
	if code == 0 || !strings.Contains(errb, "--init and --clear are opposites") {
		t.Fatalf("exit %d, stderr: %s", code, errb)
	}
	if _, err := os.Stat(filepath.Join(root, ".antler.json")); err == nil {
		t.Fatal("something was written")
	}
}

// recordedPins is the registry, with every entry resolved the way the test's
// own paths are -- macOS answers t.TempDir() under /var, which is /private/var.
func recordedPins(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, d := range state.LoadPins(state.PinsPath(), nil) {
		if r, err := filepath.EvalSymlinks(d); err == nil {
			d = r
		}
		out = append(out, d)
	}
	return out
}

func TestContextInitRecordsTheClone(t *testing.T) {
	root := markerRepo(t)
	t.Chdir(filepath.Join(root, "sub"))
	if _, errb, code := runAntler(t, "--for", "org:example", "context", "--init"); code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errb)
	}
	if got := recordedPins(t); !slices.Equal(got, []string{root}) {
		t.Fatalf("recorded %q, want the repository root %s", got, root)
	}
}

func TestContextClearForgetsTheClone(t *testing.T) {
	root := markerRepo(t)
	t.Chdir(root)
	if _, errb, code := runAntler(t, "--for", "org:example", "context", "--init"); code != 0 {
		t.Fatalf("--init: exit %d, stderr: %s", code, errb)
	}
	if _, errb, code := runAntler(t, "context", "--clear"); code != 0 {
		t.Fatalf("--clear: exit %d, stderr: %s", code, errb)
	}
	if got := recordedPins(t); len(got) != 0 {
		t.Fatalf("still recorded after --clear: %q", got)
	}
}

// The marker was removed by hand; the registry still names the clone. --clear
// is how that entry goes, so it must not refuse for want of a marker.
func TestContextClearForgetsARecordedCloneWhoseMarkerIsAlreadyGone(t *testing.T) {
	root := markerRepo(t)
	t.Chdir(root)
	if err := state.RecordPin(state.PinsPath(), root); err != nil {
		t.Fatal(err)
	}
	out, errb, code := runAntler(t, "context", "--clear")
	if code != 0 {
		t.Fatalf("--clear: exit %d, stderr: %s", code, errb)
	}
	if !strings.Contains(out, "forgot "+root) {
		t.Fatalf("did not say it forgot the clone:\n%s", out)
	}
	if got := recordedPins(t); len(got) != 0 {
		t.Fatalf("still recorded: %q", got)
	}
}

// A clone pinned before the registry existed: re-running --init with the
// selection the marker already holds records it, without --force and without
// rewriting the marker.
func TestContextInitAgainWithTheSameSelectionRecordsTheClone(t *testing.T) {
	root := markerRepo(t)
	t.Chdir(root)
	marker, _, err := config.WriteMarker(root, "org:example", false)
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(marker)
	if err != nil {
		t.Fatal(err)
	}
	out, errb, code := runAntler(t, "--for", "org:example", "context", "--init")
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errb)
	}
	want := "already pinned to org:example; recorded so ./install.sh enables its organisation's skills here"
	if !strings.Contains(out, want) {
		t.Fatalf("output does not say %q:\n%s", want, out)
	}
	if after, _ := os.ReadFile(marker); string(after) != string(before) {
		t.Fatalf("the marker was rewritten:\n%s\nwas\n%s", after, before)
	}
	if got := recordedPins(t); !slices.Equal(got, []string{root}) {
		t.Fatalf("recorded %q, want %s", got, root)
	}
	assertMarkerExcluded(t, root)
}

// assertMarkerExcluded fails unless the exclude file git names for root's
// working tree carries the marker's line.
func assertMarkerExcluded(t *testing.T, root string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, ".git", "info", "exclude"))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(strings.Split(string(raw), "\n"), config.MarkerName) {
		t.Fatalf("%s is not excluded; .git/info/exclude reads:\n%s", config.MarkerName, raw)
	}
}

// A marker written by hand was never excluded, and the same-selection
// shortcut used to return before the exclude step -- leaving the marker one
// `git add .` away from a shared server. The shortcut runs that step too.
func TestContextInitAgainWithTheSameSelectionExcludesAHandWrittenMarker(t *testing.T) {
	root := markerRepo(t)
	t.Chdir(root)
	marker := filepath.Join(root, config.MarkerName)
	before := "{\n  \"for\": \"org:example\"\n}\n"
	if err := os.WriteFile(marker, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	out, errb, code := runAntler(t, "--for", "org:example", "context", "--init")
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errb)
	}
	if !strings.Contains(out, "already pinned to org:example") {
		t.Fatalf("did not take the same-selection path:\n%s", out)
	}
	if after, _ := os.ReadFile(marker); string(after) != before {
		t.Fatalf("the marker was rewritten:\n%s", after)
	}
	assertMarkerExcluded(t, root)
}

func TestContextInitWithADifferentSelectionStillNeedsForce(t *testing.T) {
	root := markerRepo(t)
	t.Chdir(root)
	marker, _, err := config.WriteMarker(root, "org:example", false)
	if err != nil {
		t.Fatal(err)
	}
	_, errb, code := runAntler(t, "--for", "example-project", "context", "--init")
	if code == 0 || !strings.Contains(errb, "already exists; pass --force to replace it") {
		t.Fatalf("exit %d, stderr: %s", code, errb)
	}
	if got := readMarkerFor(t, marker); got != "org:example" {
		t.Fatalf("the marker changed to %q", got)
	}
	if got := recordedPins(t); len(got) != 0 {
		t.Fatalf("a refused --init recorded %q", got)
	}
}

// The registry is bookkeeping: failing to write it costs the installer a
// clone, which is said, and never the marker the person asked for.
func TestARegistryWriteFailureDoesNotFailTheInit(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes through a read-only directory")
	}
	root := markerRepo(t)
	t.Chdir(root)
	ro := t.TempDir()
	if err := os.Chmod(ro, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(ro, 0o700) })
	t.Setenv("ANTLER_STATE", filepath.Join(ro, "state", "seen.json"))

	_, errb, code := runAntler(t, "--for", "org:example", "context", "--init")
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errb)
	}
	if got := readMarkerFor(t, filepath.Join(root, ".antler.json")); got != "org:example" {
		t.Fatalf("marker records %q", got)
	}
	if !strings.Contains(errb, "could not record") || !strings.Contains(errb, "./install.sh") {
		t.Fatalf("stderr does not say the clone went unrecorded:\n%s", errb)
	}
}

// A .atl.json -- the pin's name before the tool was antler -- pins nothing:
// --init beside one writes .antler.json, the only name it reads or writes,
// and records the clone.
func TestContextInitBesideAnOldNamedMarkerWritesTheMarker(t *testing.T) {
	root := markerRepo(t)
	t.Chdir(root)
	if err := os.WriteFile(filepath.Join(root, ".atl.json"), []byte(`{"for": "org:example"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	out, errb, code := runAntler(t, "--for", "org:example", "context", "--init")
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errb)
	}
	if strings.Contains(out, "already pinned") {
		t.Fatalf(".atl.json short-circuited the write:\n%s", out)
	}
	if got := readMarkerFor(t, filepath.Join(root, ".antler.json")); got != "org:example" {
		t.Fatalf("marker records %q", got)
	}
	if got := recordedPins(t); !slices.Equal(got, []string{root}) {
		t.Fatalf("recorded %q, want %s", got, root)
	}
}

// --force asked for the write, so the same selection is rewritten in the
// canonical form rather than reported as already pinned.
func TestContextInitForceWithTheSameSelectionRewrites(t *testing.T) {
	root := markerRepo(t)
	t.Chdir(root)
	marker := filepath.Join(root, ".antler.json")
	handWritten := `{"for": "org:example"}`
	if err := os.WriteFile(marker, []byte(handWritten), 0o600); err != nil {
		t.Fatal(err)
	}
	out, errb, code := runAntler(t, "--for", "org:example", "context", "--init", "--force")
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errb)
	}
	if !strings.Contains(out, "wrote "+marker) {
		t.Fatalf("--force did not write:\n%s", out)
	}
	if after, _ := os.ReadFile(marker); string(after) == handWritten {
		t.Fatal("--force left the marker's bytes untouched")
	}
	if got := recordedPins(t); !slices.Equal(got, []string{root}) {
		t.Fatalf("recorded %q, want %s", got, root)
	}
}

// Final review, finding 7: the registry's failure lines name the clone's
// directory, which is whatever the person cloned into -- shown escaped like
// every other echoed value, so an invisible or reordering rune in a
// directory name cannot disguise which clone went unrecorded.
func TestTheRegistryFailureLinesShowTheDirectoryEscaped(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes through a read-only directory")
	}
	base := markerRepo(t)
	odd := filepath.Join(base, "odd‮name")
	if err := os.MkdirAll(odd, 0o700); err != nil {
		t.Fatal(err)
	}
	markerGit(t, odd, "init", "-q")
	t.Chdir(odd)
	ro := t.TempDir()
	if err := os.Chmod(ro, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(ro, 0o700) })
	t.Setenv("ANTLER_STATE", filepath.Join(ro, "state", "seen.json"))

	_, errb, code := runAntler(t, "--for", "org:example", "context", "--init")
	if code != 0 || !strings.Contains(errb, "could not record "+config.ShowValue(odd)) || strings.Contains(errb, "‮") {
		t.Fatalf("init: exit %d, stderr: %q", code, errb)
	}
	// An unreadable registry: a directory where the file belongs.
	state := t.TempDir()
	if err := os.MkdirAll(filepath.Join(state, "pins.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTLER_STATE", filepath.Join(state, "seen.json"))
	_, errb, _ = runAntler(t, "context", "--clear")
	if !strings.Contains(errb, "could not forget "+config.ShowValue(odd)) || strings.Contains(errb, "‮") {
		t.Fatalf("clear: stderr: %q", errb)
	}
}
