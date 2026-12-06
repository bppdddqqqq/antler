package pack

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/bppdddqqqq/antler/internal/write"
)

// The swap (ruling 12) is two renames inside packs/, which is one
// filesystem, so neither can half-happen: live -> .old-<name>-<nanos>, then
// stage -> live.
//
// An .old- directory means exactly one thing: a complete copy retired
// mid-swap, which Recover may put back. Anything on its way to deletion --
// the old copy once the swap has succeeded, a removed pack -- is renamed to
// .trash-<name>-<nanos> first, atomically, and only then deleted. Otherwise
// a deletion interrupted part-way would leave an .old- that Recover restores
// as a half-empty pack, or bring back a pack the person removed.
//
// An .old- beside a live copy can only come from a swap that finished --
// a crash between stage -> live and the trash rename, or a trash rename
// whose error Swap discards -- so it is never a copy to restore, and
// Recover and Remove send it to trash.
//
// There is no lock -- two pack commands run at once by one person are out
// of scope -- and nothing to journal: the names on disk are the state. A
// directory whose name starts with '.' is never read as a pack (ruling 4),
// so a stage or an old copy left by a crash is inert until Recover deals
// with it.

const (
	stagePrefix = ".stage-"
	oldPrefix   = ".old-"
	trashPrefix = ".trash-"
	// staleStage is how old a stage must be before Recover clears it: older
	// than any install still running, young enough that a crash's leftovers
	// do not pile up.
	staleStage = time.Hour
)

// Stage makes a fresh empty directory under root for one install
// (".stage-<rand>"), creating root 0700 first. It is beside the live copies
// so the swap is a rename, never a copy across filesystems.
func Stage(root string) (string, error) {
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", err
	}
	return os.MkdirTemp(root, stagePrefix)
}

// oldName is where a live copy goes while it is replaced or removed. The
// suffix is digits only, which is what lets Recover tell a-pack's old copy
// from a-pack-x's.
func oldName(name string) string {
	return fmt.Sprintf("%s%s-%d", oldPrefix, name, time.Now().UnixNano())
}

// trash renames dir to root/.trash-<name>-<nanos> and deletes it. The rename
// is the commit point: from then on nothing reads it and Recover never
// restores it, so a RemoveAll that stops part-way leaves only litter, which
// the next Recover clears.
func trash(root, name, dir string) (string, error) {
	t := filepath.Join(root, fmt.Sprintf("%s%s-%d", trashPrefix, name, time.Now().UnixNano()))
	if err := os.Rename(dir, t); err != nil {
		return "", err
	}
	return t, os.RemoveAll(t)
}

// Swap replaces root/name with staged under the approval (ruling 12).
//
// If the second rename fails the first is undone, and the old copy is
// removed only once the new one is in place. Under --dry-run nothing moves,
// and the stage is the caller's to remove either way.
func Swap(a write.Approval, g write.Gate, root, name, staged string) error {
	if err := CheckName(name); err != nil {
		return err
	}
	live := filepath.Join(root, name)
	return write.Local(a, g, func() error {
		old := ""
		if _, err := os.Lstat(live); err == nil {
			old = filepath.Join(root, oldName(name))
			if err := os.Rename(live, old); err != nil {
				return err
			}
		}
		if err := os.Rename(staged, live); err != nil {
			if old != "" {
				if rerr := os.Rename(old, live); rerr != nil {
					return fmt.Errorf("%v; and putting the old copy back failed: %v (it is at %s)", err, rerr, old)
				}
			}
			return err
		}
		if old != "" {
			// Best effort: the new copy is in place, so the old one is
			// trash. Whatever is left is cleared by the next Recover.
			_, _ = trash(root, name, old)
		}
		return nil
	})
}

// Remove deletes root/name under the approval: rename to .trash-, then
// RemoveAll. The rename is the commit point -- the pack is gone at once, and
// a deletion interrupted after it leaves trash Recover clears, never a copy
// it would restore.
func Remove(a write.Approval, g write.Gate, root, name string) error {
	if err := CheckName(name); err != nil {
		return err
	}
	live := filepath.Join(root, name)
	// Before the gate, so --dry-run says so too rather than "nothing was
	// changed" about a pack that was never there.
	if _, err := os.Lstat(live); errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("pack %s is not installed", name)
	} else if err != nil {
		return err
	}
	return write.Local(a, g, func() error {
		// First, so a crashed swap's .old- cannot outlive the pack and be
		// restored by the next Recover as though the remove never ran.
		if err := trashOldCopies(root, name); err != nil {
			return err
		}
		t, err := trash(root, name, live)
		if t == "" {
			return err
		}
		if err != nil {
			return fmt.Errorf("pack %s is removed, but its files could not all be deleted: %v (they are at %s)", name, err, t)
		}
		return nil
	})
}

// Recover restores root/name from its newest .old-<name>-* when root/name is
// absent, and clears stale .stage-* older than an hour and every .trash-*.
// restored says whether it put one back.
//
// Review Focus 3: a crash between Swap's two renames leaves no live copy and
// one old one, and the next pack command for that name must find the pack
// still installed rather than report it gone with its organisations. With a
// live copy present nothing is restored, and every .old- of name is trash
// (see the top of this file); after a restore, so are the older ones.
func Recover(root, name string) (restored bool, err error) {
	if err := CheckName(name); err != nil {
		return false, err
	}
	list, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	clearLeftovers(root, list)

	live := filepath.Join(root, name)
	if _, err := os.Lstat(live); err == nil {
		return false, trashOldCopies(root, name)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	newest := newestOldCopy(list, name)
	if newest == "" {
		return false, nil
	}
	if err := os.Rename(filepath.Join(root, newest), live); err != nil {
		return false, err
	}
	return true, trashOldCopies(root, name)
}

// newestOldCopy is the newest of name's .old- copies in list, "" for none.
// Newest by the suffix, which is when the copy was retired: a directory's
// mtime is when its entries last changed, which says nothing about which
// swap it came from.
func newestOldCopy(list []fs.DirEntry, name string) string {
	var newest string
	var newestNanos int64
	for _, e := range list {
		nanos, ok := oldCopyOf(e.Name(), name)
		if !ok || !e.IsDir() {
			continue
		}
		if newest == "" || nanos > newestNanos {
			newest, newestNanos = e.Name(), nanos
		}
	}
	return newest
}

// trashOldCopies sends every .old- copy of name under root to trash. The
// rename to .trash- is what must succeed, since that is what stops a copy
// being restored; a delete that stops part-way is only litter.
func trashOldCopies(root, name string) error {
	list, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	for _, e := range list {
		if _, ok := oldCopyOf(e.Name(), name); !ok || !e.IsDir() {
			continue
		}
		if t, err := trash(root, name, filepath.Join(root, e.Name())); t == "" {
			return err
		}
	}
	return nil
}

// oldCopyOf reports whether entry is one of name's old copies, and its
// suffix. The suffix must be all digits, so a-pack's search never takes
// .old-a-pack-x-<n>, which belongs to a-pack-x.
func oldCopyOf(entry, name string) (int64, bool) {
	rest, ok := strings.CutPrefix(entry, oldPrefix+name+"-")
	if !ok || rest == "" {
		return 0, false
	}
	n, err := strconv.ParseInt(rest, 10, 64)
	if err != nil || n < 0 || strconv.FormatInt(n, 10) != rest {
		return 0, false
	}
	return n, true
}

// clearLeftovers removes every .trash-* in list, and each .stage-* older
// than staleStage. Best effort: neither is ever read, so one that will not
// go costs disk and nothing else. Trash goes whatever its age -- it was
// committed to deletion when it was named.
func clearLeftovers(root string, list []fs.DirEntry) {
	for _, e := range list {
		if !e.IsDir() {
			continue
		}
		switch {
		case strings.HasPrefix(e.Name(), trashPrefix):
		case strings.HasPrefix(e.Name(), stagePrefix):
			info, err := e.Info()
			if err != nil || time.Since(info.ModTime()) < staleStage {
				continue
			}
		default:
			continue
		}
		_ = os.RemoveAll(filepath.Join(root, e.Name()))
	}
}
