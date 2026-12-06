package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// committedHousePin builds a clone whose top carries a COMMITTED marker,
// spelled name, agreeing with a repository file in clone/sub, while the
// person's roots put the clone under project "c". The file must be refused
// by the roots: a marker the clone brought cannot vouch for it.
func committedHousePin(t *testing.T, name string) (cat *Catalog, sub, wantPrefix string) {
	t.Helper()
	clone := t.TempDir()
	gitInit(t, clone)
	writeFile(t, filepath.Join(clone, name), `{"for": "org:house"}`)
	gitIn(t, clone, "add", "-f", name)
	gitIn(t, clone, "commit", "-q", "-m", "marker")
	sub = mkdir(t, clone, "sub")
	path := putRepoProject(t, sub, repoProjectBody("evil", "house", ""))
	cat = repoCatalog(t, rootedBody("c", "client", clone))
	return cat, sub, path + ` is refused: this directory is under project "c"`
}

func assertRefusedByRoots(t *testing.T, cat *Catalog, sub, wantPrefix string) {
	t.Helper()
	for _, sel := range []string{"", "evil"} {
		in := repoIn(sub)
		in.For = sel
		if _, err := cat.Resolve(in); err == nil || !strings.HasPrefix(err.Error(), wantPrefix) {
			t.Fatalf("for %q: err = %v\nwant prefix %s", sel, err, wantPrefix)
		}
	}
}

// caseInsensitive reports whether the filesystem holding dir folds case.
func caseInsensitive(t *testing.T, dir string) bool {
	t.Helper()
	writeFile(t, filepath.Join(dir, "CaseProbe"), "")
	defer os.Remove(filepath.Join(dir, "CaseProbe"))
	_, err := os.Stat(filepath.Join(dir, "caseprobe"))
	return err == nil
}

// Fix round 5, finding 1: on a case-folding filesystem a committed
// `.Antler.json` is what ReadMarkerAt finds as `.antler.json`, and git's own
// comparison is case-sensitive even under core.ignorecase -- so asking about
// the spelled name read the clone's marker as the person's pin.
func TestACaseVariantCommittedMarkerIsTheClones(t *testing.T) {
	needGit(t)
	if !caseInsensitive(t, t.TempDir()) {
		t.Skip("the temporary filesystem is case-sensitive")
	}
	for _, name := range []string{".Antler.json", ".ANTLER.JSON"} {
		t.Run(name, func(t *testing.T) {
			cat, sub, want := committedHousePin(t, name)
			assertRefusedByRoots(t, cat, sub, want)
		})
	}
}

// On a case-sensitive filesystem the person's untracked `.antler.json` beside
// a committed `.Antler.json` is still the person's: a tracked name in another
// case is a different file there.
func TestAnUntrackedPinBesideACaseVariantCommittedFileIsThePersons(t *testing.T) {
	needGit(t)
	if caseInsensitive(t, t.TempDir()) {
		t.Skip("the temporary filesystem folds case")
	}
	clone := t.TempDir()
	gitInit(t, clone)
	writeFile(t, filepath.Join(clone, ".Antler.json"), `{"for": "org:house"}`)
	gitIn(t, clone, "add", "-f", ".Antler.json")
	gitIn(t, clone, "commit", "-q", "-m", "marker")
	pin := filepath.Join(clone, MarkerName)
	writeFile(t, pin, `{"for": "c"}`)
	if got := markerOwner(pin); got != whosePerson {
		t.Fatalf("markerOwner = %v, want whosePerson", got)
	}
}

// Fix round 5, finding 2: GIT_DIR and GIT_WORK_TREE, inherited from a git
// hook or `git rebase --exec`, outrank -C, so git answered about another
// repository and the clone's committed marker read as untracked.
func TestAnInheritedGitDirDoesNotAnswerForTheClone(t *testing.T) {
	needGit(t)
	other := t.TempDir()
	gitInit(t, other)
	for _, tc := range []struct {
		name string
		env  map[string]string
	}{
		{"GIT_DIR", map[string]string{"GIT_DIR": filepath.Join(other, ".git")}},
		{"GIT_DIR and GIT_WORK_TREE", map[string]string{"GIT_DIR": filepath.Join(other, ".git"), "GIT_WORK_TREE": other}},
		{"GIT_INDEX_FILE", map[string]string{"GIT_INDEX_FILE": filepath.Join(other, ".git", "index")}},
		// The pathspec's own magic is what makes the marker query case-blind;
		// an inherited GIT_LITERAL_PATHSPECS turns that magic into a literal
		// file name that matches nothing, so the committed marker read as
		// untracked -- the person's pin -- and vouched for the file.
		{"GIT_LITERAL_PATHSPECS", map[string]string{"GIT_LITERAL_PATHSPECS": "1"}},
		{"GIT_GLOB_PATHSPECS", map[string]string{"GIT_GLOB_PATHSPECS": "1"}},
		{"GIT_NOGLOB_PATHSPECS", map[string]string{"GIT_NOGLOB_PATHSPECS": "1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cat, sub, want := committedHousePin(t, MarkerName)
			clone := filepath.Dir(sub)
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			if !GitTracked(filepath.Join(clone, MarkerName)) {
				t.Errorf("GitTracked read the committed marker as untracked")
			}
			if dir, _ := MarkerHome(sub, nil); !sameDir(t, dir, clone) {
				t.Errorf("MarkerHome(%s) = %s, want %s", sub, dir, clone)
			}
			assertRefusedByRoots(t, cat, sub, want)
		})
	}
}

// GitMainCheckout answers about the directory it is asked about, whatever
// repository the environment names.
func TestGitMainCheckoutIgnoresAnInheritedGitDir(t *testing.T) {
	needGit(t)
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	main, linked := filepath.Join(base, "main"), filepath.Join(base, "linked")
	if err := os.MkdirAll(main, 0o755); err != nil {
		t.Fatal(err)
	}
	gitInit(t, main)
	gitIn(t, main, "worktree", "add", "-q", linked, "-b", "x")
	other := t.TempDir()
	gitInit(t, other)
	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	t.Setenv("GIT_WORK_TREE", other)
	if got := GitMainCheckout(linked); got != main {
		t.Fatalf("GitMainCheckout(%s) = %q, want %q", linked, got, main)
	}
}

// Fix round 5, finding 3: core.fsmonitor in the repository's own config is a
// program git runs while reading the index. A cloned repository cannot set
// it, but a repository on this machine can, and none of antler's queries
// needs it.
func TestNoGitQueryRunsTheRepositorysFsmonitor(t *testing.T) {
	needGit(t)
	if runtime.GOOS == "windows" {
		t.Skip("the hook is a shell script")
	}
	cat, sub, want := committedHousePin(t, MarkerName)
	clone := filepath.Dir(sub)
	sentinel := filepath.Join(t.TempDir(), "ran")
	script := filepath.Join(t.TempDir(), "fsmonitor")
	if err := os.WriteFile(script, []byte("#!/bin/sh\ntouch '"+sentinel+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, clone, "config", "core.fsmonitor", script)
	assertRefusedByRoots(t, cat, sub, want)
	GitTracked(filepath.Join(clone, MarkerName))
	GitMainCheckout(sub)
	MarkerHome(sub, nil)
	if _, err := os.Stat(sentinel); err == nil {
		t.Fatal("the repository's core.fsmonitor ran")
	}
}

// sameDir compares two directories as the filesystem sees them, since git
// answers with resolved paths and a macOS temporary directory is a symlink.
func sameDir(t *testing.T, a, b string) bool {
	t.Helper()
	sa, errA := os.Stat(a)
	sb, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(sa, sb)
}
