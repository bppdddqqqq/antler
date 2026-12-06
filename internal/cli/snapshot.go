package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/state"
)

// snapshotName is hidden for the reason __write-commands and __classify are: it
// answers a program, so it has no place in the listing the root help goldens
// grade.
const snapshotName = "__snapshot"

const snapshotVersion = 1

type snapshotFile struct {
	From string `json:"from"`
	To   string `json:"to"`
	// SHA256 is the copy's digest, hex. A queue records it when the write is
	// queued and has `--verify` check it before the send, so a copy changed
	// after the person saw it fails the send instead of being sent.
	SHA256 string `json:"sha256"`
	// Text is the copy's content when it is valid UTF-8 with no NUL and at
	// most snapshotTextLimit bytes, and absent otherwise. A queue row for a
	// write with no dry run (`profile import`, `fields import`) shows it in
	// place of a preview, and reads it here rather than from the original so
	// what the person reads is what is installed.
	Text *string `json:"text,omitempty"`
}

// snapshotTextLimit bounds the text an answer carries: a profile or a field
// fragment is a few KiB, and a row is read by a person, not scrolled through.
const snapshotTextLimit = 64 << 10

type snapshotDoc struct {
	Version int            `json:"version"`
	Files   []snapshotFile `json:"files"`
}

// snapshotCommand copies the files a queued write will read into a directory
// of antler's own, so the file a person approved is the file that is sent.
//
// It exists because a queue cannot do that copy itself: a harness's file API
// caps the size and writes text, and running `cp` would put a program that is
// not antler on the queue's own rail.
//
// It is in __write-commands, as a local write: an agent that runs it can
// replace a queued write's copy, so the write guard must ask. The copies live
// in the state directory, not the cache: a pending write cannot be re-made
// from them once the original has changed, so clearing the cache must not
// take them. Each copy's digest is in the answer, and `--verify` checks it
// before a send: a copy changed after it was queued is refused, never sent.
func snapshotCommand(stdout io.Writer) *cobra.Command {
	var dir, remove, verify string
	cmd := &cobra.Command{
		Use:           snapshotName + " (--dir <name> -- <file>... | --verify <name> -- <sha256>=<copy>... | --remove <name>)",
		Hidden:        true,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			given := 0
			for _, f := range []string{"dir", "verify", "remove"} {
				if cmd.Flags().Changed(f) {
					given++
				}
			}
			switch {
			case given != 1:
				return errors.New("give exactly one of --dir, --verify and --remove")
			case cmd.Flags().Changed("remove"):
				if len(args) > 0 {
					return errors.New("--remove takes no files")
				}
				return snapshotRemove(remove)
			case cmd.Flags().Changed("verify"):
				return snapshotVerify(verify, args)
			}
			doc, err := snapshotCopy(dir, args)
			if err != nil {
				return err
			}
			return json.NewEncoder(stdout).Encode(doc)
		},
	}
	cmd.Flags().StringVar(&dir, "dir", "", "name of the directory under the queue's state to copy into")
	cmd.Flags().StringVar(&verify, "verify", "", "check that directory's copies still have these digests; exit non-zero otherwise")
	cmd.Flags().StringVar(&remove, "remove", "", "remove that directory; absent is success")
	return cmd
}

// snapshotRoot is where every copy lives. Absolute, because the answer is read
// by a process whose cwd is not antler's.
func snapshotRoot() (string, error) {
	return filepath.Abs(filepath.Join(state.Dir(), "queue"))
}

// snapshotVerify checks each `<sha256>=<copy>` pair: the copy is a regular
// file inside the named directory and its digest is the one recorded when the
// write was queued. Any mismatch is an error naming the copy, so the caller
// refuses the send. It reads only.
func snapshotVerify(name string, pairs []string) error {
	if err := snapshotDirName(name); err != nil {
		return err
	}
	if len(pairs) == 0 {
		return errors.New("no copies to verify")
	}
	root, err := snapshotRoot()
	if err != nil {
		return err
	}
	base := filepath.Join(root, name) + string(filepath.Separator)
	for _, p := range pairs {
		want, path, ok := strings.Cut(p, "=")
		if !ok || len(want) != sha256.Size*2 {
			return fmt.Errorf("%q is not <sha256>=<copy>", p)
		}
		if clean := filepath.Clean(path); clean != path || !strings.HasPrefix(path, base) {
			return fmt.Errorf("%s is not a copy in %s", path, name)
		}
		st, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if !st.Mode().IsRegular() {
			return fmt.Errorf("%s is not a regular file", path)
		}
		got, err := fileSHA256(path)
		if err != nil {
			return err
		}
		if !strings.EqualFold(got, want) {
			return fmt.Errorf("%s changed after it was queued", path)
		}
	}
	return nil
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// snapshotDirName refuses a name that is not one plain path element. The name
// is a program's, but it joins a path that is then removed recursively, so
// `..` or a separator would reach outside the queue's directory.
func snapshotDirName(name string) error {
	if name == "" || name == "." || strings.Contains(name, "..") ||
		strings.ContainsAny(name, `/\`) || strings.ContainsRune(name, 0) {
		return fmt.Errorf("%q is not a plain directory name", name)
	}
	return nil
}

func snapshotRemove(name string) error {
	if err := snapshotDirName(name); err != nil {
		return err
	}
	root, err := snapshotRoot()
	if err != nil {
		return err
	}
	return os.RemoveAll(filepath.Join(root, name))
}

func snapshotCopy(name string, files []string) (snapshotDoc, error) {
	doc := snapshotDoc{Version: snapshotVersion, Files: []snapshotFile{}}
	if err := snapshotDirName(name); err != nil {
		return doc, err
	}
	if len(files) == 0 {
		return doc, errors.New("no files to copy")
	}
	// Check every file before the first byte is copied, so a refusal leaves
	// nothing behind rather than a half-made snapshot.
	abs := make([]string, len(files))
	for i, f := range files {
		a, err := filepath.Abs(f)
		if err != nil {
			return doc, err
		}
		st, err := os.Stat(a)
		if err != nil {
			return doc, err
		}
		if !st.Mode().IsRegular() {
			return doc, fmt.Errorf("%s is not a regular file", f)
		}
		r, err := os.Open(a)
		if err != nil {
			return doc, err
		}
		r.Close()
		abs[i] = a
	}
	root, err := snapshotRoot()
	if err != nil {
		return doc, err
	}
	base := filepath.Join(root, name)
	_, baseAbsent := os.Stat(base)
	var made []string
	fail := func(err error) (snapshotDoc, error) {
		for _, d := range made {
			os.RemoveAll(d)
		}
		if baseAbsent != nil {
			os.Remove(base) // only if empty: a refusal leaves no queue/<name>
		}
		return snapshotDoc{Version: snapshotVersion, Files: []snapshotFile{}}, err
	}
	for i, a := range abs {
		slot := filepath.Join(base, strconv.Itoa(i))
		if err := os.RemoveAll(slot); err != nil {
			return fail(err)
		}
		if err := os.MkdirAll(slot, 0o700); err != nil {
			return fail(err)
		}
		made = append(made, slot)
		to := filepath.Join(slot, filepath.Base(a))
		// The digest is of the bytes copied, taken as they are written, so
		// nothing can change the copy between the two.
		sum, err := copyFileAtomic(a, to)
		if err != nil {
			return fail(err)
		}
		doc.Files = append(doc.Files, snapshotFile{From: a, To: to, SHA256: sum, Text: snapshotText(to)})
	}
	return doc, nil
}

// snapshotText is the copy's content as text, or nil when it is not small
// UTF-8 text. Nil, never an error: a file that cannot be shown is still copied.
func snapshotText(path string) *string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, snapshotTextLimit+1))
	if err != nil || len(b) > snapshotTextLimit || !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 {
		return nil
	}
	s := string(b)
	return &s
}

// copyFileAtomic copies src to dst byte for byte through a .part sibling and
// renames it into place, the one HTTP path's download rule applied to a file:
// a copy that stops half way is never mistaken for the file. It returns the
// sha256 of the bytes it wrote, hex.
func copyFileAtomic(src, dst string) (string, error) {
	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer in.Close()
	part := dst + ".part"
	out, err := os.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(out, h), in); err != nil {
		out.Close()
		os.Remove(part)
		return "", err
	}
	if err := out.Close(); err != nil {
		os.Remove(part)
		return "", err
	}
	if err := os.Rename(part, dst); err != nil {
		os.Remove(part)
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
