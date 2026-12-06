package pack

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/bppdddqqqq/antler/internal/write"
)

// approved is a gate under --yes (or --dry-run) and the approval it mints,
// through Confirm, the way a command gets one.
func approved(t *testing.T, dryRun bool) (write.Approval, write.Gate, *bytes.Buffer) {
	t.Helper()
	var out bytes.Buffer
	g := write.Gate{Yes: !dryRun, DryRun: dryRun, Stdout: &out}
	a, err := write.Confirm(g, "  s")
	if err != nil {
		t.Fatal(err)
	}
	return a, g, &out
}

// names lists root's entries, sorted.
func names(t *testing.T, root string) []string {
	t.Helper()
	list, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, 0, len(list))
	for _, e := range list {
		out = append(out, e.Name())
	}
	sort.Strings(out)
	return out
}

func put(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// liveAndStage is root with a live a-pack saying "old" and a stage saying
// "new".
func liveAndStage(t *testing.T) (root, stage string) {
	t.Helper()
	root = filepath.Join(t.TempDir(), "packs")
	put(t, filepath.Join(root, "a-pack", "v"), "old")
	stage, err := Stage(root)
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(stage, "v"), "new")
	return root, stage
}

func TestStageMakesAFreshHiddenDirectoryUnderAPrivateRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "packs")
	stage, err := Stage(root)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(stage) != root || !strings.HasPrefix(filepath.Base(stage), ".stage-") {
		t.Fatalf("stage = %s, want %s/.stage-*", stage, root)
	}
	if st, err := os.Stat(root); err != nil || st.Mode().Perm() != 0o700 {
		t.Fatalf("root mode = %v (%v), want 0700", st.Mode().Perm(), err)
	}
	if list := names(t, stage); len(list) != 0 {
		t.Fatalf("stage holds %v", list)
	}
}

func TestSwapReplacesTheLiveCopyAndRemovesTheOld(t *testing.T) {
	root, stage := liveAndStage(t)
	a, g, out := approved(t, false)
	if err := Swap(a, g, root, "a-pack", stage); err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(root, "a-pack", "v")); got != "new" {
		t.Fatalf("live copy says %q, want new", got)
	}
	if got := names(t, root); strings.Join(got, ",") != "a-pack" {
		t.Fatalf("root holds %v, want only a-pack", got)
	}
	if !strings.Contains(out.String(), "--yes given; done.") {
		t.Fatalf("got %q", out.String())
	}
}

func TestSwapIntoAnEmptyRootNeedsNoOldCopy(t *testing.T) {
	root := filepath.Join(t.TempDir(), "packs")
	stage, err := Stage(root)
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(stage, "v"), "new")
	a, g, _ := approved(t, false)
	if err := Swap(a, g, root, "a-pack", stage); err != nil {
		t.Fatal(err)
	}
	if got := names(t, root); strings.Join(got, ",") != "a-pack" {
		t.Fatalf("root holds %v, want only a-pack", got)
	}
}

func TestSwapUnderDryRunLeavesTheLiveCopyAndRemovesNothing(t *testing.T) {
	root, stage := liveAndStage(t)
	a, g, _ := approved(t, true)
	if err := Swap(a, g, root, "a-pack", stage); err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(root, "a-pack", "v")); got != "old" {
		t.Fatalf("live copy says %q, want old", got)
	}
	// The stage is the caller's to remove; Swap left it where it was.
	if got := names(t, root); strings.Join(got, ",") != filepath.Base(stage)+",a-pack" {
		t.Fatalf("root holds %v", got)
	}
}

func TestSwapRefusesTheZeroApproval(t *testing.T) {
	root, stage := liveAndStage(t)
	_, g, _ := approved(t, false)
	if err := Swap(write.Approval{}, g, root, "a-pack", stage); !errors.Is(err, write.ErrUnconfirmed) {
		t.Fatalf("got %v, want ErrUnconfirmed", err)
	}
	if got := read(t, filepath.Join(root, "a-pack", "v")); got != "old" {
		t.Fatalf("live copy says %q, want old", got)
	}
}

// Ruling 12: the first rename is undone when the second fails, so a failed
// swap leaves the pack exactly as it was.
func TestASwapWhoseSecondRenameFailsPutsTheOldCopyBack(t *testing.T) {
	root, stage := liveAndStage(t)
	if err := os.RemoveAll(stage); err != nil {
		t.Fatal(err)
	}
	a, g, out := approved(t, false)
	if err := Swap(a, g, root, "a-pack", stage); err == nil {
		t.Fatal("a swap from a stage that is gone succeeded")
	}
	if got := read(t, filepath.Join(root, "a-pack", "v")); got != "old" {
		t.Fatalf("live copy says %q, want old", got)
	}
	if got := names(t, root); strings.Join(got, ",") != "a-pack" {
		t.Fatalf("root holds %v, want only a-pack", got)
	}
	if strings.Contains(out.String(), "done.") {
		t.Fatalf("a failed swap said done: %q", out.String())
	}
}

func TestSwapRefusesANameThatIsNotAPacks(t *testing.T) {
	root, stage := liveAndStage(t)
	a, g, _ := approved(t, false)
	for _, name := range []string{"../x", ".old-a-pack-1", "", "Upper"} {
		if err := Swap(a, g, root, name, stage); err == nil {
			t.Errorf("Swap accepted the name %q", name)
		}
	}
}

func setMtime(t *testing.T, path string, at time.Time) {
	t.Helper()
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

// Review Focus 3: a crash between the two renames leaves no live copy, and
// the next pack command must put the newest old one back rather than say the
// pack is not installed and lose its organisations.
func TestAMissingLiveCopyIsRestoredFromTheOldOne(t *testing.T) {
	root := filepath.Join(t.TempDir(), "packs")
	put(t, filepath.Join(root, ".old-a-pack-1", "v"), "older")
	put(t, filepath.Join(root, ".old-a-pack-2", "v"), "newer")
	// Another pack's old copy, whose name a-pack is a prefix of.
	put(t, filepath.Join(root, ".old-a-pack-x-3", "v"), "someone else's")
	// The suffix says when a copy was retired; mtime says when its entries
	// last changed, so the older copy is given the newer mtime here.
	now := time.Now()
	setMtime(t, filepath.Join(root, ".old-a-pack-1"), now)
	setMtime(t, filepath.Join(root, ".old-a-pack-2"), now.Add(-time.Hour))
	setMtime(t, filepath.Join(root, ".old-a-pack-x-3"), now)

	restored, err := Recover(root, "a-pack")
	if err != nil {
		t.Fatal(err)
	}
	if !restored {
		t.Fatal("Recover reported nothing restored")
	}
	if got := read(t, filepath.Join(root, "a-pack", "v")); got != "newer" {
		t.Fatalf("restored %q, want the newer old copy", got)
	}
	// The older copy is trash now (and cleared); a-pack-x's is not a-pack's.
	if got := names(t, root); strings.Join(got, ",") != ".old-a-pack-x-3,a-pack" {
		t.Fatalf("root holds %v, want the older copy gone and a-pack-x's kept", got)
	}

	// Now the live copy is there: nothing to do, and nothing touched.
	before := names(t, root)
	restored, err = Recover(root, "a-pack")
	if err != nil || restored {
		t.Fatalf("Recover with a live copy = %v, %v; want false, nil", restored, err)
	}
	if after := names(t, root); strings.Join(after, ",") != strings.Join(before, ",") {
		t.Fatalf("root changed from %v to %v", before, after)
	}
	if got := read(t, filepath.Join(root, "a-pack", "v")); got != "newer" {
		t.Fatalf("live copy now says %q", got)
	}
}

func TestRecoverWithNothingToRestoreIsNotAnError(t *testing.T) {
	restored, err := Recover(filepath.Join(t.TempDir(), "packs"), "a-pack")
	if err != nil || restored {
		t.Fatalf("got %v, %v; want false, nil", restored, err)
	}
}

// A stage is an install that never finished; one an hour old belongs to no
// command still running.
func TestRecoverClearsOnlyStaleStages(t *testing.T) {
	root := filepath.Join(t.TempDir(), "packs")
	put(t, filepath.Join(root, "a-pack", "v"), "live")
	put(t, filepath.Join(root, ".stage-old", "v"), "x")
	put(t, filepath.Join(root, ".stage-new", "v"), "x")
	setMtime(t, filepath.Join(root, ".stage-old"), time.Now().Add(-2*time.Hour))
	if _, err := Recover(root, "a-pack"); err != nil {
		t.Fatal(err)
	}
	if got := names(t, root); strings.Join(got, ",") != ".stage-new,a-pack" {
		t.Fatalf("root holds %v, want the fresh stage and the pack", got)
	}
}

func TestRemoveTakesTheWholeDirectory(t *testing.T) {
	root := filepath.Join(t.TempDir(), "packs")
	put(t, filepath.Join(root, "a-pack", "profiles", "p.json"), "{}")
	put(t, filepath.Join(root, "b-pack", "v"), "stays")

	a, g, _ := approved(t, true)
	if err := Remove(a, g, root, "a-pack"); err != nil {
		t.Fatal(err)
	}
	if got := names(t, root); strings.Join(got, ",") != "a-pack,b-pack" {
		t.Fatalf("--dry-run removed something: %v", got)
	}

	a, g, out := approved(t, false)
	if err := Remove(a, g, root, "a-pack"); err != nil {
		t.Fatal(err)
	}
	if got := names(t, root); strings.Join(got, ",") != "b-pack" {
		t.Fatalf("root holds %v, want only b-pack", got)
	}
	if !strings.Contains(out.String(), "--yes given; done.") {
		t.Fatalf("got %q", out.String())
	}
	if err := Remove(a, g, root, "a-pack"); err == nil || !strings.Contains(err.Error(), "not installed") {
		t.Fatalf("removing a pack that is gone: %v", err)
	}
	if err := Remove(write.Approval{}, g, root, "b-pack"); !errors.Is(err, write.ErrUnconfirmed) {
		t.Fatalf("got %v, want ErrUnconfirmed", err)
	}
}

// A Remove interrupted while deleting leaves part of the pack under
// .trash-: the person asked for it gone, so it is cleared, never restored.
func TestAnInterruptedRemoveIsClearedNotRestored(t *testing.T) {
	root := filepath.Join(t.TempDir(), "packs")
	put(t, filepath.Join(root, ".trash-a-pack-5", "antler-pack.json"), "{}")
	restored, err := Recover(root, "a-pack")
	if err != nil || restored {
		t.Fatalf("Recover = %v, %v; want false, nil", restored, err)
	}
	if got := names(t, root); len(got) != 0 {
		t.Fatalf("root holds %v, want the trash cleared", got)
	}
}

// What Swap's cleanup could not delete is trash too, so a later remove does
// not leave it for Recover to bring back, and a later add installs only
// what it staged.
func TestASwapsLeftoverIsNeverRestored(t *testing.T) {
	root, stage := liveAndStage(t)
	a, g, _ := approved(t, false)
	if err := Swap(a, g, root, "a-pack", stage); err != nil {
		t.Fatal(err)
	}
	for _, n := range names(t, root) {
		if strings.HasPrefix(n, ".old-") {
			t.Fatalf("a finished swap left %s, which Recover would restore", n)
		}
	}
	// As if the cleanup's delete had failed.
	put(t, filepath.Join(root, ".trash-a-pack-1", "v"), "old")

	if err := Remove(a, g, root, "a-pack"); err != nil {
		t.Fatal(err)
	}
	if restored, err := Recover(root, "a-pack"); err != nil || restored {
		t.Fatalf("Recover after a remove = %v, %v; want false, nil", restored, err)
	}
	if got := names(t, root); len(got) != 0 {
		t.Fatalf("root holds %v after remove and recover", got)
	}

	next, err := Stage(root)
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(next, "v"), "newest")
	if err := Swap(a, g, root, "a-pack", next); err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(root, "a-pack", "v")); got != "newest" {
		t.Fatalf("live copy says %q", got)
	}
	if got := names(t, root); strings.Join(got, ",") != "a-pack" {
		t.Fatalf("root holds %v", got)
	}
}

// An .old- beside a live copy is from a swap that finished -- a crash before
// its cleanup -- so it is never restored: Recover trashes it, and a remove
// after it cannot leave the pack to come back.
func TestAnOldCopyBesideALiveOneIsTrashedNotKept(t *testing.T) {
	root := filepath.Join(t.TempDir(), "packs")
	put(t, filepath.Join(root, "a-pack", "v"), "live")
	put(t, filepath.Join(root, ".old-a-pack-7", "v"), "finished swap's")
	restored, err := Recover(root, "a-pack")
	if err != nil || restored {
		t.Fatalf("Recover = %v, %v; want false, nil", restored, err)
	}
	if got := names(t, root); strings.Join(got, ",") != "a-pack" {
		t.Fatalf("root holds %v, want the old copy trashed", got)
	}

	put(t, filepath.Join(root, ".old-a-pack-8", "v"), "another")
	a, g, _ := approved(t, false)
	if err := Remove(a, g, root, "a-pack"); err != nil {
		t.Fatal(err)
	}
	if restored, err := Recover(root, "a-pack"); err != nil || restored {
		t.Fatalf("Recover after a remove = %v, %v; want false, nil", restored, err)
	}
	if got := names(t, root); len(got) != 0 {
		t.Fatalf("root holds %v; the removed pack could come back", got)
	}
}
