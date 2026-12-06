package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/pkg/config"
)

// ---------- profile (#258) ----------
//
// A profile is configuration, like an rclone.conf or a .env: one file that
// declares itself -- its name, its sources, organisations and projects -- and
// antler reads whatever is installed. Nothing is compiled in. These commands
// are how one is installed, inspected and taken away; install.sh seeds a
// checkout's profiles/ through `import --if-absent` rather than copying files
// itself, so there is one implementation of "install a profile".

func profileListRegistration() registration {
	return registration{
		spec:  Spec{Name: "list"},
		help:  "every installed profile, the file it is in, and what it declares",
		group: "profile",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, "every installed profile, the file it is in, and what it declares", runProfileList)
		},
	}
}

func profileShowRegistration() registration {
	return registration{
		spec:  Spec{Name: "show", Args: []Arg{{Name: "name", Help: "the profile's own name, as antler profile list prints it"}}},
		help:  "print one profile's file as written",
		group: "profile",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, "print one profile's file as written", runProfileShow)
		},
	}
}

func profileImportRegistration() registration {
	return registration{
		spec: Spec{
			Name: "import",
			Args: []Arg{{Name: "file", Nargs: "+", Help: "a profile file; installed under the name it declares", InputFile: true}},
			Flags: []Flag{
				{Long: "--force", Kind: Bool, Help: "replace an installed profile of the same name"},
				{Long: "--if-absent", Kind: Bool, Help: "skip a profile already installed, rather than refusing it"},
			},
		},
		help: "validate a profile and install it under the name it declares",
		// It changes which organisations, sources and projects every later
		// command resolves against, which is fields import's reason for
		// scopeConfig, and more so.
		writes: scopeConfig,
		group:  "profile",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, "validate a profile and install it under the name it declares", runProfileImport)
		},
	}
}

func profileRemoveRegistration() registration {
	return registration{
		spec:   Spec{Name: "remove", Args: []Arg{{Name: "name", Help: "the installed profile's own name"}}},
		help:   "delete one installed profile",
		writes: scopeConfig,
		group:  "profile",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, "delete one installed profile", runProfileRemove)
		},
	}
}

// profileName is what a profile's name may be, because it becomes a file
// name: a name declaring "../config" must not write outside the directory.
var profileName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

func checkProfileName(name string) error {
	if !profileName.MatchString(name) {
		return fmt.Errorf("profile name %q is not one antler can store: letters, digits, '.', '_' and '-', not starting with '.' or '-'", name)
	}
	return nil
}

type profileJSONRow struct {
	Name          string   `json:"name"`
	Schema        string   `json:"schema"`
	File          string   `json:"file"`
	Confidential  bool     `json:"confidential"`
	Organisations []string `json:"organisations"`
	Sources       []string `json:"sources"`
	Projects      []string `json:"projects"`
}

func profileKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func runProfileList(env *Env, spec Spec, flags flagLookup, args []string) error {
	docs, skipped, err := config.Discover()
	if err != nil {
		return err
	}
	// On stderr, so --json stays one document: a skipped pack's profiles are
	// missing from the list, and saying why is the difference between "not
	// installed" and "installed, but this antler cannot read it".
	for _, s := range skipped {
		fmt.Fprintf(env.Stderr, "antler: warning: %s\n", s)
	}
	rows := make([]profileJSONRow, 0, len(docs))
	for _, d := range docs {
		rows = append(rows, profileJSONRow{
			Name: d.Name, Schema: d.Schema.String(), File: d.Origin, Confidential: d.Confidential,
			Organisations: profileKeys(d.Organisations), Sources: profileKeys(d.Sources), Projects: profileKeys(d.Projects),
		})
	}
	if handled, err := render.Emit(env.Stdout, rows, env.Opts.JSON); handled {
		return err
	}
	out := env.Stdout
	if len(rows) == 0 {
		// The way out every command gives on such a machine (E1), and
		// where an imported profile lands.
		fmt.Fprintf(out, "\nno profiles installed.\n%s\n", noProfilesNextSteps(false))
		fmt.Fprintf(out, "  either way, it goes in:                      %s\n", render.Tilde(config.UserProfileDir()))
		return nil
	}
	fmt.Fprintln(out)
	for _, r := range rows {
		fmt.Fprintf(out, "  %-14s schema %s  %s\n", config.ShowValue(r.Name), r.Schema, config.ShowValue(render.Tilde(r.File)))
		if len(r.Organisations) > 0 {
			fmt.Fprintf(out, "    organisations  %s\n", shownList(r.Organisations))
		}
		if len(r.Sources) > 0 {
			fmt.Fprintf(out, "    sources        %s\n", shownList(r.Sources))
		}
		if len(r.Projects) > 0 {
			fmt.Fprintf(out, "    projects       %s\n", shownList(r.Projects))
		}
	}
	return nil
}

// installedProfile is the document that answers for name -- the last one
// discovered, which is the one that wins a clash.
func installedProfile(name string) (*config.Document, error) {
	docs, _, err := config.Discover()
	if err != nil {
		return nil, err
	}
	var found *config.Document
	var names []string
	for _, d := range docs {
		names = append(names, d.Name)
		if d.Name == name {
			found = d
		}
	}
	if found == nil {
		if len(names) == 0 {
			return nil, fmt.Errorf("no profile %q: none is installed", name)
		}
		return nil, fmt.Errorf("no profile %q. Installed: %s", name, strings.Join(names, ", "))
	}
	return found, nil
}

func runProfileShow(env *Env, spec Spec, flags flagLookup, args []string) error {
	d, err := installedProfile(args[0])
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(d.Origin)
	if err != nil {
		return err
	}
	// The file as written, under --json too: it IS a JSON document, and a
	// re-serialised one would not be the file the person installed.
	_, err = env.Stdout.Write(raw)
	return err
}

func runProfileImport(env *Env, spec Spec, flags flagLookup, args []string) error {
	force, ifAbsent := flags.Bool("force"), flags.Bool("if-absent")
	if force && ifAbsent {
		return fmt.Errorf("--force replaces an installed profile and --if-absent keeps it; pass one")
	}
	dir := config.UserProfileDir()
	if dir == "" {
		return fmt.Errorf("there is no config directory to install a profile into")
	}
	found, err := config.DiscoverAll()
	if err != nil {
		return err
	}
	// A skipped pack's claims count like any installed document's: it loads
	// again once antler is updated, with its keys still at its hosts. None of
	// them is at dest, which is in the user's own directory. One whose claims
	// cannot be read refuses only a file below that would be written AND
	// declares a credential key: a keyless overlay can send no token, and
	// --if-absent over an installed file writes nothing -- refusing either
	// would stop install.sh, which imports --if-absent under set -e, for
	// anyone with a pack an older antler skips.
	unreadable := found.CheckSkippedClaims("")
	installed := found.Others("")
	// Every file is validated before any is written, so a bad one in a batch
	// leaves nothing half-installed.
	type pending struct {
		src      string
		doc      *config.Document
		raw      []byte
		dest     string
		replaces *config.Document // the installed file at dest, if any
	}
	var todo []pending
	for _, src := range args {
		raw, err := os.ReadFile(src)
		if err != nil {
			return err
		}
		d, err := config.ParseProfile(raw, src)
		if err != nil {
			return err
		}
		// Keys the profile carries that this antler will ignore. On stderr,
		// so stdout still says only what was installed.
		for _, w := range d.Warnings {
			fmt.Fprintf(env.Stderr, "antler: warning: %s\n", w)
		}
		if err := checkProfileName(d.Name); err != nil {
			return fmt.Errorf("%s: %w", src, err)
		}
		// Only the file this import would overwrite leaves the universe. A
		// profile of the same name read from $ANTLER_PROFILE_PATH or a pack
		// stays installed beside it, and its credential keys still count:
		// dropping it by name is how a profile called "house" could point
		// house's key at a host of its own.
		dest := filepath.Join(dir, d.Name+".json")
		if unreadable != nil && config.DeclaresCredentialKey(d) {
			if _, err := os.Stat(dest); err != nil || !ifAbsent {
				return fmt.Errorf("%s cannot be installed: %w", src, unreadable)
			}
		}
		var others []*config.Document
		var replaces *config.Document
		for _, o := range installed {
			if filepath.Clean(o.Origin) == filepath.Clean(dest) {
				replaces = o
				continue
			}
			others = append(others, o)
		}
		for _, p := range todo {
			others = append(others, p.doc)
		}
		// The trailer is the remedy for a name pointing at nothing; a broken
		// lineage's line says its own, and a cycle has none an install gives.
		if refs, lineages := config.SplitUnresolvedReferences(d, others); len(refs)+len(lineages) > 0 {
			bad := refs
			if len(refs) > 0 {
				bad = append(bad, "install the profile that declares them first, or alongside it")
			}
			return fmt.Errorf("%s cannot be installed:\n  %s", src, strings.Join(append(bad, lineages...), "\n  "))
		}
		// Ruling 6: the token behind a credential key goes to every host
		// that names it, so a second host is refused rather than reported.
		if bad := config.ConflictsInvolving([]*config.Document{d}, others); len(bad) > 0 {
			return fmt.Errorf("%s cannot be installed:\n  %s", src, strings.Join(bad, "\n  "))
		}
		todo = append(todo, pending{src, d, raw, dest, replaces})
	}
	// Final review I2: a replacement may take away an organisation another
	// profile extends -- renamed, dropped, re-parented. Nothing here asks
	// before it writes, so the only way to say so before the damage is to
	// refuse, naming each organisation that would stop resolving.
	changes := map[string]*config.Document{}
	var srcs []string
	for _, p := range todo {
		if _, err := os.Stat(p.dest); err == nil && !force {
			continue // kept (--if-absent), or refused below
		}
		changes[p.dest] = p.doc
		srcs = append(srcs, p.src)
	}
	if lost := orphansOf(installed, dir, changes); len(lost) > 0 {
		return fmt.Errorf("%s cannot be installed:\n  %s\n  update or remove the organisations that extend it first, or import them alongside it",
			strings.Join(srcs, ", "), strings.Join(lost, "\n  "))
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	for _, p := range todo {
		if _, err := os.Stat(p.dest); err == nil {
			switch {
			case ifAbsent:
				fmt.Fprintf(env.Stdout, "kept      %s  (already installed; --force replaces it)\n", render.Tilde(p.dest))
				continue
			case !force:
				return fmt.Errorf("profile %q is already installed at %s.\n  replace it with:  antler profile import %s --force",
					p.doc.Name, render.Tilde(p.dest), p.src)
			}
		}
		// Ruling 6: replacing a file passes the credential rule against
		// itself, so a source moved to a new host is said out loud before
		// the token starts going there.
		if p.replaces != nil {
			for _, line := range movedHosts(p.replaces, p.doc) {
				fmt.Fprintln(env.Stdout, line)
			}
		}
		// The bytes as written, never re-serialised: the installed file is
		// the author's, key order and all.
		if err := os.WriteFile(p.dest, p.raw, 0o600); err != nil {
			return err
		}
		fmt.Fprintf(env.Stdout, "installed %s  (profile %q from %s)\n", render.Tilde(p.dest), p.doc.Name, p.src)
	}
	return nil
}

// movedHosts names each credential key the new document sends to a host
// the old one never gave it, in the words the pack gate uses for the same
// change (config.MovedHosts, which both share).
func movedHosts(old, new *config.Document) []string {
	var out []string
	for _, m := range config.MovedHosts(old, new) {
		out = append(out, m.String())
	}
	return out
}

// userProfileFile is the file in the person's own profile directory that
// holds profile name, for a command about to remove or rewrite it (verb says
// which, in the refusal). A profile discovered anywhere else is not that
// command's to touch, and saying where it lives beats a bare refusal.
func userProfileFile(name, verb string) (string, error) {
	if err := checkProfileName(name); err != nil {
		return "", err
	}
	dir := config.UserProfileDir()
	path := filepath.Join(dir, name+".json")
	if _, err := os.Stat(path); err == nil {
		return path, nil
	}
	if d, derr := installedProfile(name); derr == nil {
		// A pack's profile goes with its pack, never one file at a
		// time: the rest of the pack -- its plugins, the other
		// profiles naming this one's sources -- would be left behind,
		// and an edit would be undone by the pack's next update.
		if pack := config.PackOf(d.Origin); pack != "" {
			if verb == "remove" {
				return "", fmt.Errorf("profile %q comes from pack %s; remove the pack with antler pack remove %s", name, pack, pack)
			}
			return "", fmt.Errorf("profile %q comes from pack %s, and changes only with it (antler pack update %s); it is not antler's to %s one file at a time",
				name, pack, pack, verb)
		}
		return "", fmt.Errorf("profile %q is read from %s, not installed in %s; it is not antler's to %s",
			name, config.ShowValue(render.Tilde(d.Origin)), render.Tilde(dir), verb)
	}
	return "", fmt.Errorf("no profile %q is installed in %s", name, render.Tilde(dir))
}

func runProfileRemove(env *Env, spec Spec, flags flagLookup, args []string) error {
	name := args[0]
	path, err := userProfileFile(name, "remove")
	if err != nil {
		return err
	}
	dir := config.UserProfileDir()
	// Final review I2, the remove half: an organisation another profile
	// extends may not be taken away silently.
	found, err := config.DiscoverAll()
	if err != nil {
		return err
	}
	if lost := orphansOf(found.Others(""), dir, map[string]*config.Document{path: nil}); len(lost) > 0 {
		return fmt.Errorf("profile %q cannot be removed:\n  %s\n  update or remove the organisations that extend it first",
			name, strings.Join(lost, "\n  "))
	}
	if err := os.Remove(path); err != nil {
		return err
	}
	fmt.Fprintf(env.Stdout, "removed %s\n", render.Tilde(path))
	return nil
}

// orphansOf names every organisation that resolves among installed (in
// discovery order) and would be declared but not resolve once the person's
// own profile directory, dir, holds what changes says: a destination file
// -> the document written there, or nil for a file removed. An organisation
// that is simply gone is not an orphan -- that is what replacing or removing
// its profile means -- but one still declared whose parent went with it is.
// Each line names the organisation, its file and why, in the words load
// would use.
func orphansOf(installed []*config.Document, dir string, changes map[string]*config.Document) []string {
	if len(changes) == 0 {
		return nil
	}
	// The user's directory is read first and in filename order, so the
	// documents after the change are that directory's, re-sorted, and then
	// everything else as discovered.
	var mine, rest []*config.Document
	seen := map[string]bool{}
	for _, d := range installed {
		if filepath.Dir(filepath.Clean(d.Origin)) != filepath.Clean(dir) {
			rest = append(rest, d)
			continue
		}
		key := filepath.Clean(d.Origin)
		seen[key] = true
		if next, changed := changes[key]; changed {
			if next != nil {
				cp := *next
				cp.Origin = key
				mine = append(mine, &cp)
			}
			continue
		}
		mine = append(mine, d)
	}
	for dest, next := range changes {
		if key := filepath.Clean(dest); !seen[key] && next != nil {
			cp := *next
			cp.Origin = key
			mine = append(mine, &cp)
		}
	}
	sort.Slice(mine, func(i, j int) bool { return filepath.Base(mine[i].Origin) < filepath.Base(mine[j].Origin) })
	before := config.BuildCatalog(installed)
	after := config.BuildCatalog(append(mine, rest...))
	names := make([]string, 0, len(after.Organisations))
	for n := range after.Organisations {
		names = append(names, n)
	}
	sort.Strings(names)
	var out []string
	for _, n := range names {
		o := after.Organisations[n]
		if !o.Declares() || o.Broken == "" || before.Resolvable(n) != nil {
			continue
		}
		out = append(out, fmt.Sprintf("organisation %q (%s) would stop resolving: %s",
			n, config.ShowValue(render.Tilde(after.Origin("organisation", n))), o.Broken))
	}
	return out
}
