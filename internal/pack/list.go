package pack

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/bppdddqqqq/antler/pkg/config"
)

// Installed is one pack under packs/, as far as it could be read.
type Installed struct {
	Name     string
	Dir      string
	Manifest *Manifest // nil when unreadable
	Record   *Record   // nil when unreadable
	Contents *Contents // nil when it no longer validates
	Err      error     // why any of the above is nil
}

// List reads every installed pack under root, in name order, never failing:
// a pack that cannot be read is an entry carrying Err.
//
// others answers what a pack is checked against, given its name: the
// installed documents and the central project configs. It is a callback so
// pack never discovers profiles itself, and so a caller hands each pack
// everything EXCEPT its own -- config.NotFromPack, Discovery.OtherProjects
// -- which is what an update of it is validated against too.
//
// A directory counts when its name is a pack's (ruling 2), so the swap's
// .stage-* and .old-* never appear; one without a manifest does, since a
// pack that lost its manifest is still on disk and still the person's to
// remove.
func List(root string, others func(name string) ([]*config.Document, []*config.ProjectConfig)) []Installed {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var out []Installed
	for _, e := range entries {
		if !e.IsDir() || CheckName(e.Name()) != nil {
			continue
		}
		out = append(out, readInstalled(filepath.Join(root, e.Name()), e.Name(), others))
	}
	return out
}

func readInstalled(dir, name string, others func(string) ([]*config.Document, []*config.ProjectConfig)) Installed {
	p := Installed{Name: name, Dir: dir}
	var errs []error
	if raw, err := os.ReadFile(filepath.Join(dir, config.PackManifestName)); err != nil {
		errs = append(errs, err)
	} else if m, err := ParseManifest(raw, filepath.Join(dir, config.PackManifestName)); err != nil {
		errs = append(errs, err)
	} else {
		p.Manifest = m
	}
	if r, err := ReadRecord(dir); err != nil {
		errs = append(errs, err)
	} else {
		p.Record = r
	}
	// Validation would only fail again on the manifest, so it is asked only
	// when there is one to validate against.
	if p.Manifest != nil {
		var o []*config.Document
		var op []*config.ProjectConfig
		if others != nil {
			o, op = others(name)
		}
		if c, err := validate(dir, o, op, true); err != nil {
			errs = append(errs, err)
		} else {
			p.Contents = c
		}
	}
	p.Err = errors.Join(errs...)
	return p
}

// Names is every pack name under root, sorted: each installed copy, and each
// pack an interrupted swap left only as an .old- copy -- the one Recover
// would put back. `pack update` with no name walks these, so a pack caught
// between a swap's two renames is restored and updated rather than skipped
// as though it were not installed.
func Names(root string) []string {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		if rest, ok := strings.CutPrefix(name, oldPrefix); ok {
			i := strings.LastIndex(rest, "-")
			if i < 0 {
				continue
			}
			if _, ok := oldCopyOf(name, rest[:i]); !ok {
				continue
			}
			name = rest[:i]
		}
		if CheckName(name) == nil {
			seen[name] = true
		}
	}
	out := make([]string, 0, len(seen))
	for n := range seen {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}
