package jira

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// nameMax is the longest single path component a filesystem will take.
const nameMax = 255

// SafeFilename reduces a server-supplied filename to one ordinary path
// component.
//
// This is untrusted input. Jira stores whatever the uploader's client sent, so
// it can carry a directory part with either separator, be ".." on its own, be
// empty, hold control characters, or be longer than the filesystem allows --
// Jira will happily store "..\..\.ssh\authorized_keys" as a filename, and
// joining that to a path lands wherever it says. The job is a safe component,
// not a pretty name.
func SafeFilename(name, fallback string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	var b strings.Builder
	for _, r := range name {
		if r >= ' ' && r != 0x7f {
			b.WriteRune(r)
		}
	}
	name = strings.TrimSpace(b.String())
	if name == "" || name == "." || name == ".." {
		return fallback
	}
	if len(name) > nameMax {
		ext := filepath.Ext(name)
		root := strings.TrimSuffix(name, ext)
		if len(ext) > 16 {
			// A long tail after a dot is not an extension, it is just more name.
			root, ext = name, ""
		}
		room := nameMax - len(ext)
		if room < 0 {
			room = 0
		}
		// Cut on bytes, then drop a half-character the cut may have split.
		cut := []byte(root)
		if len(cut) > room {
			cut = cut[:room]
		}
		name = strings.ToValidUTF8(string(cut), "") + ext
	}
	return name
}

// AttachRoot is where downloaded attachments land, and the only place they
// can: a folder of the system's temporary directory, on every OS. Never the
// working directory -- ticket content must not end up inside a work clone by
// accident -- and not the cache either: fetching an attachment is a read, and
// what it leaves behind is a scratch copy the system may clear, not something
// antler keeps.
//
// There is no flag to put a download anywhere else (B1). A caller able to
// choose the folder could be an agent steered by ticket text, and an
// attachment named .zshrc fetched into ~ replaces the person's shell setup.
func AttachRoot() string {
	dir, _ := attachRootHere()
	return dir
}

// AttachDir is where an issue's attachments land.
func AttachDir(key string) string {
	return filepath.Join(AttachRoot(), strings.ToUpper(SafeFilename(key, "issue")))
}

func attachRootHere() (dir, via string) {
	return attachRoot(os.TempDir(), os.Getuid())
}

// attachRoot picks the folder, and names the variable that put it there so a
// refusal can say which one to change.
//
// The uid in the name is what keeps two accounts apart where the temp
// directory is shared. On Linux /tmp is, so the name is one another account
// can predict and make first (B2) -- which PrepareAttachDir answers by
// refusing a folder it does not own, or that others may write into, rather
// than by going somewhere else. macOS gives each account its own $TMPDIR.
//
// Not $XDG_RUNTIME_DIR on Linux, though it is per-user and 0700 by contract:
// the XDG spec says applications should not place larger files there, it is
// usually a RAM-backed tmpfs of limited size, and nothing clears it until
// logout. Downloads are up to 100 MiB a file and --all multiplies that, so a
// few runs could fill it and break other programs' sockets in the session.
func attachRoot(tempDir string, uid int) (dir, via string) {
	name := "antler-attachments"
	if uid >= 0 {
		name += "-" + strconv.Itoa(uid)
	}
	return filepath.Join(tempDir, name), "TMPDIR"
}

// PrepareAttachDir makes dir -- AttachRoot, or a folder directly in it --
// ready to download into, and refuses it when it is not one only this account
// controls: the root first, then dir. What is absent is made 0700; what is
// there must be a real folder, not a link to one, owned by this account and
// writable by nobody else. Anything less lets another account plant a name in
// it for the download to be written through, so it is refused by name, with
// what to do about it, rather than repaired: what was planted may already be
// inside.
func PrepareAttachDir(dir string) error {
	root, via := attachRootHere()
	dirs := []string{root}
	if dir != root {
		if filepath.Dir(dir) != root {
			return fmt.Errorf("%s is not a folder antler downloads into (those are in %s)", dir, root)
		}
		dirs = append(dirs, dir)
	}
	for _, d := range dirs {
		if err := ensurePrivateDir(d, os.Getuid(), via); err != nil {
			return err
		}
	}
	return nil
}

// ensurePrivateDir makes dir when it is absent and then checks what is there,
// as uid. Mkdir rather than MkdirAll: the folder it goes in is the system's
// own or one this check has already passed, and a link at dir makes Mkdir
// fail rather than follow it.
func ensurePrivateDir(dir string, uid int, via string) error {
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("cannot create %s: %v", dir, err)
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("cannot read %s: %v", dir, err)
	}
	if fi.Mode()&fs.ModeSymlink != 0 {
		return fmt.Errorf("%s is a symbolic link, so antler will not download into it: it could point anywhere. "+
			"Remove the link and run the command again", dir)
	}
	if !fi.IsDir() {
		return fmt.Errorf("%s is not a folder, so antler cannot download into it. "+
			"Remove it and run the command again", dir)
	}
	return checkOwnerAndMode(dir, fi, uid, via)
}
