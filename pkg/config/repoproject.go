package config

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// The in-repository project config: .antler/project.json, committed to a
// clone. It arrives with whatever was cloned, so it is untrusted input: it is
// read without following a link, size-capped, parsed by the one parser, and
// then checked against what is installed before anything uses it (ruling 9).
const (
	RepoProjectDir  = ".antler"
	RepoProjectFile = "project.json"
	maxRepoProject  = 1 << 20
)

// RepoProject is one .antler/project.json found by the walk. A hit is a hit
// whether or not it can be used: a broken file in the nearest directory is a
// refusal there, never a reason to keep walking to one above.
type RepoProject struct {
	Dir    string         // the directory holding .antler/
	Path   string         // Dir/.antler/project.json
	Config *ProjectConfig // nil when Err is set
	Err    error          // why it cannot be read or parsed; checkRepoProject adds the rest
}

// FindRepoProject walks up from dir for .antler/project.json. A .antler
// directory without project.json is not a hit. Answers nil when none is found.
//
// Every step is an Lstat, so a link is seen as a link and never followed: git
// stores a symlink as readily as a file, and a committed .antler -> ~/.ssh or
// project.json -> some other project's config would otherwise be read as the
// clone's own. A symlinked .antler is a hit even though nothing behind it is
// looked at, because looking is what following it would be.
func FindRepoProject(dir string) *RepoProject {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil
	}
	for {
		if rp := repoProjectAt(dir); rp != nil {
			return rp
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil
		}
		dir = parent
	}
}

// repoProjectAt is FindRepoProject for exactly dir.
func repoProjectAt(dir string) *RepoProject {
	antler := filepath.Join(dir, RepoProjectDir)
	path := filepath.Join(antler, RepoProjectFile)
	rp := &RepoProject{Dir: dir, Path: path}
	refuse := func(shown, why string) *RepoProject {
		rp.Err = fmt.Errorf("%s is refused: %s", showValue(shown), why)
		return rp
	}
	const symlink = "it is a symlink; a project config in a repository must be the repository's own file"

	st, err := os.Lstat(antler)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return refuse(antler, fmt.Sprintf("it cannot be read: %v", showErr(err)))
	case st.Mode()&fs.ModeSymlink != 0:
		return refuse(antler, symlink)
	case !st.IsDir():
		return nil // a file named .antler is somebody else's
	}

	st, err = os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return refuse(path, fmt.Sprintf("it cannot be read: %v", showErr(err)))
	case st.Mode()&fs.ModeSymlink != 0:
		return refuse(path, symlink)
	case !st.Mode().IsRegular():
		// A directory, and above all a FIFO: opening one would block every
		// command run in the clone.
		return refuse(path, "it is not a regular file")
	case st.Size() > maxRepoProject:
		return refuse(path, "it is larger than 1 MiB")
	}

	raw, err := readRepoProject(path, st)
	if err != nil {
		return refuse(path, err.Error())
	}
	pc, err := ParseProjectConfig(raw, path, LocationRepository)
	if err != nil {
		// The parser's message names the file already; it is said once.
		why := strings.TrimPrefix(err.Error(), "project config "+showValue(path)+":")
		rp.Err = &refusedError{msg: showValue(path) + " is refused:" + ensureSpace(why), err: err}
		return rp
	}
	rp.Config = pc
	return rp
}

// readRepoProject reads the file st describes, refusing one that changed
// identity between the Lstat and the open -- a link swapped in under the
// path -- and one that grew past the cap since.
func readRepoProject(path string, st fs.FileInfo) ([]byte, error) {
	f, err := openNoFollow(path)
	if err != nil {
		return nil, fmt.Errorf("it cannot be read: %v", showErr(err))
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("it cannot be read: %v", showErr(err))
	}
	if !os.SameFile(st, opened) || !opened.Mode().IsRegular() {
		return nil, errors.New("it changed while it was being read")
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxRepoProject+1))
	if err != nil {
		return nil, fmt.Errorf("it cannot be read: %v", showErr(err))
	}
	if len(raw) > maxRepoProject {
		return nil, errors.New("it is larger than 1 MiB")
	}
	return raw, nil
}

// checkRepoProject is ruling 9, steps 4-6, against the catalog. nil means
// usable. Every refusal starts "<path> is refused: " and ends with the remedy.
//
// The file may only reference what is installed: an organisation this
// machine already has, never a new one; a known project only under the
// organisation it already belongs to, so a clone cannot move that project's
// writes to another server; and only when every organisation it binds lets
// the toolchain leave a trace in its repositories.
func (c *Catalog) checkRepoProject(rp *RepoProject) error {
	if rp == nil {
		return nil
	}
	if rp.Err != nil {
		return rp.Err
	}
	if rp.Config == nil {
		return fmt.Errorf("%s is refused: it could not be read", showValue(rp.Path))
	}
	pc, path := rp.Config, showValue(rp.Path)
	primary := pc.Organisations.Primary
	if err := c.Resolvable(primary); err != nil {
		// Installed but broken is its own refusal: "not installed here"
		// would send the reader looking for a profile that is there.
		if o, ok := c.Organisations[primary]; ok && o.Broken != "" {
			return fmt.Errorf("%s is refused: %w; see why with antler context --list", path, err)
		}
		return fmt.Errorf("%s is refused: it names organisation %q, which is not installed here; a project config in a repository may only name an installed organisation",
			path, primary)
	}
	if known, ok := c.Projects[pc.Name]; ok && known.Organisation != primary {
		return fmt.Errorf("%s is refused: project %q belongs to organisation %q (%s), and a project config in a repository may not bind it to %q",
			path, pc.Name, known.Organisation, showValue(c.Origin("project", pc.Name)), primary)
	}
	// Every "also" is referenced like the primary, never declared: checked
	// after the primary's own checks and before the trace check, so a file
	// naming an organisation that is not here is refused for that, and not
	// for a trace it cannot have.
	for _, org := range pc.Organisations.Also {
		if err := c.Resolvable(org); err != nil {
			// Installed but broken is said apart, as for the primary.
			if o, ok := c.Organisations[org]; ok && o.Broken != "" {
				return fmt.Errorf("%s is refused: it names organisation %q in \"also\", and %w; see why with antler context --list", path, org, err)
			}
			return fmt.Errorf("%s is refused: it names organisation %q in \"also\", which is not installed here; a project config in a repository may only name an installed organisation",
				path, org)
		}
	}
	for _, org := range pc.Bound() {
		if c.TraceOf([]string{org}) != TraceTracked {
			return fmt.Errorf("%s is refused: organisation %q is trace: none (an undeclared trace reads as none), so its repositories must carry no antler configuration -- remove .antler/ from this repository (git rm -r .antler), and keep the project's config central: projects/%s.json in a pack, or %s%c%s.json",
				path, org, pc.Name, shownUserProjectDir(), filepath.Separator, pc.Name)
		}
	}
	return nil
}

// refusedError is a parse refusal reworded to name the file once, still
// unwrapping to the parser's error.
type refusedError struct {
	msg string
	err error
}

func (e *refusedError) Error() string { return e.msg }
func (e *refusedError) Unwrap() error { return e.err }

// ensureSpace starts a single-line reason with a space; a multi-line one
// already starts with its own newline.
func ensureSpace(s string) string {
	if strings.HasPrefix(s, "\n") || strings.HasPrefix(s, " ") {
		return s
	}
	return " " + s
}
