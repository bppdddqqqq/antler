package jira

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// isolateAttachRoot points the download folder at a fresh temporary directory
// for one test and returns where it now is.
func isolateAttachRoot(t *testing.T) string {
	t.Helper()
	t.Setenv("TMPDIR", t.TempDir())
	return AttachRoot()
}

// The folder is a uid-named one in the temp directory on every OS. On Linux
// it used to be $XDG_RUNTIME_DIR/antler-attachments whenever that was set,
// which the XDG spec reserves for small files -- usually a RAM-backed tmpfs a
// few --all downloads could fill (M4, phase 1-2 review). A Linux /tmp being
// shared (B2) is answered by PrepareAttachDir's owner and mode checks instead.
func TestAttachRootIsInTheTempDirOnEveryOS(t *testing.T) {
	tmp := t.TempDir()
	if got, via := attachRoot(tmp, 1000); got != filepath.Join(tmp, "antler-attachments-1000") || via != "TMPDIR" {
		t.Errorf("attachRoot = %q via %s, want %s via TMPDIR", got, via, filepath.Join(tmp, "antler-attachments-1000"))
	}
	t.Setenv("TMPDIR", tmp)
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	if got := AttachRoot(); filepath.Dir(got) != tmp {
		t.Errorf("AttachRoot = %q with XDG_RUNTIME_DIR set, want a folder of %s", got, tmp)
	}
}

// A link where the folder should be sends every download wherever it points.
// Refused at either level -- the root, or one issue's folder inside it -- and
// nothing is created through it.
func TestAttachmentDirRefusesASymlink(t *testing.T) {
	t.Run("the root", func(t *testing.T) {
		root := isolateAttachRoot(t)
		elsewhere := t.TempDir()
		if err := os.Symlink(elsewhere, root); err != nil {
			t.Skipf("cannot make a symbolic link here: %v", err)
		}
		err := PrepareAttachDir(AttachDir("PROJ-1"))
		if err == nil || !strings.Contains(err.Error(), root+" is a symbolic link") {
			t.Fatalf("err = %v, want %s refused as a symbolic link", err, root)
		}
		if entries, _ := os.ReadDir(elsewhere); len(entries) != 0 {
			t.Fatalf("made %d entries through the link", len(entries))
		}
	})
	t.Run("an issue's folder", func(t *testing.T) {
		root := isolateAttachRoot(t)
		if err := PrepareAttachDir(root); err != nil {
			t.Fatal(err)
		}
		elsewhere := t.TempDir()
		key := AttachDir("PROJ-1")
		if err := os.Symlink(elsewhere, key); err != nil {
			t.Skipf("cannot make a symbolic link here: %v", err)
		}
		err := PrepareAttachDir(key)
		if err == nil || !strings.Contains(err.Error(), key+" is a symbolic link") {
			t.Fatalf("err = %v, want %s refused as a symbolic link", err, key)
		}
	})
}

// A folder for a page sits beside an issue's, directly in the root; anything
// else is not a folder this check has looked at, and is refused rather than
// prepared half-way.
func TestPrepareAttachDirTakesOnlyTheRootOrAFolderInIt(t *testing.T) {
	root := isolateAttachRoot(t)
	if err := PrepareAttachDir(filepath.Join(root, "PROJ-1", "deeper")); err == nil {
		t.Fatal("a folder two levels down was prepared")
	}
	if err := PrepareAttachDir(t.TempDir()); err == nil {
		t.Fatal("a folder outside the root was prepared")
	}
}
