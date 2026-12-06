package config

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func gitInit(t *testing.T, dir string) {
	t.Helper()
	for _, args := range [][]string{{"init", "-q"}, {"commit", "-q", "--allow-empty", "-m", "root"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid",
			"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

// A worktree's .git is a FILE pointing at the main repository's gitdir, and
// its exclude file lives under .git/worktrees/<name>/info/. Asking git where
// that is (rev-parse --git-path) is right for a clone, a worktree and a
// submodule alike; stat'ing ".git" is right for one of the three.
func TestTheMarkerIsExcludedInsideAWorktree(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	main := t.TempDir()
	gitInit(t, main)
	wt := filepath.Join(t.TempDir(), "wt")
	cmd := exec.Command("git", "worktree", "add", "-q", wt)
	cmd.Dir = main
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("worktree add: %v\n%s", err, out)
	}

	path, excluded, err := WriteMarker(wt, "example-project", false)
	if err != nil {
		t.Fatal(err)
	}
	if !excluded {
		t.Fatal("WriteMarker reported no exclusion inside a worktree")
	}
	status := exec.Command("git", "status", "--porcelain")
	status.Dir = wt
	status.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	out, _ := status.Output()
	if strings.Contains(string(out), MarkerName) {
		t.Fatalf("%s is visible to git status:\n%s", path, out)
	}
}

func TestTheMarkerIsExcludedInAPlainClone(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	dir := t.TempDir()
	gitInit(t, dir)
	if _, excluded, err := WriteMarker(dir, "example-project", false); err != nil || !excluded {
		t.Fatalf("excluded=%v err=%v", excluded, err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, ".git", "info", "exclude"))
	if !strings.Contains(string(raw), MarkerName+"\n") {
		t.Fatalf("exclude file does not name the marker:\n%s", raw)
	}
}

// Outside any repository there is nothing to exclude from, and the caller
// must be told so rather than told the opposite.
func TestOutsideARepositoryNothingIsExcludedAndItSaysSo(t *testing.T) {
	_, excluded, err := WriteMarker(t.TempDir(), "example-project", false)
	if err != nil {
		t.Fatal(err)
	}
	if excluded {
		t.Fatal("claimed an exclusion with no .git anywhere")
	}
}

// `for` is the field; `project` is its older spelling and still selects.
func TestAMarkerReadsForAndFallsBackToProject(t *testing.T) {
	for _, tc := range []struct{ body, want string }{
		{`{"for": "org:acme"}`, "org:acme"},
		{`{"project": "acme"}`, "acme"},
		{`{"for": "org:acme", "project": "other"}`, "org:acme"},
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, MarkerName), []byte(tc.body), 0o600); err != nil {
			t.Fatal(err)
		}
		m, err := FindMarker(dir)
		if err != nil || m == nil || m.Name() != tc.want {
			t.Fatalf("%s: marker %+v, %v; want %q", tc.body, m, err, tc.want)
		}
	}
}

func TestAMarkerMayNotCarryJenkins(t *testing.T) {
	dir := t.TempDir()
	body := `{"for": "org:acme", "settings": {"Jenkins": {"repos": {"r": {"branches": "a/b"}}}}}`
	if err := os.WriteFile(filepath.Join(dir, MarkerName), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := ReadMarkerAt(dir)
	if err == nil || m != nil || !strings.Contains(err.Error(), "jenkins") || !strings.Contains(err.Error(), "may not appear in a marker") {
		t.Fatalf("marker %+v, err %v; want a refusal naming jenkins", m, err)
	}
	// Other sections still read.
	if err := os.WriteFile(filepath.Join(dir, MarkerName), []byte(`{"for": "org:acme", "settings": {"jira": {}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if m, err := ReadMarkerAt(dir); err != nil || m == nil {
		t.Fatalf("a marker without jenkins refused: %v", err)
	}
}

// Both spellings disagreeing is a half-done hand edit: warned about on every
// run rather than refused, since a refusal would stop every command in the clone.
func TestAMarkerNamingBothSpellingsWarns(t *testing.T) {
	m := &Marker{For: "org:acme", Project: "other", Path: "/x/.antler.json"}
	w := MarkerWarnings(m, func(string) bool { return false }, TraceNone)
	if len(w) != 1 || !strings.Contains(w[0], `delete "project"`) {
		t.Fatalf("warnings = %q", w)
	}
	if w := MarkerWarnings(&Marker{For: "org:acme", Path: "/x"}, func(string) bool { return false }, TraceNone); len(w) != 0 {
		t.Fatalf("a clean marker warned: %q", w)
	}
}

// A line written by hand, anchored, already keeps the marker out of git
// status; --init must not add a second one beside it.
func TestAnAnchoredExcludeLineCounts(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	dir := t.TempDir()
	gitInit(t, dir)
	exclude := filepath.Join(dir, ".git", "info", "exclude")
	if err := os.WriteFile(exclude, []byte("/"+MarkerName+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, excluded, err := WriteMarker(dir, "org:acme", false); err != nil || !excluded {
		t.Fatalf("excluded=%v err=%v", excluded, err)
	}
	raw, _ := os.ReadFile(exclude)
	if strings.Count(string(raw), MarkerName) != 1 {
		t.Fatalf("exclude file:\n%s", raw)
	}
}

// ReadMarkerAt answers about one directory: a marker in the parent is the
// parent's, so a child asking for its own finds none.
func TestReadMarkerAtDoesNotWalkUp(t *testing.T) {
	parent := t.TempDir()
	child := filepath.Join(parent, "child")
	if err := os.MkdirAll(child, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(parent, MarkerName), []byte(`{"for": "org:example"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if m, err := ReadMarkerAt(child); err != nil || m != nil {
		t.Fatalf("from the child: marker=%+v err=%v, want none", m, err)
	}
	m, err := ReadMarkerAt(parent)
	if err != nil || m == nil {
		t.Fatalf("at the parent: marker=%+v err=%v", m, err)
	}
	if m.Name() != "org:example" || m.Path != filepath.Join(parent, MarkerName) || m.Dir != parent {
		t.Fatalf("read %+v", m)
	}
	if m, err := ReadMarkerAt(filepath.Join(parent, "gone")); err != nil || m != nil {
		t.Fatalf("a missing directory: marker=%+v err=%v, want none", m, err)
	}
}

// Under a tracked organisation a committed marker is allowed (ruling 12), so
// the "is tracked by git" warning is for none alone -- given exactly as
// before there.
func TestATrackedMarkerIsOnlyWarnedAboutUnderNone(t *testing.T) {
	m := &Marker{For: "x", Path: "/clone/" + MarkerName}
	tracked := func(string) bool { return true }
	if w := MarkerWarnings(m, tracked, TraceTracked); len(w) != 0 {
		t.Errorf("under tracked: %q", w)
	}
	want := "/clone/" + MarkerName + " is tracked by git -- remove it from the index; it belongs in .git/info/exclude"
	for _, trace := range []string{TraceNone, ""} {
		if w := MarkerWarnings(m, tracked, trace); len(w) != 1 || w[0] != want {
			t.Errorf("under %q: %q, want [%q]", trace, w, want)
		}
	}
}

// Only an organisation's own profile declares trace. A marker is not a
// versioned document, and refusing would stop every command in the clone,
// so the key is warned about and ignored -- including under a case the
// decoder would match.
func TestAMarkersTraceKeyIsIgnoredWithAWarning(t *testing.T) {
	dir := t.TempDir()
	for _, key := range []string{"trace", "Trace"} {
		writeFile(t, filepath.Join(dir, MarkerName), `{"for": "x", "`+key+`": "tracked"}`)
		m, err := ReadMarkerAt(dir)
		if err != nil {
			t.Fatal(err)
		}
		want := filepath.Join(dir, MarkerName) + ` sets "trace", which is ignored: only an organisation's own profile declares it`
		w := MarkerWarnings(m, func(string) bool { return false }, TraceNone)
		if len(w) != 1 || w[0] != want {
			t.Errorf("%s: warnings = %q, want [%q]", key, w, want)
		}
	}
	// And it opts nothing in: the resolution's trace is the organisation's.
	writeFile(t, filepath.Join(dir, MarkerName), `{"for": "org:client", "trace": "tracked"}`)
	r, err := repoCatalog(t).Resolve(repoIn(dir))
	if err != nil {
		t.Fatal(err)
	}
	if r.Trace != TraceNone || len(warningsNaming(r, `sets "trace"`)) != 1 {
		t.Fatalf("trace %q, warnings %q", r.Trace, r.Warnings)
	}
}

// A marker is written only as a regular file. A repository can commit
// .antler.json as a symbolic link, and following it under --force would
// overwrite -- and for the tracked marker chmod 0644 -- whatever it points
// at; a dangling one passed the existence check and created its target.
func TestNeitherMarkerWriterFollowsASymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need privileges on Windows")
	}
	writers := map[string]func(dir string, force bool) error{
		"WriteMarker": func(dir string, force bool) error {
			_, _, err := WriteMarker(dir, "org:house", force)
			return err
		},
		"WriteTrackedMarker": func(dir string, force bool) error {
			_, _, err := WriteTrackedMarker(dir, "org:house", force)
			return err
		},
	}
	for name, write := range writers {
		for _, force := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s force=%v", name, force), func(t *testing.T) {
				// A link to a file elsewhere: refused, the target untouched.
				dir, elsewhere := t.TempDir(), t.TempDir()
				target := filepath.Join(elsewhere, "secret")
				if err := os.WriteFile(target, []byte("keep"), 0o600); err != nil {
					t.Fatal(err)
				}
				link := filepath.Join(dir, MarkerName)
				if err := os.Symlink(target, link); err != nil {
					t.Fatal(err)
				}
				err := write(dir, force)
				if err == nil || !strings.Contains(err.Error(), link+" is a symbolic link") {
					t.Fatalf("err = %v, want the link refused by name", err)
				}
				if raw, _ := os.ReadFile(target); string(raw) != "keep" {
					t.Fatalf("the target was overwritten: %q", raw)
				}
				if st, _ := os.Stat(target); st.Mode().Perm() != 0o600 {
					t.Fatalf("the target's mode changed to %v", st.Mode().Perm())
				}

				// A dangling link: refused, nothing created.
				dir = t.TempDir()
				missing := filepath.Join(t.TempDir(), "made")
				link = filepath.Join(dir, MarkerName)
				if err := os.Symlink(missing, link); err != nil {
					t.Fatal(err)
				}
				if err := write(dir, force); err == nil || !strings.Contains(err.Error(), "is a symbolic link") {
					t.Fatalf("err = %v, want the dangling link refused", err)
				}
				if _, err := os.Lstat(missing); err == nil {
					t.Fatal("writing through the dangling link created its target")
				}
			})
		}
	}
}

// A directory in the marker's place is refused by name, not left to a
// write error.
func TestAMarkerWriterRefusesADirectoryInItsPlace(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, MarkerName), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, force := range []bool{false, true} {
		if _, _, err := WriteTrackedMarker(dir, "org:house", force); err == nil || !strings.Contains(err.Error(), "is a directory") {
			t.Fatalf("force=%v: err = %v", force, err)
		}
		if _, _, err := WriteMarker(dir, "org:house", force); err == nil || !strings.Contains(err.Error(), "is a directory") {
			t.Fatalf("force=%v: err = %v", force, err)
		}
	}
}

// Final review, finding 8: plain --init writes a private marker, so --force
// over one --init --tracked wrote at 0644 narrows it back to 0600 rather
// than keeping the committable mode.
func TestAPlainInitNarrowsATrackedMarkersMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX modes")
	}
	dir := t.TempDir()
	path, _, err := WriteTrackedMarker(dir, "org:house", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := WriteMarker(dir, "org:house", true); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v, want 0600", st.Mode().Perm())
	}
}

// A marker with another name elsewhere -- a hard link -- is not overwritten
// under --force: the write would land in that other file too.
func TestNeitherMarkerWriterWritesThroughAHardLink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("hard links behave differently on Windows")
	}
	for name, write := range map[string]func(dir string) error{
		"WriteMarker":        func(dir string) error { _, _, err := WriteMarker(dir, "org:house", true); return err },
		"WriteTrackedMarker": func(dir string) error { _, _, err := WriteTrackedMarker(dir, "org:house", true); return err },
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			other := filepath.Join(t.TempDir(), "other")
			if err := os.WriteFile(other, []byte("keep"), 0o600); err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(dir, MarkerName)
			if err := os.Link(other, link); err != nil {
				t.Skipf("no hard links here: %v", err)
			}
			if err := write(dir); err == nil || !strings.Contains(err.Error(), link+" is a hard link") {
				t.Fatalf("err = %v", err)
			}
			if raw, _ := os.ReadFile(other); string(raw) != "keep" {
				t.Fatalf("the other name was overwritten: %q", raw)
			}
			if st, _ := os.Stat(other); st.Mode().Perm() != 0o600 {
				t.Fatalf("the other name's mode changed to %v", st.Mode().Perm())
			}
		})
	}
}
