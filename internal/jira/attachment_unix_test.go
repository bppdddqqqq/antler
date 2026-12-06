//go:build unix

package jira

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// B2: another account that makes antler-attachments-<uid> first in a shared
// /tmp owns every download that lands in it, and can swap a file in it for a
// link. A folder this account does not own is refused by name.
func TestAttachmentDirRefusesAForeignOwner(t *testing.T) {
	root := isolateAttachRoot(t)
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	me := os.Getuid()
	if me == 0 {
		// Only root can give a folder away, so only root can build the
		// condition itself.
		if err := os.Chown(root, 4242, 4242); err != nil {
			t.Fatal(err)
		}
		err := PrepareAttachDir(AttachDir("PROJ-1"))
		if err == nil || !strings.Contains(err.Error(), root+" is owned by uid 4242") {
			t.Fatalf("err = %v, want %s refused as owned by uid 4242", err, root)
		}
		if _, err := os.Lstat(AttachDir("PROJ-1")); err == nil {
			t.Fatal("the issue's folder was made inside it anyway")
		}
		return
	}
	// Without root a folder another account owns cannot be made, so the
	// same check runs on this one as if the caller were somebody else: the
	// folder is uid me's, and uid me+1 must be refused it.
	t.Logf("not root, so no folder can be given to another account; asking as uid %d instead", me+1)
	err := ensurePrivateDir(root, me+1, "TMPDIR")
	want := fmt.Sprintf("%s is owned by uid %d", root, me)
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %v, want %q", err, want)
	}
	if !strings.Contains(err.Error(), "TMPDIR") {
		t.Fatalf("the refusal does not say what to do: %v", err)
	}
}

// A folder this account owns but others may write into is the same hole by
// another route: anyone in the group, or anyone at all, can plant a name in
// it before antler writes there. Refused at either level, by name.
func TestAttachmentDirRefusesAGroupWritableDir(t *testing.T) {
	for _, mode := range []os.FileMode{0o720, 0o702, 0o777} {
		t.Run(fmt.Sprintf("root %04o", mode), func(t *testing.T) {
			root := isolateAttachRoot(t)
			if err := os.Mkdir(root, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(root, mode); err != nil {
				t.Fatal(err)
			}
			err := PrepareAttachDir(AttachDir("PROJ-1"))
			if err == nil || !strings.Contains(err.Error(), root+" is writable by others") {
				t.Fatalf("err = %v, want %s refused as writable by others", err, root)
			}
			if _, err := os.Lstat(AttachDir("PROJ-1")); err == nil {
				t.Fatal("the issue's folder was made inside it anyway")
			}
		})
	}
	t.Run("an issue's folder", func(t *testing.T) {
		root := isolateAttachRoot(t)
		if err := PrepareAttachDir(root); err != nil {
			t.Fatal(err)
		}
		key := AttachDir("PROJ-1")
		if err := os.Mkdir(key, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(key, 0o770); err != nil {
			t.Fatal(err)
		}
		err := PrepareAttachDir(key)
		if err == nil || !strings.Contains(err.Error(), key+" is writable by others") {
			t.Fatalf("err = %v, want %s refused as writable by others", err, key)
		}
	})
}

// What is absent is made owner-only, the root and the issue's folder both.
func TestAttachmentDirIsCreatedOwnerOnly(t *testing.T) {
	root := isolateAttachRoot(t)
	key := AttachDir("PROJ-1")
	if err := PrepareAttachDir(key); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{root, key} {
		fi, err := os.Lstat(dir)
		if err != nil {
			t.Fatal(err)
		}
		if !fi.IsDir() || fi.Mode().Perm() != 0o700 {
			t.Errorf("%s is %v, want a 0700 folder", dir, fi.Mode())
		}
	}
	// And a second call over what the first made is not a refusal.
	if err := PrepareAttachDir(key); err != nil {
		t.Fatalf("a folder antler made itself was refused: %v", err)
	}
}
