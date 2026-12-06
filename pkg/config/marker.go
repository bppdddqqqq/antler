package config

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// MarkerName is the per-clone file that says which project or organisation a
// directory belongs to.
const MarkerName = ".antler.json"

// maxMarker caps what is read of a marker. A marker is one selection and a
// few settings; anything near this size is not one.
const maxMarker = 64 << 10

// Marker is a per-clone selection, and optionally some settings to go with it.
//
// The selection is a saved --for: `for` takes exactly what the flag takes --
// a project, an organisation, or either qualified as project:<name> or
// org:<name>. It was spelled `project` until an organisation with no projects
// (the toolchain's own) needed pinning, and the name said something the field
// never meant: the reader always resolved it as --for does. `project` is
// still read.
type Marker struct {
	For     string `json:"for,omitempty"`
	Project string `json:"project,omitempty"`
	// Settings stays raw so its key order survives into the effective view,
	// the same reason an organisation's defaults do.
	Settings json.RawMessage `json:"settings,omitempty"`
	// Trace is read only to notice it: only an organisation's own profile
	// declares trace, so a marker carrying one is warned about and ignored.
	Trace json.RawMessage `json:"trace,omitempty"`

	// Path is the file this came from, and Dir the directory holding it --
	// both reach the resolution's printable reason.
	Path string `json:"-"`
	Dir  string `json:"-"`
}

// Name is the selection the marker records: `for`, else the older `project`.
func (m *Marker) Name() string {
	if m.For != "" {
		return m.For
	}
	return m.Project
}

// FindMarker walks up from dir looking for the nearest .antler.json.
//
// Nearest wins: a marker in a submodule or a nested clone describes that
// clone, and the one above it describes the tree it sits in.
func FindMarker(dir string) (*Marker, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, nil
	}
	for {
		if m, err := ReadMarkerAt(dir); m != nil || err != nil {
			return m, err
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil, nil // reached the filesystem root
		}
		dir = parent
	}
}

// ReadMarkerAt reads the marker in exactly dir without walking up, and
// answers nil, nil when there is none. The pinned-clone listing asks about a
// directory it recorded, where a marker in some parent would be a different
// clone's answer.
//
// A marker arrives with whatever was cloned as readily as the person writes
// one, so it is read the way .antler/project.json is: only as a regular
// file, never through a symbolic link, never blocking on a FIFO, and only up
// to maxMarker. A symbolic link is refused outright rather than followed to a
// regular file: antler never writes one (putMarkerFile refuses to), git can
// commit one, and following it reads a file outside the clone that nobody
// chose -- while following it to /dev/zero read every command in the clone,
// MCP tools included, out of memory. A refusal names the remedy, and
// RemoveMarker removes the link itself.
func ReadMarkerAt(dir string) (*Marker, error) {
	path := filepath.Join(dir, MarkerName)
	st, err := os.Lstat(path)
	if err != nil || st.IsDir() {
		return nil, nil
	}
	raw, err := readMarkerFile(path, st)
	if err != nil {
		return nil, err
	}
	var m Marker
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", showValue(path), showErr(err))
	}
	// The selection is the clone's own text, printed in the pinned-clones
	// listing and the resolution's reason; one that cannot print is refused
	// here, where it enters.
	for _, kv := range [][2]string{{"for", m.For}, {"project", m.Project}} {
		if !SafeName(kv[1]) {
			return nil, fmt.Errorf("%s: %q %s holds a character that is not printable", showValue(path), kv[0], showValue(kv[1]))
		}
	}
	// Job paths steer reads on a company-wide server, so a marker -- which
	// arrives with a clone like a repository's project file -- may not carry
	// them either; see jenkinsSettingsPaths.
	if bad := jenkinsSettingsPaths(map[string]json.RawMessage{"settings": m.Settings}); len(bad) > 0 {
		return nil, fmt.Errorf("%s is refused: %q may not appear in a marker%s -- remove it (antler context --clear), then run this again", showValue(path), bad[0], repoJenkinsWhy)
	}
	m.Path, m.Dir = path, dir
	return &m, nil
}

// readMarkerFile reads the marker st (an Lstat) describes, or says why it
// will not. The open neither follows a link swapped in after the Lstat nor
// waits on a FIFO, and the file opened must be the one inspected.
func readMarkerFile(path string, st os.FileInfo) ([]byte, error) {
	refuse := func(why string) error {
		return fmt.Errorf("%s is refused: %s -- remove it (antler context --clear), then run this again", showValue(path), why)
	}
	switch {
	case st.Mode()&os.ModeSymlink != 0:
		return nil, refuse("it is a symbolic link; a marker is read only as a regular file")
	case !st.Mode().IsRegular():
		return nil, refuse("it is not a regular file")
	case st.Size() > maxMarker:
		return nil, refuse("it is larger than 64 KiB")
	}
	f, err := openNoFollow(path)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", showValue(path), showErr(err))
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", showValue(path), showErr(err))
	}
	if !os.SameFile(st, opened) || !opened.Mode().IsRegular() {
		return nil, refuse("it changed while it was being read")
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxMarker+1))
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", showValue(path), showErr(err))
	}
	if len(raw) > maxMarker {
		return nil, refuse("it is larger than 64 KiB")
	}
	return raw, nil
}

// TrackedPredicate answers "is this path tracked by git".
//
// Injected rather than called directly so the resolution tests need no git
// binary and no repository -- the walk-up and the tracked warning are
// different concerns and only one of them needs a filesystem that looks like
// a checkout.
type TrackedPredicate func(path string) bool

// GitTracked is the real predicate: gitTracks, which asks `git ls-files`
// whether the file on disk is an index entry in any case.
//
// Any failure reads as "not tracked". That is right for the one thing it
// gates, the "is tracked by git" marker warning: a machine without git must
// not have every run shouting at it. The placement question -- is this
// marker the person's pin -- asks gitTracks itself, because there an
// unanswerable git must not read as "the person's".
func GitTracked(path string) bool {
	tracked, _ := gitTracks(path)
	return tracked
}

// MainCheckoutFunc answers "which main checkout is dir a linked worktree of",
// and "" when it is not one. Injected for the reason TrackedPredicate is.
type MainCheckoutFunc func(dir string) string

// GitMainCheckout is the real lookup (#243). A linked worktree's git dir is
// not its common dir, and the main checkout is the common dir's parent when
// that ends in /.git -- the rule install.sh resolves a local scope by. A bare
// repository's worktrees have no main checkout, and any failure (no git, not
// a repository) answers "", because what it gates is a second look rather
// than an answer.
func GitMainCheckout(dir string) string {
	// It runs before a named selection too (--for in a worktree), including
	// under commands that promise git runs unattended -- which gitOutput
	// guarantees.
	out, err := gitOutput(dir, "rev-parse", "--path-format=absolute", "--git-dir", "--git-common-dir")
	if err != nil {
		return ""
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != 2 {
		return ""
	}
	gitDir, common := filepath.Clean(lines[0]), filepath.Clean(lines[1])
	if gitDir == common || filepath.Base(common) != ".git" {
		return ""
	}
	return filepath.Dir(common)
}

// MarkerWarnings is what to say about a marker that has been found. trace is
// the resolution's.
//
// The toolchain is internal and must leave no trace on a shared server, so a
// tracked .antler.json is not untidiness -- it is the repo name and the project
// layout committed to somebody else's Bitbucket. Hence a warning on every
// single run rather than a one-off notice. Under a tracked organisation a
// committed marker is allowed, so nothing is said about it.
func MarkerWarnings(m *Marker, tracked TrackedPredicate, trace string) []string {
	if m == nil {
		return nil
	}
	var w []string
	if len(m.Trace) > 0 {
		w = append(w, fmt.Sprintf(
			`%s sets "trace", which is ignored: only an organisation's own profile declares it`, showValue(m.Path)))
	}
	if tracked != nil && trace != TraceTracked && tracked(m.Path) {
		w = append(w, fmt.Sprintf(
			"%s is tracked by git -- remove it from the index; it belongs in .git/info/exclude", showValue(m.Path)))
	}
	// Both spellings in one file is a hand edit that half-happened. `for`
	// wins, which is the newer intent, and saying so beats refusing: a
	// refusal here would stop every command in the clone.
	if m.For != "" && m.Project != "" && m.For != m.Project {
		w = append(w, fmt.Sprintf(
			"%s names both \"for\": %q and the older \"project\": %q; %q is used -- delete \"project\"",
			showValue(m.Path), m.For, m.Project, m.For))
	}
	return w
}

// WriteMarker writes .antler.json into dir and excludes it locally.
//
// It appends to the exclude file git itself names for this working tree and
// never to .gitignore: .gitignore is a tracked file, so writing the
// toolchain's marker name into it would commit the very thing the exclusion
// exists to keep off a shared server.
//
// The second return says whether an exclude line is actually in place (written
// now, or already present) so a caller can report what happened rather than
// what it hoped happened -- see excludeLocally for why that distinction
// matters.
func WriteMarker(dir, name string, force bool) (path string, excluded bool, err error) {
	path = filepath.Join(dir, MarkerName)
	if err := putMarkerFile(path, name, 0o600, force); err != nil {
		return "", false, err
	}
	excluded, err = excludeLocally(dir)
	if err != nil {
		// The marker is written and usable; failing to exclude it is worth
		// saying out loud but not worth undoing the write for.
		return path, excluded, err
	}
	return path, excluded, nil
}

// WriteTrackedMarker writes .antler.json into dir at 0644 and adds no
// exclude line: it is the marker `context --init --tracked` writes for an
// organisation whose own profile declares trace: tracked, meant to be
// committed. hiddenBy is the exclude file already listing the marker, ""
// when none does. That file is left alone -- removing a line the person
// wrote is not this command's call -- and the caller says so instead.
//
// The mode is set after the write too: os.WriteFile keeps an existing
// file's mode, and --force over a marker --init wrote at 0600 would
// otherwise keep it.
func WriteTrackedMarker(dir, name string, force bool) (path, hiddenBy string, err error) {
	path = filepath.Join(dir, MarkerName)
	if err := putMarkerFile(path, name, 0o644, force); err != nil {
		return "", "", err
	}
	return path, MarkerExcludedBy(dir), nil
}

// putMarkerFile writes a marker selecting name at path, only ever as a
// regular file. A repository can commit .antler.json as a symbolic link:
// followed, --force would overwrite whatever it points at (and the tracked
// marker would chmod it 0644), and a dangling one would pass the existence
// check and create its target. So anything but a regular file is refused by
// name, --force or not, and the open itself does not follow a link swapped
// in after the Lstat. The mode is set through the descriptor whichever
// writer runs, because os.OpenFile's mode applies only to a file it creates:
// plain --init over a marker --init --tracked wrote at 0644 narrows it back
// to 0600, and --tracked over a 0600 one widens it.
func putMarkerFile(path, name string, mode os.FileMode, force bool) error {
	st, err := os.Lstat(path)
	switch {
	case err == nil && !st.Mode().IsRegular():
		what := "not a regular file"
		switch {
		case st.Mode()&os.ModeSymlink != 0:
			what = "a symbolic link"
		case st.IsDir():
			what = "a directory"
		}
		return fmt.Errorf("%s is %s; a marker is written only as a regular file -- remove it, then run this again", showValue(path), what)
	case err == nil && !force:
		return fmt.Errorf("%s already exists; pass --force to replace it", showValue(path))
	case err != nil && !os.IsNotExist(err):
		return fmt.Errorf("writing %s: %w", showValue(path), showErr(err))
	}
	body, err := json.MarshalIndent(Marker{For: name}, "", "  ")
	if err != nil {
		return err
	}
	f, err := createNoFollow(path, mode)
	if err != nil {
		return fmt.Errorf("writing %s: %w", showValue(path), showErr(err))
	}
	// Judged on what was opened, before anything is changed: a hard link
	// is the same file under another name, so truncating, writing or
	// chmodding it here would change that other file too.
	opened, err := f.Stat()
	if err == nil && linkCount(opened) > 1 {
		f.Close()
		return fmt.Errorf("%s is a hard link to a file with another name; a marker is written only as a file of its own -- remove it, then run this again", showValue(path))
	}
	if err == nil {
		err = f.Truncate(0)
	}
	if err == nil {
		_, err = f.Write(append(body, '\n'))
	}
	if err == nil {
		err = f.Chmod(mode)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("writing %s: %w", showValue(path), showErr(err))
	}
	return nil
}

// MarkerExcludedBy is the exclude file git names for dir's working tree when
// it already lists the marker, and "" when it does not, when dir is in no
// working tree, or when the file cannot be read: it gates a message, never
// a write.
func MarkerExcludedBy(dir string) string {
	path, ok := excludePath(dir)
	if !ok {
		return ""
	}
	raw, err := os.ReadFile(path)
	if err != nil || !listsMarker(raw) {
		return ""
	}
	return path
}

// excludePath is the exclude file git itself names for dir's working tree;
// ok is false when dir is in none, or git cannot say.
func excludePath(dir string) (string, bool) {
	out, err := gitOutput(dir, "rev-parse", "--git-path", "info/exclude")
	if err != nil {
		return "", false
	}
	path := strings.TrimSpace(string(out))
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	return path, true
}

// listsMarker reports whether an exclude file's body carries the marker's
// line, anchored or not: either one keeps the marker out of git status.
func listsMarker(body []byte) bool {
	for _, line := range strings.Split(string(body), "\n") {
		if l := strings.TrimSpace(line); l == MarkerName || l == "/"+MarkerName {
			return true
		}
	}
	return false
}

// ExcludeMarker runs the exclude step alone, for a marker already in place:
// context --init's same-selection path rewrites nothing, but a marker written
// by hand was never excluded, and the step is idempotent.
func ExcludeMarker(dir string) (excluded bool, err error) {
	return excludeLocally(dir)
}

// excludeLocally appends the marker name to the exclude file git itself
// names for this working tree, once. It reports whether the line is there
// (written now or already present) so the caller can say what happened.
//
// `git rev-parse --git-path info/exclude` answers correctly for a plain clone
// (.git/info/exclude), a linked worktree (.git/worktrees/<n>/info/exclude, with
// `.git` a FILE in the tree) and a submodule. Stat'ing ".git" for a directory
// was right for the first of those only, and this team works in a worktree per
// ticket -- so the common case silently excluded nothing while the command
// said it had.
func excludeLocally(dir string) (bool, error) {
	path, ok := excludePath(dir)
	if !ok {
		return false, nil // not a git working tree, or no git: nothing to exclude from
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, fmt.Errorf("creating %s: %w", showValue(filepath.Dir(path)), showErr(err))
	}
	existing, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return false, fmt.Errorf("reading %s: %w", showValue(path), showErr(err))
	}
	if listsMarker(existing) {
		return true, nil
	}
	body := string(existing)
	if body != "" && !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	body += MarkerName + "\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		return false, fmt.Errorf("writing %s: %w", showValue(path), showErr(err))
	}
	return true, nil
}

// RemoveMarker deletes the marker in dir and answers the paths it removed.
// The exclude line is left: it is harmless without the file, and writing the
// marker again would only put it back.
func RemoveMarker(dir string) ([]string, error) {
	path := filepath.Join(dir, MarkerName)
	// Lstat: a symbolic link in a marker's place is removed itself, which is
	// the remedy ReadMarkerAt's refusal names.
	if st, err := os.Lstat(path); err != nil || st.IsDir() {
		return nil, &NoMarkerError{Dir: dir}
	}
	if err := os.Remove(path); err != nil {
		return nil, fmt.Errorf("removing %s: %w", showValue(path), showErr(err))
	}
	return []string{path}, nil
}

// NoMarkerError is RemoveMarker finding nothing to remove, kept apart from a
// removal that failed: `context --clear` still has a registry entry to forget
// in the first case, and must report the second.
type NoMarkerError struct{ Dir string }

func (e *NoMarkerError) Error() string {
	return fmt.Sprintf("no %s in %s", MarkerName, showValue(e.Dir))
}

// MarkerHome is the directory a marker for cwd belongs in: the top of the git
// working tree holding it, because a person pinning "this clone" from a
// subdirectory means the clone -- a marker written into internal/cli/ would
// pin that subtree and nothing else, silently. Outside a working tree it is
// cwd itself.
//
// worktreeOf is the main checkout when that top is a linked worktree, and ""
// otherwise. A linked worktree is already resolved through its main
// checkout's marker, so a caller refuses there and points at the main one:
// a marker inside one worktree is a second answer that the next worktree for
// the same clone would not have.
func MarkerHome(cwd string, main MainCheckoutFunc) (dir, worktreeOf string) {
	dir = cwd
	if out, err := gitOutput(cwd, "rev-parse", "--show-toplevel"); err == nil {
		if top := strings.TrimSpace(string(out)); top != "" {
			dir = top
		}
	}
	if main != nil {
		worktreeOf = main(dir)
	}
	return dir, worktreeOf
}
