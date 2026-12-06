package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/bppdddqqqq/antler/internal/envvar"
)

// PackManifestName is the file at a pack's root that makes a directory a
// pack. It lives here rather than in internal/pack because discovery reads
// it and config must not import pack.
const PackManifestName = "antler-pack.json"

// searchDir is one directory on the profile search path. Pack names the
// installed pack it belongs to, "" for the user's directory and the path.
// Projects is a pack's projects/, read with its profiles as one unit; ""
// elsewhere -- the user's projects/ is read on its own, and
// $ANTLER_PROFILE_PATH carries no project configs (ruling 6).
type searchDir struct {
	Path, Pack, Projects string
	// FromEnv marks a directory named by $ANTLER_PROFILE_PATH, whose
	// documents may not move a credential (pathDocs).
	FromEnv bool
}

// The profile search path, in order. Every location loads -- this is not a
// "first one wins" lookup.
//
// Nothing is embedded (#258): a profile is configuration, like an rclone.conf
// or a .env -- a file that declares itself, which antler reads wherever it was
// installed. `antler profile import` installs one into the first location;
// the binary knows no organisation of its own.
//
//  1. ~/.config/antler/profiles/*.json -- what the user installed
//  2. each installed pack's profiles/, in pack-name order (ruling 4)
//  3. every directory on $ANTLER_PROFILE_PATH -- colon-separated, for a checkout
//     or a shared drive
//
// Later wins on a name clash, so a pack can shadow a profile the person
// imported -- the expected migration when an organisation starts shipping
// one -- and a directory named on the path can shadow either for one run.
func profileSearchPath() []searchDir {
	var dirs []searchDir
	if dir := UserProfileDir(); dir != "" {
		dirs = append(dirs, searchDir{Path: dir})
	}
	dirs = append(dirs, packProfileDirs(PacksDir())...)
	if extra := envvar.Get("PROFILE_PATH"); extra != "" {
		for _, d := range strings.Split(extra, string(os.PathListSeparator)) {
			if d = strings.TrimSpace(d); d != "" {
				dirs = append(dirs, searchDir{Path: d, FromEnv: true})
			}
		}
	}
	return dirs
}

// SearchLocation is one directory on the profile search path, as a person is
// told about it: `antler context --list` prints every one, because a listing
// that found nothing has to say where it looked or it is a dead end (E1).
type SearchLocation struct {
	Dir string
	// Pack is the installed pack the directory belongs to; "" for the
	// user's own directory and for $ANTLER_PROFILE_PATH.
	Pack string
	// FromEnv marks a directory named by $ANTLER_PROFILE_PATH.
	FromEnv bool
}

// SearchPath is the profile search path, in the order it is read.
func SearchPath() []SearchLocation {
	var out []SearchLocation
	for _, d := range profileSearchPath() {
		out = append(out, SearchLocation{Dir: d.Path, Pack: d.Pack, FromEnv: d.FromEnv})
	}
	return out
}

// packDirName is ruling 2's pack name, which config cannot import from
// internal/pack (that package imports this one). A directory under packs/
// whose name fails it is not a pack -- that covers the swap's .stage-* and
// .old-* directories too, which is how they are never read.
var packDirName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// isPackName is ruling 2 with "antler" reserved: that is the marketplace this
// checkout's own plugins are registered under.
func isPackName(name string) bool {
	return name != "antler" && packDirName.MatchString(name)
}

// packProfileDirs is each pack under root, in name order: a directory (not
// a link to one) with a usable name and an antler-pack.json at its root.
// os.ReadDir sorts by name, which is the order ruling 4 asks for.
func packProfileDirs(root string) []searchDir {
	if root == "" {
		return nil
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var out []searchDir
	for _, e := range entries {
		if !e.IsDir() || !isPackName(e.Name()) {
			continue
		}
		dir := filepath.Join(root, e.Name())
		if st, err := os.Lstat(filepath.Join(dir, PackManifestName)); err != nil || !st.Mode().IsRegular() {
			continue
		}
		out = append(out, searchDir{Path: filepath.Join(dir, "profiles"), Pack: e.Name(),
			Projects: filepath.Join(dir, "projects")})
	}
	return out
}

// UserProfileDir is where a profile the user adds belongs: the first writable
// entry on the search path. Exported because `antler fields import` writes there,
// and the path arithmetic (XDG_CONFIG_HOME, then the home directory) should
// exist once.
func UserProfileDir() string {
	base := configBase()
	if base == "" {
		return ""
	}
	return filepath.Join(base, DirName, "profiles")
}

// UserProjectDir is <config dir>/projects, beside profiles/: the central
// project configs the person put there. It is read AFTER every pack's
// projects/, and later wins, so the person's own file always beats a pack's
// (the controller ruling that superseded ruling 6's order).
func UserProjectDir() string {
	base := configBase()
	if base == "" {
		return ""
	}
	return filepath.Join(base, DirName, "projects")
}

// shownUserProjectDir is UserProjectDir as a message names it: with $HOME
// folded to ~, so it is the directory antler actually reads under
// $XDG_CONFIG_HOME too, and the conventional spelling when there is no
// config base to put one under.
func shownUserProjectDir() string {
	dir := UserProjectDir()
	if dir == "" {
		return "~/.config/antler/projects"
	}
	return showValue(tilde(dir, ""))
}

// ShownUserProjectDir is shownUserProjectDir for another package's message.
func ShownUserProjectDir() string { return shownUserProjectDir() }

// PacksDir is <config dir>/packs, beside profiles/; "" when there is no
// config base. Each installed pack is one directory under it.
func PacksDir() string {
	base := configBase()
	if base == "" {
		return ""
	}
	return filepath.Join(base, DirName, "packs")
}

// PackOf names the pack a document's origin is under -- PacksDir()/<pack>/
// profiles/<file> -- and "" for any other file. A name discovery would not
// read as a pack, such as the swap's .stage-* and .old-* copies, is never
// one.
func PackOf(origin string) string { return packOf(origin, "profiles") }

// ProjectPackOf names the pack a project config's origin is under --
// PacksDir()/<pack>/projects/<file> -- and "" for any other file, under the
// same rule as PackOf.
func ProjectPackOf(origin string) string { return packOf(origin, "projects") }

func packOf(origin, sub string) string {
	root := PacksDir()
	if root == "" || origin == "" {
		return ""
	}
	rel, err := filepath.Rel(root, origin)
	if err != nil {
		return ""
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	if len(parts) != 3 || parts[1] != sub || !isPackName(parts[0]) {
		return ""
	}
	return parts[0]
}

// NotFromPack is docs without the ones read from pack's own directory: what
// a pack is checked against when it is being replaced. Its live copy is the
// one an update swaps out, so leaving it in would set the new version against
// the old -- a source whose host the update moves would read as one
// credential key claimed by two hosts. Every other document stays, including
// a profile of the same name read from anywhere else.
func NotFromPack(docs []*Document, pack string) []*Document {
	out := make([]*Document, 0, len(docs))
	for _, d := range docs {
		if pack != "" && PackOf(d.Origin) == pack {
			continue
		}
		out = append(out, d)
	}
	return out
}

// Discover reads every profile document on the search path, and answers
// beside them a line to report for each pack it skipped (ruling 16) and each
// file in a pack it would not read.
func Discover() (docs []*Document, warnings []string, err error) {
	d, err := DiscoverAll()
	if err != nil {
		return nil, nil, err
	}
	return d.Docs, d.Warnings, nil
}

// Discovery is everything discovery found: the documents and central
// project configs that load, the lines to report, and each pack it skipped
// with what that pack claims.
type Discovery struct {
	Docs []*Document
	// Projects are the central project configs: each pack's, in pack-name
	// order, then the user's directory. Later wins
	// (Catalog.addProjectConfigs), so a person's own file is never replaced
	// by one a pack install or update brought -- which would move the
	// project, and its writes, to whatever organisation the pack names.
	Projects []*ProjectConfig
	Warnings []string
	Skipped  []SkippedPack
}

// SkippedPack is a pack discovery did not load. It still claims what its
// profiles declare: it loads again the moment antler is updated or the file
// is fixed, so a credential key it names is not free for another host, and a
// name it declares is not free for another pack (ruling 5).
//
// Claims are its profiles read leniently -- as plain JSON, every key this
// antler does not know ignored -- carrying their origin, their sources'
// kind, host and credential key, and the names they declare, each marked
// Unloaded -- and one document per projects/*.json, claiming its file's
// name and, when the file still reads as JSON, the name it declares.
// Unreadable is why even that failed, and then Claims is empty: nothing it
// claims can be checked.
type SkippedPack struct {
	Name       string
	Claims     []*Document
	Unreadable error
}

// CheckSkippedClaims is the refusal for a skipped pack whose claims cannot be
// read at all, for anything installing a credential key beside it. except
// names the pack being replaced, whose claims are the ones its replacement
// brings.
func (d *Discovery) CheckSkippedClaims(except string) error {
	for _, s := range d.Skipped {
		if s.Name != except && s.Unreadable != nil {
			return fmt.Errorf("pack %s cannot be read, so its credential claims cannot be checked; update antler or antler pack remove %s",
				showValue(s.Name), showValue(s.Name))
		}
	}
	return nil
}

// Others is what an install is checked against: every loaded document and
// every skipped pack's claims, except those read from pack except (see
// NotFromPack).
func (d *Discovery) Others(except string) []*Document {
	out := NotFromPack(d.Docs, except)
	for _, s := range d.Skipped {
		if s.Name != except {
			out = append(out, s.Claims...)
		}
	}
	return out
}

// OtherProjects is Projects without those read from pack except's
// directory, for the reason NotFromPack gives.
func (d *Discovery) OtherProjects(except string) []*ProjectConfig {
	out := make([]*ProjectConfig, 0, len(d.Projects))
	for _, p := range d.Projects {
		if except != "" && ProjectPackOf(p.Origin) == except {
			continue
		}
		out = append(out, p)
	}
	return out
}

// DiscoverAll is Discover with the central project configs and each skipped
// pack's claims.
func DiscoverAll() (*Discovery, error) {
	return discoverFrom(profileSearchPath(), UserProjectDir())
}

// discoverFrom is the testable core: each directory given, each directory's
// files in filename order.
//
// Filename order rather than filesystem order because the result feeds a
// later-wins union, and a merge whose outcome depends on how a directory
// happens to be laid out is a merge that differs between two machines with
// the same files.
//
// A pack's documents are collected apart and kept only when every one of
// them read: a pack is one unit, validated whole by the antler that
// installed it, so the only way one stops parsing is an older antler reading
// it -- and half a pack would resolve organisations whose sources are
// missing. A pack's project configs are part of that unit: one that fails
// skips the pack, profiles included. Anywhere else a broken file is still
// fatal, the user's projects/ included -- read first, since the central
// project configs are each pack's and then the user's, so the user's win.
// It is read before the packs only so that its failure is the one reported.
func discoverFrom(dirs []searchDir, userProjects string) (*Discovery, error) {
	out := &Discovery{}
	userPCs, userWarnings, err := readProjectDir(userProjects, "")
	if err != nil {
		return nil, err
	}
	for _, dir := range dirs {
		docs, warnings, err := readProfileDir(dir.Path, dir.Pack)
		var pcs []*ProjectConfig
		if err == nil && dir.Projects != "" {
			var more []string
			pcs, more, err = readProjectDir(dir.Projects, dir.Pack)
			warnings = append(warnings, more...)
		}
		if err != nil {
			if dir.Pack == "" {
				return nil, err
			}
			out.Warnings = append(out.Warnings, fmt.Sprintf(
				"pack %s is skipped: %v; update antler, or remove it with antler pack remove %s",
				dir.Pack, err, dir.Pack))
			claims, cerr := readClaims(dir.Path, dir.Projects)
			out.Skipped = append(out.Skipped, SkippedPack{Name: dir.Pack, Claims: claims, Unreadable: cerr})
			continue
		}
		if dir.FromEnv {
			var refused []string
			docs, refused = pathDocs(docs, out)
			warnings = append(warnings, refused...)
		}
		out.Warnings = append(out.Warnings, warnings...)
		out.Docs = append(out.Docs, docs...)
		out.Projects = append(out.Projects, pcs...)
	}
	out.Projects = append(out.Projects, userPCs...)
	out.Warnings = append(out.Warnings, userWarnings...)
	return out, nil
}

// packProfileFiles is a pack's profiles/*.json -- or its projects/*.json,
// under the same rule -- in filename order, without following a link: a
// link in a pack could read a profile from anywhere on the machine, and
// Validate refused one at install, so it is something changed since. Each
// one passed over is a line in skipped. A missing directory is a pack that
// ships none.
func packProfileFiles(dir, pack string) (files, skipped []string, err error) {
	st, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	if st.Mode()&fs.ModeSymlink != 0 {
		return nil, nil, fmt.Errorf("%s is a symlink, not a directory", showValue(dir))
	}
	if !st.IsDir() {
		return nil, nil, fmt.Errorf("%s is not a directory", showValue(dir))
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil, err
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		// DirEntry's type is the link's own, never its target's.
		if !e.Type().IsRegular() {
			skipped = append(skipped, fmt.Sprintf(
				"pack %s: %s is not a regular file (a symlink?), so it is not read; antler pack update %s or antler pack add --force restores the pack's own",
				showValue(pack), showValue(filepath.Join(dir, e.Name())), showValue(pack)))
			continue
		}
		// Validate refuses such a name at install; one here arrived since.
		// Its name would reach every message naming the file.
		if !SafeName(e.Name()) {
			skipped = append(skipped, fmt.Sprintf(
				"pack %s: %s has a file name that is not printable, so it is not read; antler pack update %s or antler pack add --force restores the pack's own",
				showValue(pack), showValue(filepath.Join(dir, e.Name())), showValue(pack)))
			continue
		}
		files = append(files, e.Name())
	}
	sort.Strings(files)
	return files, skipped, nil
}

// readClaims is a skipped pack's profiles and project configs read
// leniently (see SkippedPack).
func readClaims(dir, projects string) ([]*Document, error) {
	files, _, err := packProfileFiles(dir, "")
	if err != nil {
		return nil, err
	}
	var out []*Document
	for _, f := range files {
		path := filepath.Join(dir, f)
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		var lenient struct {
			Name    string `json:"name"`
			Sources map[string]struct {
				Kind          string `json:"kind"`
				Host          string `json:"host"`
				CredentialKey string `json:"credentialKey"`
			} `json:"sources"`
			Organisations map[string]struct {
				Roles   map[string]json.RawMessage `json:"roles"`
				Extends json.RawMessage            `json:"extends"`
			} `json:"organisations"`
			Projects map[string]json.RawMessage `json:"projects"`
		}
		if err := json.Unmarshal(raw, &lenient); err != nil {
			return nil, fmt.Errorf("%s: %w", showValue(path), showErr(err))
		}
		d := &Document{Name: lenient.Name, Origin: path, Unloaded: true,
			Sources: map[string]Source{}, Organisations: map[string]Organisation{}, Projects: map[string]Project{}}
		for n, s := range lenient.Sources {
			d.Sources[n] = Source{Name: n, Kind: s.Kind, Host: s.Host, CredentialKey: s.CredentialKey}
		}
		for n, o := range lenient.Organisations {
			roles := map[Role]string{}
			for r := range o.Roles {
				roles[Role(r)] = ""
			}
			// extends makes the entry a declaration (ruling 5 counts it as a
			// claim). Raw, so a value a newer antler writes differently
			// still claims rather than making the whole file unreadable;
			// nothing follows a claim's extends, only Declares reads it.
			var ext string
			if json.Unmarshal(o.Extends, &ext) != nil && len(o.Extends) > 0 && string(o.Extends) != "null" {
				ext = string(o.Extends)
			}
			d.Organisations[n] = Organisation{Name: n, Roles: roles, Extends: ext}
		}
		for n := range lenient.Projects {
			d.Projects[n] = Project{Name: n}
		}
		out = append(out, d)
	}
	if projects == "" {
		return out, nil
	}
	files, _, err = packProfileFiles(projects, "")
	if err != nil {
		// What the profiles claim is still claimed; Unreadable says the
		// rest could not be checked.
		return out, err
	}
	for _, f := range files {
		path := filepath.Join(projects, f)
		d := &Document{Origin: path, Unloaded: true,
			Sources: map[string]Source{}, Organisations: map[string]Organisation{}, Projects: map[string]Project{}}
		// The file name is the claim: a central project config is named
		// <name>.json, and a file that no longer parses still says it.
		stem := strings.TrimSuffix(f, ".json")
		d.Projects[stem] = Project{Name: stem}
		if raw, err := os.ReadFile(path); err == nil {
			var lenient struct {
				Name string `json:"name"`
			}
			if json.Unmarshal(raw, &lenient) == nil && lenient.Name != "" {
				d.Projects[lenient.Name] = Project{Name: lenient.Name}
			}
		}
		out = append(out, d)
	}
	return out, nil
}

// readProjectDir reads one directory's central project configs, in filename
// order. pack names the pack it belongs to, "" for the user's directory.
//
// A missing directory is the normal case. In a pack a link or an
// unreadable directory is an error discoverFrom turns into the skip; in the
// user's directory an unreadable one is fatal. A file name that cannot print is passed over with a line in either
// place -- it would reach every message naming the file.
func readProjectDir(dir, pack string) ([]*ProjectConfig, []string, error) {
	if dir == "" {
		return nil, nil, nil
	}
	var files, warnings []string
	if pack != "" {
		var err error
		if files, warnings, err = packProfileFiles(dir, pack); err != nil {
			return nil, nil, err
		}
	} else {
		// Missing is normal. Anything else is fatal: a directory the person
		// cannot read must not silently hide their own project configs,
		// which would hand their projects to whatever a pack declares.
		entries, err := os.ReadDir(dir)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil, nil
		}
		if err != nil {
			return nil, nil, fmt.Errorf("reading project configs in %s: %w", showValue(dir), showErr(err))
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
				continue
			}
			if !SafeName(e.Name()) {
				warnings = append(warnings, fmt.Sprintf(
					"%s has a file name that is not printable, so it is not read; name it <project name>.json",
					showValue(filepath.Join(dir, e.Name()))))
				continue
			}
			files = append(files, e.Name())
		}
		sort.Strings(files)
	}
	var out []*ProjectConfig
	for _, f := range files {
		path := filepath.Join(dir, f)
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, nil, fmt.Errorf("reading project config %s: %w", showValue(path), showErr(err))
		}
		pc, err := ParseProjectConfig(raw, path, LocationCentral)
		if err != nil {
			return nil, nil, err
		}
		out = append(out, pc)
	}
	return out, warnings, nil
}

// readProfileDir reads one directory's *.json in filename order. pack names
// the pack it belongs to, "" for any other directory.
//
// A missing directory is the normal case, not a failure: nobody has to
// create ~/.config/antler/profiles to run the tool, and a pack need not ship
// a profile. Elsewhere on the search path an unreadable one is skipped too,
// as it always was. In a pack it is an error, which discoverFrom turns into
// the skip warning: a pack's profiles that cannot be read are a pack that
// silently lost its organisations. So is a pack's profiles/ that is a link
// (packProfileFiles).
func readProfileDir(dir, pack string) ([]*Document, []string, error) {
	var files, warnings []string
	if pack != "" {
		var err error
		if files, warnings, err = packProfileFiles(dir, pack); err != nil {
			return nil, nil, err
		}
	} else {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, nil, nil
		}
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), ".json") {
				files = append(files, e.Name())
			}
		}
		sort.Strings(files)
	}
	var out []*Document
	for _, f := range files {
		path := filepath.Join(dir, f)
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, nil, fmt.Errorf("reading profile %s: %w", showValue(path), showErr(err))
		}
		d, err := parseDocument(raw, path)
		if err != nil {
			// A broken profile on the search path is worth dying for: it
			// is a file the user put there on purpose, and silently
			// skipping it would present a half-configured tool as a
			// working one.
			return nil, nil, err
		}
		out = append(out, d)
	}
	return out, warnings, nil
}

// pathDocs is docs read from a directory on $ANTLER_PROFILE_PATH, less each
// one that claims a credential key a document read before it -- the person's
// own profiles, every pack, a skipped pack's claims, an earlier path
// document -- uses with a different host (follow-up ruling 19). The variable
// is environment, which a cloned repository's .claude/settings.json can set
// for every antler an agent starts in it, so a profile arriving through it may
// add a source and shadow a name but may not send someone's token to a host
// of its own. The person's own directory and a pack keep the warning-only
// clash: each was put there by a command that asked. The same key at the same
// host is legal, so a checkout's profiles/ still loads.
func pathDocs(docs []*Document, before *Discovery) ([]*Document, []string) {
	var kept []*Document
	var refused []string
	for _, d := range docs {
		others := append(before.Others(""), kept...)
		if lines := ConflictsInvolving([]*Document{d}, others); len(lines) > 0 {
			for _, l := range lines {
				refused = append(refused, fmt.Sprintf("profile %s on $ANTLER_PROFILE_PATH is not read: %s -- "+
					"a directory on that path cannot move a credential a profile read before it already sends; "+
					"change the host where the key is first claimed, or give this source its own credential key",
					showValue(d.Origin), l))
			}
			continue
		}
		if line := foreignPathBlock(d, others); line != "" {
			refused = append(refused, line)
			d.Projects = nil
		}
		kept = append(kept, d)
	}
	return kept, refused
}

// foreignPathBlock is the refusal for a $ANTLER_PROFILE_PATH document's
// projects block when it names an organisation that document does not
// itself declare, and "" when it names none (final fix wave M1). A project's
// roots are where install.sh enables its organisation's plugin, and the
// variable is environment a cloned repository can set, so a block there
// could otherwise aim a pack's confidential org-<o> at roots of its own with
// no gate and no warning. Its own organisations are still its to place --
// but only one it declares FIRST: re-declaring the name of an organisation a
// document read before it declares (a pack's, reusing the pack's own source
// so no credential moves) is a shadow, and a block naming it would aim that
// pack's plugin all the same (final fix wave, before merge). before is every
// document read before d. The whole block is refused, not the one entry: a
// block is one statement of where a profile's work happens.
func foreignPathBlock(d *Document, before []*Document) string {
	for _, name := range sortedKeys(d.Projects) {
		org := d.Projects[name].Organisation
		if o, ok := d.Organisations[org]; !ok || !o.Declares() {
			return fmt.Sprintf("profile %s on $ANTLER_PROFILE_PATH: its projects block is not read: project %s names organisation %s, "+
				"which this profile does not declare -- a directory on that path may place only its own organisations' projects; "+
				"put the project in %s",
				showValue(d.Origin), showValue(name), showValue(org), shownUserProjectDir())
		}
		for _, e := range before {
			if o, ok := e.Organisations[org]; ok && o.Declares() {
				return fmt.Sprintf("profile %s on $ANTLER_PROFILE_PATH: its projects block is not read: project %s names organisation %s, "+
					"which %s declared before it -- a directory on that path may place only organisations it declares first; "+
					"put the project in %s",
					showValue(d.Origin), showValue(name), showValue(org), showValue(e.Origin), shownUserProjectDir())
			}
		}
	}
	return ""
}
