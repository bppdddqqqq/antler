package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/internal/setup"
	"github.com/bppdddqqqq/antler/internal/state"
	pkgclient "github.com/bppdddqqqq/antler/pkg/client"
	"github.com/bppdddqqqq/antler/pkg/config"
)

func contextRegistration() registration {
	return registration{
		spec: Spec{
			Name: "context",
			Flags: []Flag{
				{Long: "--list", Kind: Bool, Help: "every discovered source, organisation and project, and the file it came from"},
				{Long: "--init", Kind: Bool, Mutates: true, MutatesScope: scopeConfig, Help: "pin this clone to what resolved -- pick it with --for -- by writing " + config.MarkerName + " at the repository root, excluded locally"},
				{Long: "--clear", Kind: Bool, Mutates: true, MutatesScope: scopeConfig, Help: "remove this clone's " + config.MarkerName},
				{Long: "--force", Kind: Bool, Mutates: true, MutatesScope: scopeConfig, Help: "replace an existing " + config.MarkerName},
				{Long: "--tracked", Kind: Bool, Mutates: true, MutatesScope: scopeConfig, Help: "with --init: write a marker meant to be committed -- only for an organisation that declares trace: tracked"},
				{Long: "--export", Kind: String, Mutates: true, MutatesScope: scopeConfig, Help: "write what resolved to this new file for another device, its tokens included and NOT encrypted"},
			},
		},
		help: "show which project, organisation and sources are active, and why",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, "show which project, organisation and sources are active, and why", runContext)
		},
	}
}

func runContext(env *Env, spec Spec, flags flagLookup, args []string) error {
	c := env.Cfg
	if c.Catalog == nil {
		return fmt.Errorf("no profiles were discovered")
	}
	// Before --list too: --list --tracked would otherwise list and say
	// nothing about the flag it ignored.
	if flags.Bool("tracked") && !flags.Bool("init") {
		return fmt.Errorf("--tracked only goes with --init")
	}
	if flags.String("export") != "" && (flags.Bool("list") || flags.Bool("init") || flags.Bool("clear")) {
		return fmt.Errorf("--export goes alone; run --list, --init or --clear separately")
	}
	// --list before the resolution check on purpose: it is the command for
	// working out why resolution failed, so it has to run when it has.
	if flags.Bool("list") {
		return contextList(env, c)
	}
	if flags.Bool("init") && flags.Bool("clear") {
		return fmt.Errorf("--init and --clear are opposites; pass one")
	}
	// --clear before the resolution check too: a marker naming an
	// organisation that is no longer installed fails resolution, and
	// removing it is the way out.
	if flags.Bool("clear") {
		return contextClear(env)
	}
	// "Nothing resolved" is an answer here and not a failure: a caller asks
	// whether a directory is placed, and an ambiguous one is simply not. Any
	// other resolution error is a rule that fired and failed, and stays one.
	if asJSON, _ := env.jsonMode(); asJSON && !flags.Bool("init") && flags.String("export") == "" &&
		(c.ResolutionErr == nil || errors.Is(c.ResolutionErr, config.ErrNothingResolved)) {
		return contextShowJSONOut(env, c)
	}
	if c.ResolutionErr != nil {
		return resolutionFailure(c)
	}
	if path := flags.String("export"); path != "" {
		return contextExport(env, path)
	}
	if flags.Bool("init") {
		return contextInit(env, flags)
	}
	return contextShow(env, c)
}

// contextInit writes the per-clone marker. It touches only local state -- the
// same class as `log --seen` and `log watch` -- so it takes no confirmation
// gate and no --yes.
//
// It saves what this run resolved to, which makes --for the way to choose:
// `antler --for toolchain context --init`. The marker is a saved --for, so
// the command that writes one takes the flag that means the same thing,
// rather than a second flag of its own that could only name a project. A
// resolution with a project saves the project, one with only an organisation
// saves that -- the toolchain's own profile declares no projects at all.
// Either is written qualified, so a project and an organisation later
// sharing the name cannot make the marker ambiguous.
//
// --tracked writes the marker meant to be committed instead (ruling 12): only
// where every bound organisation's own profile declares trace: tracked, at
// 0644, and with no exclude line -- see contextInitTracked.
func contextInit(env *Env, flags flagLookup) error {
	r := env.Cfg.Resolution
	// A marker saying project:p would lose the narrowing, and one saying
	// org:o would leave the project, so neither is written.
	if r != nil && r.Narrowed {
		return fmt.Errorf(`a marker places a clone in a project or an organisation; it cannot save --for narrowing to "%s" within project "%s" -- run it without --for to pin the project`,
			config.ShowValue(r.Org), config.ShowValue(r.Project))
	}
	name := "org:" + r.Org
	if r.Project != "" {
		name = "project:" + r.Project
	}
	tracked := flags.Bool("tracked")
	if tracked && r.Trace != config.TraceTracked {
		return fmt.Errorf("--tracked writes a marker meant to be committed, and %s is trace: none -- "+
			"its repositories carry no trace of antler; run antler context --init without --tracked", config.ShowValue(r.Org))
	}
	retry := "--for " + name + " context --init"
	if tracked {
		retry += " --tracked"
	}
	dir, err := markerHome(retry)
	if err != nil {
		return err
	}
	// The same selection already pinned here -- typically a clone pinned
	// before the registry existed -- is recorded without rewriting the
	// marker, so the re-run that release note asks for needs no --force.
	// Not under --force, which asked for the write (and the exclude line)
	// whatever the marker says.
	//
	// The exclude step still runs: a marker written by hand was never
	// excluded, and leaving it visible to git is the confidentiality rail
	// broken by the one path that rewrites nothing.
	if m, _ := config.ReadMarkerAt(dir); m != nil && m.Name() == name && !flags.Bool("force") {
		if recordPin(env, dir) {
			fmt.Fprintf(env.Stdout, "\nalready pinned to %s; recorded so ./install.sh enables its organisation's skills here\n", config.ShowValue(name))
		} else {
			fmt.Fprintf(env.Stdout, "\nalready pinned to %s\n", config.ShowValue(name))
		}
		// A committable marker is not excluded: that is what --tracked asked
		// for. A line the person already has is said, never removed.
		if tracked {
			sayHiddenBy(env, config.MarkerExcludedBy(dir))
			return nil
		}
		_, err := config.ExcludeMarker(dir)
		return err
	}
	if tracked {
		return contextInitTracked(env, dir, name, flags.Bool("force"))
	}
	path, excluded, err := config.WriteMarker(dir, name, flags.Bool("force"))
	if path != "" {
		recordPin(env, dir)
		// Each value through config.ShowValue: a directory name can carry a
		// line break, and a split line here could forge one of antler's own.
		fmt.Fprintf(env.Stdout, "\nwrote %s  (%s, because %s)\n",
			config.ShowValue(path), config.ShowValue(name), config.ShowValue(r.Reason))
		switch {
		case excluded:
			fmt.Fprintf(env.Stdout, "  excluded via the git exclude file for this working tree, never .gitignore -- that one is tracked\n")
		case err == nil:
			// Only say "not inside a git working tree" when that is actually
			// why nothing was excluded. An I/O failure (e.g. a read-only
			// .git/info) is a real error below, not the absence of a repo --
			// telling the user the wrong one first would send them looking
			// for a repository that is right there.
			fmt.Fprintf(env.Stdout, "  not inside a git working tree; add %s to that clone's .git/info/exclude yourself, never to .gitignore\n", config.MarkerName)
		}
	}
	return err
}

// contextInitTracked writes the committable marker. Nothing here touches the
// exclude file: an exclude line already hiding the marker is the person's,
// so it is named rather than removed.
func contextInitTracked(env *Env, dir, name string, force bool) error {
	r := env.Cfg.Resolution
	path, hiddenBy, err := config.WriteTrackedMarker(dir, name, force)
	if err != nil {
		return err
	}
	recordPin(env, dir)
	fmt.Fprintf(env.Stdout, "\nwrote %s  (%s, because %s) -- meant to be committed, since %s is trace: tracked\n",
		config.ShowValue(path), config.ShowValue(name), config.ShowValue(r.Reason), config.ShowValue(r.Org))
	sayHiddenBy(env, hiddenBy)
	return nil
}

// sayHiddenBy names the exclude file keeping a committable marker out of git
// status, when one does.
func sayHiddenBy(env *Env, hiddenBy string) {
	if hiddenBy == "" {
		return
	}
	fmt.Fprintf(env.Stdout, "  %s already lists %s, so git will not show it; commit it with git add -f %s, or remove that line\n",
		config.ShowValue(hiddenBy), config.MarkerName, config.MarkerName)
}

// recordPin adds dir to the pinned-clone registry ./install.sh reads to
// enable an organisation's skills there, and reports whether it did.
//
// Only the command that writes a marker records it. The registry cannot be
// filled at resolution time instead, which would know about every pinned
// clone for free, because a read command never writes state -- `antler
// status` and the MCP server both promise it. And a failure is said and
// swallowed: it is bookkeeping, and the marker it describes is written.
func recordPin(env *Env, dir string) bool {
	if err := state.RecordPin(state.PinsPath(), dir); err != nil {
		fmt.Fprintf(env.Stderr, "antler: could not record %s for ./install.sh: %v; its organisation's skills will not be enabled there until it is\n", config.ShowValue(dir), err)
		return false
	}
	return true
}

// contextClear removes the marker --init would have written, and forgets the
// clone in the registry. It is the way out of a pin, listed in --help beside
// the way in. A recorded clone whose marker was deleted by hand still has an
// entry to forget, so only "nothing here and nothing recorded" is an error.
func contextClear(env *Env) error {
	dir, err := markerHome("context --clear")
	if err != nil {
		return err
	}
	removed, err := config.RemoveMarker(dir)
	for _, p := range removed {
		fmt.Fprintf(env.Stdout, "\nremoved %s\n", config.ShowValue(p))
	}
	forgot, ferr := state.ForgetPin(state.PinsPath(), dir)
	if ferr != nil {
		fmt.Fprintf(env.Stderr, "antler: could not forget %s in the pinned-clone registry: %v\n", config.ShowValue(dir), ferr)
	}
	var none *config.NoMarkerError
	if errors.As(err, &none) && forgot {
		fmt.Fprintf(env.Stdout, "\nforgot %s\n", config.ShowValue(dir))
		return nil
	}
	return err
}

// markerHome is where --init and --clear act: the repository root, refused in
// a linked worktree (see config.MarkerHome for both reasons). retry is the
// command to run in the main checkout instead, carrying the name --init was
// given, so following the hint pins what was asked for rather than whatever
// resolves there.
func markerHome(retry string) (string, error) {
	wd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	dir, main := config.MarkerHome(wd, config.GitMainCheckout)
	if main != "" {
		return "", fmt.Errorf("%s is a linked worktree of %s, which it resolves through already;\n"+
			"  act on the clone there instead:  cd %s && antler %s",
			config.ShowValue(dir), config.ShowValue(main), config.ShowValue(main), retry)
	}
	return dir, nil
}

func contextShow(env *Env, c *config.Config) error {
	r := c.Resolution
	out := env.Stdout
	project := r.Project
	if project == "" {
		project = "-"
	}
	fmt.Fprintf(out, "\n  project       %s\n", project)
	fmt.Fprintf(out, "  organisation  %s\n", r.Org)
	// Only when the project binds more than one, so every single-organisation
	// setup reads exactly as it did. Declared rather than Bound, so one that
	// does not resolve is named here rather than left out unsaid.
	declared := contextDeclared(r)
	if len(declared) > 1 {
		names := make([]string, len(declared))
		for i, o := range declared {
			names[i] = config.ShowValue(o)
			switch {
			case o == r.Primary:
				names[i] += " (primary)"
			case unboundBlockErr(c, r, o) != nil:
				names[i] += " (does not resolve)"
			}
		}
		fmt.Fprintf(out, "  bound         %s\n", strings.Join(names, ", "))
	}
	// Only when it extends something, so an organisation that does not
	// reads exactly as it did. Nearest first, the order the roles resolve in.
	org := c.Catalog.Organisations[r.Org]
	if len(org.Lineage) > 0 {
		fmt.Fprintf(out, "  extends       %s\n", config.ShowValue(strings.Join(org.Lineage, " -> ")))
	}
	fmt.Fprintf(out, "  because       %s\n", r.Reason)
	// Each only when it applies, so every setup with no project config, no
	// override and no tracked organisation reads exactly as it did (ruling
	// 14). Absence of the trace line means none, as in a profile.
	if r.ProjectFile != "" {
		fmt.Fprintf(out, "  config        %s\n", config.ShowValue(render.Tilde(r.ProjectFile)))
	}
	if from := c.Catalog.UserSettingsFor(r.Project); from != "" {
		fmt.Fprintf(out, "  settings      projects.%s.settings in %s\n", config.ShowValue(r.Project), config.ShowValue(render.Tilde(from)))
	}
	if r.Trace == config.TraceTracked {
		fmt.Fprintf(out, "  trace         tracked\n")
	}
	fmt.Fprintln(out)
	printRoleRows(out, c.Catalog, r)
	// Every other organisation the project binds, after the acting one's:
	// reads route to it only by a ref or --for, and writes never default
	// to it, which is what its heading says.
	for _, o := range declared {
		if o == r.Org {
			continue
		}
		fmt.Fprintf(out, "\n  %s -- read only unless a ref or --for names it\n", config.ShowValue(o))
		if err := unboundBlockErr(c, r, o); err != nil {
			fmt.Fprintf(out, "  (does not resolve: %s)\n", config.ShowValue(firstLine(errors.Unwrap(err).Error())))
			continue
		}
		bc, err := c.ForBound(o)
		if err != nil {
			fmt.Fprintf(out, "  (does not resolve: %s)\n", config.ShowValue(firstLine(err.Error())))
			continue
		}
		printRoleRows(out, bc.Catalog, bc.Resolution)
	}
	for _, w := range r.Warnings {
		fmt.Fprintf(out, "\n  warning: %s\n", w)
	}
	printBehindNotices(env)
	return nil
}

// contextDeclared is every organisation the resolution binds, primary
// first: Declared, which keeps one that does not resolve, else Bound.
func contextDeclared(r *config.Resolution) []string {
	if len(r.Declared) > 0 {
		return r.Declared
	}
	return r.Bound
}

// printRoleRows is one organisation's resolved roles, one row each, as
// antler context prints them.
func printRoleRows(out io.Writer, cat *config.Catalog, r *config.Resolution) {
	org := cat.Organisations[r.Org]
	for _, role := range r.SortedRoles() {
		s := r.Roles[role]
		// Each value is a profile's text, shown escaped where it could break
		// or disguise the line; byte-identical for printable input.
		row := fmt.Sprintf("  %-8s %-14s %-32s %s", role, config.ShowValue(s.Name), config.ShowValue(s.Host), config.ShowValue(s.Kind))
		// An inherited role names the ancestor that filled it; a role the
		// organisation declares itself is the row it always was.
		if from := org.RoleFrom[role]; from != "" && from != r.Org {
			row += "  (from " + config.ShowValue(from) + ")"
		}
		fmt.Fprintln(out, row)
	}
	if len(r.Roles) == 0 {
		fmt.Fprintf(out, "  (no roles filled)\n")
	}
}

// printBehindNotices ends antler context with each git pack a fetch found
// behind. Nothing is printed when none is, so a machine with no pack -- and
// every golden -- reads exactly as it did. The fetch itself is doctor.sh's
// or pack update's: a read never makes one (ruling 7).
func printBehindNotices(env *Env) {
	lines := behindNotices()
	if len(lines) == 0 {
		return
	}
	fmt.Fprintln(env.Stdout)
	for _, l := range lines {
		fmt.Fprintf(env.Stdout, "  %s\n", l)
	}
}

// contextShowDoc is `antler context --json`: what resolved for this
// directory and whether the person placed it there.
type contextShowDoc struct {
	Project      string `json:"project"`
	Organisation string `json:"organisation"`
	Rule         string `json:"rule"`
	// Placed is true only when a marker, a repository file or a root chose
	// this resolution (config.Rule.Placed), never for --for, $ANTLER_PROJECT
	// or a default.
	Placed bool   `json:"placed"`
	Reason string `json:"reason"`
	// Repo is the configured code repository this checkout's origin names,
	// by the rule a one-repo command picks it with (repoFromOrigin, #202);
	// "" outside a checkout or when the origin names none. A single
	// configured repository is not assumed: the PR review orchestrator reads
	// this to know which repository the clone it runs in is, and a wrong
	// guess would review one repository's pull requests in another's clone.
	Repo string `json:"repo"`
}

// contextShowJSONOut prints the resolution as data. A resolution that failed
// prints the empty document and exits 0, since a directory nothing selected is
// unplaced rather than an error. Only that case reaches it with an error.
func contextShowJSONOut(env *Env, c *config.Config) error {
	doc := contextShowDoc{}
	if r := c.Resolution; c.ResolutionErr == nil && r != nil {
		doc = contextShowDoc{Project: r.Project, Organisation: r.Org, Rule: string(r.Rule),
			Placed: r.Rule.Placed(), Reason: r.Reason}
		if section := env.settingSection(config.RoleCode); section != "" {
			doc.Repo = repoFromOrigin(env.originURL(), c.Eff.Strings(section, "repos"))
		}
	}
	_, err := render.Emit(env.Stdout, doc, true)
	return err
}

// contextListJSON is --list in machine-readable form.
//
// It exists because the setup scripts need to know which credentials the
// discovered profiles ask for, and there was nowhere to learn that: the human
// table omits credentialKey entirely, and both setup-tokens.sh and doctor.sh
// carried the shipped profile's three keys as a literal here-string. A second
// profile's tokens then had nowhere to live, which is the last of the three
// things issue #32 named as blocking.
//
// A credentialKey is a Keychain SERVICE name, not a secret -- doctor.sh has
// always printed it. Nothing here reads a token.
type contextJSON struct {
	Profiles      []profileJSON      `json:"profiles"`
	Sources       []sourceJSON       `json:"sources"`
	Organisations []organisationJSON `json:"organisations"`
	Projects      []projectJSON      `json:"projects"`
	// Warnings are what the text listing prints under "warning:": a key a
	// profile carries that this antler ignores, a name defined twice.
	// doctor.sh reports them, so an empty list is [] rather than null.
	Warnings []string `json:"warnings"`
	// Markers is every clone `antler context --init` pinned on this machine,
	// re-read and re-resolved now, so a marker edited or deleted since is
	// reported as it is. install.sh and doctor.sh iterate it, so it is []
	// rather than null, and these field names are their contract.
	Markers []markerJSON `json:"markers"`
	// Packs is pack list --json's rows: every installed pack, then each
	// profile directory read with no manifest. install.sh and doctor.sh
	// find a pack's plugins here (ruling 18), so it is [] rather than null.
	Packs []packRow `json:"packs"`
	// Deprecations is one line per profile still carrying a projects block.
	// Kept out of Warnings, which doctor.sh reports, so a block that still
	// loads under every 3.x is said only where the catalog is listed; []
	// rather than null.
	Deprecations []string `json:"deprecations"`
	// SetAside is each pack project not read because its pack does not
	// declare its primary (Catalog.SetAside): an install from before that
	// rule enabled the other organisation's plugin in its roots, so the
	// scripts look there for what is still enabled. [] rather than null.
	SetAside []setAsideJSON `json:"setAside"`
}

type setAsideJSON struct {
	Project      string   `json:"project"`
	Organisation string   `json:"organisation"`
	Roots        []string `json:"roots"`
}

type markerJSON struct {
	Dir          string `json:"dir"`             // the recorded clone (main checkout toplevel)
	File         string `json:"file"`            // marker path, "" when it is gone
	For          string `json:"for"`             // the selection as written
	Project      string `json:"project"`         // "" for an org pin
	Organisation string `json:"organisation"`    // "" when it does not resolve
	Error        string `json:"error,omitempty"` // why not: "no marker", the resolution error
	// Trace is the strictest trace of what the marker resolves to, "" when
	// it does not resolve. install.sh and doctor.sh judge a clone by it.
	Trace string `json:"trace"`
}

// pinnedClones reads the registry and answers each entry as it stands now.
// Nothing here fails the listing: an unreadable registry warns and reads as
// empty, and a clone that went away is an entry carrying why.
func pinnedClones(env *Env, cat *config.Catalog) []markerJSON {
	out := []markerJSON{}
	for _, dir := range state.LoadPins(state.PinsPath(), env.Stderr) {
		e := markerJSON{Dir: dir}
		m, err := config.ReadMarkerAt(dir)
		switch {
		case err != nil:
			e.Error = firstLine(err.Error())
		case m == nil:
			e.Error = "no marker"
		default:
			e.File, e.For = m.Path, m.Name()
			if project, org, err := cat.ResolveName(e.For); err != nil {
				e.Error = firstLine(err.Error())
			} else {
				e.Project, e.Organisation = project, org
				e.Trace = cat.TraceFor(project, org)
			}
		}
		out = append(out, e)
	}
	return out
}

type profileJSON struct {
	Name   string `json:"name"`
	Origin string `json:"origin"`
}

type sourceJSON struct {
	Name          string `json:"name"`
	Kind          string `json:"kind"`
	Host          string `json:"host"`
	CredentialKey string `json:"credentialKey"`
	// Contract is what this source RESOLVES to, pinned or not, so doctor.sh
	// always has something to compare a probe against. Pinned says whether
	// the source asserted it. The two are separate fields because "asserts
	// nothing yet" and "asserts this and the server disagrees" are different
	// reports, and a single field could not distinguish them.
	Contract string `json:"contract"`
	Pinned   bool   `json:"pinned"`
	// Version is what the source CLAIMS its server release is, empty when it
	// claims nothing. It drives nothing here either; doctor.sh prints it.
	Version string `json:"version"`
	Origin  string `json:"origin"`
	// Deployment is the resolved contract's ("dc", "cloud" or "saas"; ""
	// when no contract serves the source) and Public the source's own
	// declaration. doctor.sh probes a host by them -- /status is an
	// Atlassian endpoint -- and words a host that does not answer by them,
	// rather than keeping a copy of the contract table.
	Deployment string `json:"deployment"`
	Public     bool   `json:"public"`
	// Placeholder is whether the host is still one of an example's
	// placeholders (setup.IsPlaceholderHost), which no credential is asked
	// for or sent to: doctor.sh skips its probe and says to set the address,
	// and keeps no host list of its own to decide that.
	Placeholder bool `json:"placeholder"`
}

type organisationJSON struct {
	Name   string            `json:"name"`
	Roles  map[string]string `json:"roles"`
	Origin string            `json:"origin"`
	// Trace is the effective one: an undeclared trace reads "none".
	Trace string `json:"trace"`
	// Extends is the parent as declared, "" when none.
	Extends string `json:"extends"`
	// Lineage is every ancestor, nearest first; [] when none or when the
	// chain does not resolve. install.sh and doctor.sh enable each one's
	// plugin, so a broken chain enables no parent: an organisation whose
	// extends is set and whose lineage is empty is one that does not resolve.
	Lineage []string `json:"lineage"`
	// Resolvable is Catalog.Resolvable's answer: false for an overlay,
	// which declares nothing, and for a chain that does not build.
	// install.sh and doctor.sh read it rather than working it out again.
	Resolvable bool `json:"resolvable"`
	// CrossPack is each organisation plugin from outside this organisation's
	// pack that install.sh enables in its clones through its lineage (task
	// 9b): the organisation is a pack's, and an extends on its chain leaves
	// that pack -- for another pack's organisation, or one the person's
	// profiles or $ANTLER_PROFILE_PATH declare. [] when none, never null. doctor.sh names each
	// one; antler decides which pack declares what, the scripts never do.
	CrossPack []crossPackJSON `json:"crossPack"`
	// Plugin is where install.sh and doctor.sh take org-<name> from
	// (orgPlugin): {"marketplace": <pack>} for a pack's organisation whose
	// pack ships it, "checkout" only for an organisation no pack declares,
	// null for a pack's organisation that gets none. Always present: the
	// scripts read a missing key as null, which enables nothing.
	Plugin any `json:"plugin"`
}

// crossPackJSON is one organisation plugin a lineage reaches in another
// pack: the plugin and the pack (marketplace) it comes from, and the
// extends that leaves the organisation's own pack, with that pack.
type crossPackJSON struct {
	Plugin string `json:"plugin"`
	// Pack is the pack the plugin comes from; "" when no pack declares the
	// ancestor, whose plugin is then the checkout's if it ships one.
	Pack string `json:"pack"`
	// Source is where the ancestor is declared: "pack", "profiles" (the
	// person's profiles directory) or "profile-path" (anywhere else on
	// the search path: $ANTLER_PROFILE_PATH).
	Source      string `json:"source"`
	Through     string `json:"through"`
	Extends     string `json:"extends"`
	ThroughPack string `json:"throughPack"`
}

type projectJSON struct {
	Name         string   `json:"name"`
	Organisation string   `json:"organisation"`
	Roots        []string `json:"roots"`
	Origin       string   `json:"origin"`
	Trace        string   `json:"trace"`
	// Location is "profile" for a profile's projects block, "central" for
	// projects/<name>.json. A repository's file never enters the catalog,
	// so the listing is the same from inside a clone.
	Location string `json:"location"`
	// Also is every organisation the project binds beside its own, as
	// declared: [] when none, never null.
	Also []string `json:"also"`
	// AlsoEnabled is the part of Also whose organisation plugins -- each
	// with its ancestors' -- install.sh and doctor.sh enable in the
	// project's clones: [] when none, never null. antler decides it
	// (alsoEnabled); the scripts never do.
	AlsoEnabled []string `json:"alsoEnabled"`
	// Skills is each skill plugin install.sh enables in the project's
	// clones and the pack marketplace it comes from: [] when none, never
	// null. antler decides it (projectSkills); the scripts never do.
	Skills []projectSkillJSON `json:"skills"`
}

func contextListJSON(env *Env, c *config.Config) error {
	cat := c.Catalog
	doc := contextJSON{
		Profiles:      []profileJSON{},
		Sources:       []sourceJSON{},
		Organisations: []organisationJSON{},
		Projects:      []projectJSON{},
		Warnings:      append([]string{}, cat.Clashes...),
		Markers:       pinnedClones(env, cat),
		Packs:         packRows(env),
		Deprecations:  append([]string{}, cat.Deprecations...),
		SetAside:      []setAsideJSON{},
	}
	for _, d := range cat.Docs {
		doc.Profiles = append(doc.Profiles, profileJSON{Name: d.Name, Origin: d.Origin})
	}
	for _, x := range cat.SetAside {
		doc.SetAside = append(doc.SetAside, setAsideJSON{Project: x.Project, Organisation: x.Organisation,
			Roots: append([]string{}, x.Roots...)})
	}
	for _, n := range sortedNames(cat.Sources) {
		s := cat.Sources[n]
		// A source that cannot be resolved at all still appears, with an
		// empty contract: `antler context --list` is what somebody runs to find
		// out WHY a source does not work, so it must not drop the broken one.
		ct, pinned, _ := pkgclient.ContractFor(s)
		doc.Sources = append(doc.Sources, sourceJSON{
			Name: n, Kind: s.Kind, Host: s.Host, CredentialKey: s.CredentialKey,
			Contract: ct.ID, Pinned: pinned, Version: s.Version,
			Origin:     cat.Origin("source", n),
			Deployment: ct.Deployment, Public: s.Public,
			Placeholder: setup.IsPlaceholderHost(s.Host),
		})
	}
	for _, n := range sortedNames(cat.Organisations) {
		o := cat.Organisations[n]
		roles := map[string]string{}
		for _, role := range config.AllRoles {
			if src, ok := o.Roles[role]; ok {
				roles[string(role)] = src
			}
		}
		lineage := append([]string{}, o.Lineage...)
		doc.Organisations = append(doc.Organisations, organisationJSON{
			Name: n, Roles: roles, Origin: cat.Origin("organisation", n),
			Trace: cat.TraceOf([]string{n}), Extends: o.Extends, Lineage: lineage,
			Resolvable: cat.Resolvable(n) == nil,
			CrossPack:  crossPack(cat, n, doc.Packs),
			Plugin:     orgPlugin(cat, n, doc.Packs),
		})
	}
	for _, n := range sortedNames(cat.Projects) {
		p := cat.Projects[n]
		roots := p.Roots
		if roots == nil {
			roots = []string{}
		}
		skills, unskilled := projectSkills(cat, n, p, doc.Packs)
		doc.Warnings = append(doc.Warnings, unskilled...)
		enabled, withheld := alsoEnabled(cat, n, p)
		doc.Warnings = append(doc.Warnings, withheld...)
		doc.Projects = append(doc.Projects, projectJSON{
			Name: n, Organisation: p.Organisation, Roots: roots, Origin: cat.Origin("project", n),
			Trace: cat.TraceFor(n, ""), Location: p.Location,
			Also: append([]string{}, p.Also...), AlsoEnabled: enabled, Skills: skills,
		})
	}
	_, err := render.Emit(env.Stdout, doc, true)
	return err
}

func contextList(env *Env, c *config.Config) error {
	if asJSON, _ := env.jsonMode(); asJSON {
		return contextListJSON(env, c)
	}
	out, cat := env.Stdout, c.Catalog
	// Every section below opens on its own blank line; this one is the
	// profile rows', so a machine with none prints no second one.
	if len(cat.Docs) > 0 {
		fmt.Fprintln(out)
	}
	for _, d := range cat.Docs {
		fmt.Fprintf(out, "  profile  %-12s %s\n", config.ShowValue(d.Name), config.ShowValue(d.Origin))
	}
	section := func(title string, names []string, line func(string) string) {
		if len(names) == 0 {
			return
		}
		fmt.Fprintf(out, "\n  %s\n", title)
		for _, n := range names {
			fmt.Fprintf(out, "    %s\n", line(n))
		}
	}
	section("sources", sortedNames(cat.Sources), func(n string) string {
		s := cat.Sources[n]
		// The contract is shown only when the source DECLARED it. An
		// undeclared source printing the id it happens to resolve to would be
		// asserting something it never claimed, which is the whole reason D2
		// gives that case no pseudo-id.
		//
		// Appended after the origin rather than widened into the kind column:
		// "jira @jira-cloud" overflows %-10s and pushes every following column
		// out of line, which is the shape of defect wrap_text already cost
		// this repo once. Every undeclared row stays byte-identical.
		// Every value on a row is a profile's text: shown escaped where it
		// could break or disguise the line (config.ShowValue).
		line := fmt.Sprintf("%-14s %-10s %-32s %s", config.ShowValue(n), config.ShowValue(s.Kind), config.ShowValue(s.Host),
			config.ShowValue(cat.Origin("source", n)))
		if _, pinned, err := pkgclient.ContractFor(s); pinned && err == nil {
			line += "  @" + s.Contract
		}
		return line
	})
	section("organisations", sortedNames(cat.Organisations), func(n string) string {
		o := cat.Organisations[n]
		var roles []string
		for _, role := range config.AllRoles {
			if src, ok := o.Roles[role]; ok {
				roles = append(roles, string(role)+"="+src)
			}
		}
		line := fmt.Sprintf("%-14s %-40s %s", config.ShowValue(n), config.ShowValue(strings.Join(roles, " ")),
			config.ShowValue(cat.Origin("organisation", n)))
		// Each only when it applies, so a row that extends nothing and is
		// not tracked stays byte-identical.
		if o.Extends != "" {
			line += "  extends " + config.ShowValue(o.Extends)
		}
		// Not nested under Extends: an organisation is broken only through
		// its own extends or an ancestor's, but if that ever stops being
		// true the row must still say so.
		if o.Broken != "" {
			line += "  (does not resolve)"
		}
		if cat.TraceOf([]string{n}) == config.TraceTracked {
			line += "  trace tracked"
		}
		return line
	})
	// The same answer --json gives, so the two views agree. Packs are read
	// only when a project lists skills: every other listing reads nothing
	// it did not before.
	skills, unskilled := map[string][]projectSkillJSON{}, []string(nil)
	var packs []packRow
	for _, n := range sortedNames(cat.Projects) {
		p := cat.Projects[n]
		_, withheld := alsoEnabled(cat, n, p)
		unskilled = append(unskilled, withheld...)
		if len(p.Skills) == 0 {
			continue
		}
		if packs == nil {
			packs = packRows(env)
		}
		var w []string
		skills[n], w = projectSkills(cat, n, p, packs)
		unskilled = append(unskilled, w...)
	}
	section("projects", sortedNames(cat.Projects), func(n string) string {
		p := cat.Projects[n]
		line := fmt.Sprintf("%-14s %-14s %-30s %s", config.ShowValue(n), config.ShowValue(p.Organisation),
			config.ShowValue(strings.Join(p.Roots, " ")), config.ShowValue(cat.Origin("project", n)))
		// Appended rather than widened into the organisation column, the way
		// an organisation row's extends is: a row binding no other
		// organisation stays byte-identical, and no column moves.
		if len(p.Also) > 0 {
			line += "  also " + shownList(p.Also)
		}
		if len(skills[n]) > 0 {
			line += "  skills " + shownSkills(skills[n])
		}
		return line
	})
	// Only when something is recorded, so a machine that has pinned nothing
	// prints exactly what it always did.
	pins := pinnedClones(env, cat)
	if len(pins) > 0 {
		fmt.Fprintf(out, "\n  pinned clones\n")
		for _, p := range pins {
			fmt.Fprintln(out, pinnedRow(p))
		}
	}
	// Where it looked, always: this is the command every "nothing resolved"
	// message sends a person to, and with nothing found it used to print
	// nothing at all and exit 0 -- the dead end it was meant to explain (E1).
	fmt.Fprintf(out, "\n  searched for profiles in\n")
	for _, l := range config.SearchPath() {
		fmt.Fprintf(out, "    %s  (%s)\n", config.ShowValue(l.Dir), searchedAs(l))
	}
	if noProfiles(c) {
		what := "no profiles found"
		if len(cat.Docs) > 0 {
			what = "no profile declares an organisation"
		}
		fmt.Fprintf(out, "\n  %s, so there is nothing to act on\n%s\n", what, noProfilesNextSteps(false))
	}
	for _, w := range append(append([]string(nil), cat.Clashes...), unskilled...) {
		fmt.Fprintf(out, "\n  warning: %s\n", w)
	}
	for _, d := range cat.Deprecations {
		fmt.Fprintf(out, "\n  deprecated: %s\n", d)
	}
	printBehindNotices(env)
	return nil
}

// searchedAs is what one search-path directory is, for context --list: whose
// it is, and whether it is there at all -- the user's own directory is absent
// until the first profile is imported, which is the case this line is for.
func searchedAs(l config.SearchLocation) string {
	what, absent := "your profiles", "; not there yet"
	switch {
	case l.Pack != "":
		what, absent = "pack "+config.ShowValue(l.Pack), "; not there"
	case l.FromEnv:
		what, absent = "$ANTLER_PROFILE_PATH", "; not there"
	}
	if st, err := os.Stat(l.Dir); err != nil || !st.IsDir() {
		return what + absent
	}
	return what
}

func sortedNames[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// pinnedRow is one pinned clone as the text listing prints it. Each field is
// a clone's own text -- its directory, its marker's selection, an error that
// may echo either -- so each is shown through config.ShowValue: a value that
// could break or disguise the row is quoted rather than printed.
func pinnedRow(p markerJSON) string {
	sel, why := p.For, p.Organisation
	if sel == "" {
		sel = "-"
	}
	if p.Error != "" {
		why = p.Error
	}
	return fmt.Sprintf("    %s  %s  %s", config.ShowValue(render.Tilde(p.Dir)), config.ShowValue(sel), config.ShowValue(why))
}

// shownList is names joined for one row of a listing, each through
// config.ShowValue: a name that could break the row is quoted on its own,
// and an ordinary list prints exactly as strings.Join would.
func shownList(names []string) string {
	shown := make([]string, len(names))
	for i, n := range names {
		shown[i] = config.ShowValue(n)
	}
	return strings.Join(shown, ", ")
}
