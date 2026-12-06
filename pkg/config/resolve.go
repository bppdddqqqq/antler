package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Resolution is which project and organisation a command is acting on, which
// source fills each role, and -- as importantly -- why.
//
// Reason is not decoration. Seven rules is more than anyone holds in their head,
// so every resolution can say which one fired; `antler context` prints it, and it
// is the difference between "the wrong Jira" being a mystery and being a
// one-line answer.
//
// Rule is the same answer as data: Reason is prose for a person and its
// wording may change, so a program asks Rule.
type Resolution struct {
	Project string // "" when resolved to a bare organisation
	// Org is the organisation ACTING this run: the project's primary, or
	// the bound organisation --for narrowed to. Roles are Org's.
	Org      string
	Roles    map[Role]Source
	Reason   string
	Rule     Rule
	Warnings []string

	ProjectFile string // the project config in play; "" for a profile block or no project
	Location    string // LocationCentral | LocationRepository | LocationProfile | ""
	Trace       string // TraceNone | TraceTracked
	Shadowed    string // the central file a repository file replaced, "" otherwise

	Primary  string   // the project's primary; Org when no project
	Bound    []string // primary first, then also; [Org] when no project
	Narrowed bool     // --for narrowed this run to Org within Project
	// Declared is every organisation the project binds as written, primary
	// first: Bound plus any "also" organisation that does not resolve. Only
	// a reader that must SAY an organisation was left out reads it -- an
	// --all-orgs fan-out, which reports one as its own failed block rather
	// than dropping it silently. Nothing routes through it.
	Declared []string

	// marker is the .antler.json that was in play, if any. Its settings enter
	// the precedence chain above the project's and below the user's file.
	marker *Marker
	// project is the definition used: the catalog's entry, or a
	// repository's .antler/project.json, which never enters the catalog.
	project *Project
	// bound is the adopted repository file's organisations, nil otherwise.
	bound []string
}

// Rule names which of Resolve's rules selected a resolution.
type Rule string

const (
	RuleFor            Rule = "for"
	RuleEnv            Rule = "env"
	RuleMarker         Rule = "marker"
	RuleRepoFile       Rule = "repository-file"
	RuleRoots          Rule = "roots"
	RuleDefaultProject Rule = "default-project"
	RuleDefaultOrg     Rule = "default-organisation"
	RuleSoleOrg        Rule = "sole-organisation"
)

// Placed is whether the rule read where the person put the directory -- a
// marker, a repository file or a root -- rather than a selection or a
// default that names an organisation wherever it is run. A caller deciding
// whether anything should appear in a directory asks this, so a rule must not
// join the set unless the person's own placement chose it.
func (r Rule) Placed() bool {
	return r == RuleMarker || r == RuleRepoFile || r == RuleRoots
}

// Source returns the source filling a role, if one does.
//
// Nil-safe on purpose. A Config whose resolution FAILED carries a nil
// Resolution and a non-nil ResolutionErr, and that is a legitimate state --
// `antler context --list` exists to be run in it. Every caller guarding the nil
// itself is one caller away from a panic in the situation the tool is meant to
// help with, so a resolution that resolved nothing answers "no source" rather
// than crashing.
func (r *Resolution) Source(role Role) (Source, bool) {
	if r == nil {
		return Source{}, false
	}
	s, ok := r.Roles[role]
	return s, ok
}

// RepositorySettingsCarry is whether a layer that arrives with a clone -- the
// adopted repository .antler/project.json, or the marker's settings -- sets
// <section>.<key>. A profile and a central project config never count: they
// are the organisation's or the person's own.
//
// It is asked because the effective view keeps no per-key provenance
// (Effective merges the layers into one value per key), so "did this value
// come from the repository?" can only be asked of the layers themselves. It
// parallels the rail that refuses jenkins settings outright in a repository
// file or a marker (projectconfig.go's jenkinsSettingsPaths, marker.go's
// ReadMarkerAt): a key that steers reads may arrive with a clone, but a caller
// that lets it steer a WRITE asks this first and refuses when it is true.
//
// Keys are compared with strings.EqualFold and every repeated object is seen,
// for the reason forbiddenPaths gives: the decoder would match a case variant,
// and a map keeps only the last of two repeats. Erring that way answers true
// more often, which only ever makes a caller refuse.
//
// Nil-safe as Source is: a nil Resolution answers false.
func (r *Resolution) RepositorySettingsCarry(section, key string) bool {
	if r == nil {
		return false
	}
	if r.project != nil && r.project.Location == LocationRepository && settingsCarry(r.project.Settings, section, key) {
		return true
	}
	return r.marker != nil && settingsCarry(r.marker.Settings, section, key)
}

// settingsCarry is whether a settings document, sections keyed by source kind,
// names key in section. Malformed JSON answers what was read before the fault;
// the layer was decoded once already, and one that does not decode enters no
// effective view.
func settingsCarry(raw json.RawMessage, section, key string) bool {
	if len(raw) == 0 {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	found := false
	// depth 0 is the settings object, 1 a section, 2 a key in it.
	var value func(depth int, inSection bool) error
	value = func(depth int, inSection bool) error {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		switch tok {
		case json.Delim('{'):
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return err
				}
				k, _ := kt.(string)
				switch {
				case depth == 0 && strings.EqualFold(k, section):
					if err := value(1, true); err != nil {
						return err
					}
					continue
				case depth == 1 && inSection && strings.EqualFold(k, key):
					found = true
				}
				if err := value(depth+1, false); err != nil {
					return err
				}
			}
			_, err = dec.Token()
			return err
		case json.Delim('['):
			for dec.More() {
				if err := value(depth+1, false); err != nil {
					return err
				}
			}
			_, err = dec.Token()
			return err
		}
		return nil
	}
	_ = value(0, false)
	return found
}

// applyAccountEmails fills each resolved source's AccountEmail from the
// USER's own config -- never a profile's, which is why Source.AccountEmail is
// tagged json:"-" and cannot arrive any other way. eff must be the effective
// view as Load left it, before any profile layer has been merged in, so a
// profile's own "sources" block -- if it somehow had one -- could never
// satisfy this.
//
// A source with no entry under sources.<name> keeps an empty string; that is
// not an error here, and nothing refuses an empty one yet: no shipped source
// needs an email, so this fills a field nothing reads. See
// Source.AccountEmail for why it is carried rather than dropped.
func (r *Resolution) applyAccountEmails(eff *Effective) {
	if r == nil {
		return
	}
	sources := eff.Section("sources")
	for role, s := range r.Roles {
		entry, _ := sources[s.Name].(map[string]any)
		if entry == nil {
			continue
		}
		if email, ok := entry["accountEmail"].(string); ok {
			s.AccountEmail = email
			r.Roles[role] = s
		}
	}
}

// ResolveInput is everything the six rules read. Passed in rather than read
// from the environment inside, so the rule table can be tested without
// setting environment variables or changing directory.
type ResolveInput struct {
	For           string // --for
	EnvProject    string // $ANTLER_PROJECT
	Cwd           string
	DefaultProj   string // defaultProject from the user config
	DefaultOrg    string // defaultOrganisation from the user config
	Tracked       TrackedPredicate
	MainCheckout  MainCheckoutFunc // nil: never look past a linked worktree
	SkipMarker    bool             // for tests that are not exercising the walk-up
	HomeDirectory string
	FindRepo      func(dir string) *RepoProject // nil: no repository walk
}

// Resolve applies the seven rules in order, first match wins.
//
//	1  --for <name>                    -> "--for flag"
//	2  $ANTLER_PROJECT                    -> "ANTLER_PROJECT"
//	3  nearest .antler.json walking up    -> ".antler.json at <dir>"
//	   or .antler/project.json, nearer    -> ".antler/project.json at <dir>"
//	   wins, the marker in one directory
//	4  cwd under a project's roots     -> "roots match"
//	   3 and 4 again from the main checkout, when cwd is a linked
//	   worktree and neither fired there  -> the same reason, plus
//	                                        " (main checkout of this worktree)"
//	5  defaultProject in user config      -> "config default"
//	6  defaultOrganisation in user config -> "config default organisation"
//	7  exactly one org, no projects       -> "sole organisation"
//
// Rule 7 is what keeps a single-organisation setup working with nothing
// selected and nothing configured. If nothing matches and more than one
// organisation exists, this returns an error listing the candidates rather
// than picking one: guessing which company's Jira to write to is not a
// recoverable mistake.
//
// Rule 6 is what makes shipping more than one organisation possible at all.
// Rule 7 stops firing the moment a second one exists, so before this every
// command outside a declared root refused as ambiguous -- which meant adding a
// profile to the repo broke every existing user who had not configured
// anything. The lever lives in the USER's config rather than in a profile on
// purpose: which organisation someone belongs to is a fact about them, and a
// repo that shipped the answer would be picking one company as the real one.
func (c *Catalog) Resolve(in ResolveInput) (*Resolution, error) {
	r, err := c.resolve(in)
	if err != nil {
		return nil, err
	}
	r.Trace = c.traceOf(r)
	return r, nil
}

// resolve is Resolve's rule table. A repository's .antler/project.json takes
// part in two ways (ruling 7): it is the definition of its project for this
// run whichever rule selects that project, and it competes with the nearest
// marker for rule 3. A file that fails its checks is refused wherever it
// would have been used and named in a warning wherever it was not (ruling 8)
// -- never quietly replaced by a central copy of the same project.
func (c *Catalog) resolve(in ResolveInput) (*Resolution, error) {
	here := c.repoAt(in, in.Cwd)
	// A worktree on a branch without the file is still the clone the main
	// checkout's file describes, for a named selection as for a bare
	// command: --for <its project> there must meet the same file -- refused
	// or used -- rather than the central copy. Asked only when a selection
	// is named and nothing was found from the cwd, so no other run pays
	// for the git call here.
	// An org: selection is skipped: it names no project, so the file
	// could only add a "not used" warning, which is not worth a git call.
	selected := in.For
	if selected == "" {
		selected = in.EnvProject
	}
	if here.rp == nil && selected != "" && !strings.HasPrefix(selected, "org:") && in.FindRepo != nil &&
		in.MainCheckout != nil && in.Cwd != "" {
		if main := in.MainCheckout(in.Cwd); main != "" {
			// Placed by where the person stands as well as by where the
			// file is: a worktree under another project's roots or pin
			// must refuse the file as a plain clone there does.
			here = c.repoAt(in, main, in.Cwd)
		}
	}
	if in.For != "" {
		r, err := c.selectByName(in.For, "--for flag", here)
		if r != nil {
			r.Rule = RuleFor
		}
		if err != nil || r.Project != "" || !c.bindsSeveral(here) {
			return r, err
		}
		// --for named an organisation. Inside a project that binds it beside
		// another, it narrows rather than leaving (spec: "--for <org> inside
		// a project narrows to that bound organisation"). Only --for does: a
		// $ANTLER_PROJECT is set once per shell, and narrowing would make
		// one export mean a different organisation in every directory.
		//
		// A project binding one organisation is every setup before schema
		// 3.3, and there --for <its organisation> leaves the project as it
		// always has: narrowing would bring the project's settings into a
		// run that never read them. That is also why the rest of the rules
		// are asked only when some definition binds several -- an org:
		// selection otherwise pays for no main-checkout git call.
		rest := in
		rest.For = ""
		inner, ierr := c.resolve(rest)
		if ierr != nil || inner.Project == "" || len(inner.Bound) < 2 || !inner.IsBound(r.Org) {
			return r, nil
		}
		return c.narrow(inner, r.Org)
	}
	if in.EnvProject != "" {
		r, err := c.selectByName(in.EnvProject, "ANTLER_PROJECT", here)
		if r != nil {
			r.Rule = RuleEnv
		}
		return r, err
	}
	if in.Cwd != "" {
		if r, ok, err := c.fromDir(in.Cwd, in, "", here); ok || err != nil {
			return r, err
		}
		// A linked worktree usually lives outside the main clone -- a
		// harness's workspace, a sibling directory -- so neither the marker
		// (untracked by design, so never checked out into it) nor a root
		// (the main clone's path) reaches it, and resolution fell through
		// to the user's default: another organisation, said nowhere (#243).
		// Asked only once both have missed, so a run inside a root or under
		// a marker pays for no git call. A repository file is looked for
		// there too: a worktree on a branch that predates the file is still
		// that clone.
		if in.MainCheckout != nil {
			if main := in.MainCheckout(in.Cwd); main != "" {
				there := c.repoAt(in, main)
				if r, ok, err := c.fromDir(main, in, " (main checkout of this worktree)", there); ok || err != nil {
					return r, err
				}
			}
		}
	}
	if in.DefaultProj != "" {
		r, err := c.byName(in.DefaultProj, "config default", nil)
		if r != nil {
			r.Rule = RuleDefaultProject
		}
		return r, err
	}
	if in.DefaultOrg != "" {
		r, err := c.organisation(in.DefaultOrg, "config default organisation")
		if r != nil {
			r.Rule = RuleDefaultOrg
		}
		return r, err
	}
	// Exactly one organisation means there is no question of *whose* Jira --
	// only of which project's settings, and a project narrows settings rather
	// than supplying identity. The design wrote this rule as "one organisation
	// AND no projects", which defeats itself: the shipped profile declares one
	// of each, so the rule never fired and every command outside a declared
	// root refused to run. Projects deliberately do not count here.
	if len(c.Organisations) == 1 {
		for _, name := range sortedKeys(c.Organisations) {
			r, err := c.organisation(name, "sole organisation")
			if r != nil {
				r.Rule = RuleSoleOrg
			}
			return r, err
		}
	}
	return nil, c.ambiguous()
}

// repoInPlay is the repository file a walk found, and why it cannot be used
// when it cannot. The zero value is "no file".
type repoInPlay struct {
	rp  *RepoProject
	bad error
}

// repoAt walks up from dir for a repository file and checks it.
//
// The file's placement is judged from dir and from each of also: every
// directory the person is standing in on the way to it.
func (c *Catalog) repoAt(in ResolveInput, dir string, also ...string) repoInPlay {
	if in.FindRepo == nil || dir == "" {
		return repoInPlay{}
	}
	rp := in.FindRepo(dir)
	if rp == nil {
		return repoInPlay{}
	}
	bad := c.checkRepoProject(rp)
	for _, d := range append([]string{dir}, also...) {
		if bad != nil {
			break
		}
		bad = c.checkPlacement(rp, d, in)
	}
	return repoInPlay{rp: rp, bad: bad}
}

// whose is who put a marker where it is, as far as git can say.
type whose int

const (
	whoseUnknown whose = iota // git could not answer
	whosePerson               // untracked or excluded, or in no repository
	whoseClone                // tracked: it came with the clone or its branch
)

// markerOwner asks git whether the marker at path is tracked by the
// repository holding it -- whichever that is, so a marker a superproject
// committed above a submodule is the superproject's content. A marker with
// no .git entry anywhere above it is in no repository (an exported tarball)
// and is the person's, with no git call. The query goes through gitTracks,
// so it asks about the file whatever its case and is hardened like every
// git call here; anything but a clean answer is whoseUnknown.
func markerOwner(path string) whose {
	if !underGitEntry(filepath.Dir(path)) {
		return whosePerson
	}
	tracked, ok := gitTracks(path)
	switch {
	case !ok:
		return whoseUnknown
	case tracked:
		return whoseClone
	}
	return whosePerson
}

// underGitEntry reports whether dir or a directory above it has a .git
// entry -- a directory in a clone, a file in a worktree or submodule.
func underGitEntry(dir string) bool {
	d, err := filepath.Abs(dir)
	if err != nil {
		return true // cannot tell, so do not claim "no repository"
	}
	for {
		if _, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
			return true
		}
		parent := filepath.Dir(d)
		if parent == d {
			return false
		}
		d = parent
	}
}

// markerPathAt is the marker file ReadMarkerAt would read -- or refuse --
// in dir, or "". Lstat, as ReadMarkerAt does: what is asked about is the
// entry in dir, never what a link in its place points at.
func markerPathAt(dir string) string {
	path := filepath.Join(dir, MarkerName)
	if st, err := os.Lstat(path); err == nil && !st.IsDir() {
		return path
	}
	return ""
}

// within reports whether dir is top or below it.
func within(dir, top string) bool {
	return dir == top || strings.HasPrefix(dir, top+string(os.PathSeparator))
}

// checkPlacement refuses a repository file that would move a directory the
// person has already placed. Two things place one, in rule order:
//
//   - the person's own pin: the nearest .antler.json walking up from the
//     file's directory (from dir instead, when dir is not below it -- a
//     worktree judged against its main checkout's file) that git does not
//     track. An untracked or excluded marker is what `antler context
//     --init` writes; a tracked one came with the clone, or with a
//     superproject above a submodule, so it is skipped and the walk goes
//     on above it. A marker below the file's directory is not consulted:
//     it is nearer than the file, so rule 3 already prefers it;
//   - a known project's roots covering dir -- a profile's, a project
//     config's, or the person's own config.json -- so rule 4 would match.
//
// A cloned file naming another project there, or another organisation,
// would quietly send that clone's writes elsewhere. The same project under
// the same organisation is not a move, and neither is a project of the
// organisation a pin names.
//
// When git cannot say whether a marker is tracked, the marker may refuse
// but never vouch: a disagreeing one refuses the file, an agreeing one is
// passed over, so an unanswerable marker never switches off the roots check.
func (c *Catalog) checkPlacement(rp *RepoProject, dir string, in ResolveInput) error {
	pc := rp.Config
	move := func(under string) error {
		return fmt.Errorf("%s is refused: this directory is under %s; a repository file may not move it to project %q (organisation %s)",
			showValue(rp.Path), under, pc.Name, showValue(pc.Organisations.Primary))
	}
	start := ""
	if !in.SkipMarker {
		start, _ = filepath.Abs(dir)
		if top, err := filepath.Abs(rp.Dir); err == nil && (start == "" || within(start, top)) {
			start = top
		}
	}
	return c.judgePlacement(rp.Path, start, dir, in.HomeDirectory, pc.Name, pc.Organisations.Primary, move)
}

// judgePlacement is checkPlacement's judgement for any selection a clone
// brought -- a repository file, or a marker git tracks: project (empty for
// an organisation) under org, made by the file at subject. start is where
// the walk for the person's pin begins, "" for none; dir is what the roots
// are matched against. nil means nothing the person placed is moved.
func (c *Catalog) judgePlacement(subject, start, dir, home, project, org string, move func(string) error) error {
	if start != "" {
		if decided, err := c.placedByPin(subject, start, project, org, move); decided {
			return err
		}
	}
	placed, ok := c.projectForPath(dir, home)
	if !ok {
		return nil
	}
	known := c.Projects[placed]
	if known.Organisation == org && (placed == project || project == "") {
		return nil
	}
	return move(fmt.Sprintf("project %q (organisation %s) by %s", placed, showValue(known.Organisation), showValue(c.Origin("project", placed))))
}

// placedByPin walks up from start for the person's pin, as checkPlacement
// describes, judging the selection project (empty for an organisation)
// under org that subject makes. decided is false when no pin settles it and
// the roots decide.
func (c *Catalog) placedByPin(subject, start, selProject, selOrg string, move func(string) error) (decided bool, err error) {
	for d := start; d != ""; {
		m, err := ReadMarkerAt(d)
		switch {
		case err != nil:
			// A marker that cannot be read cannot say whether this is a
			// move. Unless it is the clone's own, its error says why.
			if markerOwner(markerPathAt(d)) != whoseClone {
				return true, fmt.Errorf("%s is refused: %w", showValue(subject), err)
			}
		case m != nil && m.Name() != "":
			owner := markerOwner(m.Path)
			if owner == whoseClone {
				break
			}
			project, org, err := c.ResolveName(m.Name())
			if err != nil {
				// The person's pin naming nothing installed places
				// nothing; the roots decide, as rule 4 would. One git
				// cannot vouch for is passed over, so it cannot hide a
				// pin above it.
				if owner == whosePerson {
					return false, nil
				}
				break
			}
			agrees := org == selOrg && (project == "" || project == selProject)
			if !agrees {
				under := fmt.Sprintf("organisation %s by %s", showValue(org), showValue(m.Path))
				if project != "" {
					under = fmt.Sprintf("project %q (organisation %s) by %s", project, showValue(org), showValue(m.Path))
				}
				return true, move(under)
			}
			if owner == whosePerson {
				// The pin is nearer than any root, as rule 3 is before
				// rule 4: it has placed the directory, and roots above
				// it do not move it back.
				return true, nil
			}
		}
		parent := filepath.Dir(d)
		if parent == d {
			return false, nil
		}
		d = parent
	}
	return false, nil
}

// checkMarkerPlacement is checkPlacement for the marker rule 3 chose (final
// review, finding 1). A marker git tracks came with the clone exactly as a
// repository file does, so it may not move a directory the person placed --
// by their own pin above it, or by roots -- to another project or
// organisation. The person's own marker is how a placement is overridden on
// purpose, and is not judged. git is asked only when there is a placement to
// disagree with, so a run in a clone nobody placed pays nothing for this.
// When git cannot say who the marker is, it is refused, as a marker git
// cannot judge never vouches for a repository file.
func (c *Catalog) checkMarkerPlacement(m *Marker, r *Resolution, dir string, in ResolveInput) error {
	var verdict error
	move := func(under string) error {
		to := "organisation " + showValue(r.Org)
		if r.Project != "" {
			to = fmt.Sprintf("project %q (organisation %s)", r.Project, showValue(r.Org))
		}
		verdict = fmt.Errorf("%s is refused: this directory is under %s; a repository file may not move it to %s",
			showValue(m.Path), under, to)
		return verdict
	}
	// The walk starts above the marker: it is the selection being judged,
	// not a pin, and reading it again would ask git about it on every run.
	above := filepath.Dir(m.Dir)
	if above == m.Dir {
		above = ""
	}
	err := c.judgePlacement(m.Path, above, dir, in.HomeDirectory, r.Project, r.Org, move)
	if err == nil {
		return nil
	}
	// Only now is git asked who the marker is. err is the move, or a pin
	// above that cannot be read and so cannot say whether this is one.
	switch markerOwner(m.Path) {
	case whoseClone:
		return err
	case whoseUnknown:
		if err == verdict {
			return fmt.Errorf("%w (git cannot say whether it is the person's own pin or came with the clone)", verdict)
		}
		return err
	}
	return nil // the person's own: never judged
}

// adoptable is the file's definition when it may be used, else nil.
func (f repoInPlay) adoptable() *Project {
	if f.rp == nil || f.bad != nil {
		return nil
	}
	p := f.rp.Config.Project()
	return &p
}

// names reports whether the selection name picks the file's own project. A
// file whose name could not be read names nothing, so only rule 3 refuses it.
func (f repoInPlay) names(name string) bool {
	if f.rp == nil || f.rp.Config == nil {
		return false
	}
	own := f.rp.Config.Name
	return name == own || name == "project:"+own
}

// refusedFor is the refusal of the repository file a selection name picked.
// A bare name that is also an installed organisation's was very likely meant
// as the organisation, which a cloned file of the same name now stands in
// front of inside the clone, so the refusal says how to reach it.
func (c *Catalog) refusedFor(name string, f repoInPlay) error {
	if _, isOrg := c.Organisations[name]; isOrg {
		return fmt.Errorf("%w\n  %q is also an organisation; say org:%s to select it", f.bad, name, showValue(name))
	}
	return f.bad
}

// selectByName is rules 1 and 2: byName, with the repository file offered
// as its project's definition.
func (c *Catalog) selectByName(name, reason string, f repoInPlay) (*Resolution, error) {
	if f.bad != nil && f.names(name) {
		return nil, c.refusedFor(name, f)
	}
	r, err := c.byName(name, reason, f.adoptable())
	if err != nil {
		return nil, err
	}
	if f.rp != nil && f.bad != nil {
		r.Warnings = append(r.Warnings, fmt.Sprintf("%s is not used (%s selected %s): %v",
			showValue(f.rp.Path), reason, showValue(name), f.bad))
	}
	c.settle(r, f)
	return r, nil
}

// settle records a repository file the resolution adopted, and drops the
// user-config line claiming nothing declares a project the file declares.
func (c *Catalog) settle(r *Resolution, f repoInPlay) {
	if f.rp == nil {
		return
	}
	if r.project != nil && r.project.Location == LocationRepository {
		r.ProjectFile, r.Location = f.rp.Path, LocationRepository
		r.bound = f.rp.Config.Bound()
		if _, ok := c.Projects[r.Project]; ok {
			r.Shadowed = c.Origin("project", r.Project)
			r.Warnings = append(r.Warnings, fmt.Sprintf(
				"the central project config for %s (%s) is not used; %s in this repository wins",
				r.Project, showValue(r.Shadowed), showValue(f.rp.Path)))
		}
	}
	if r.Location != LocationRepository {
		return
	}
	if line, ok := c.userOrphans[r.Project]; ok {
		kept := r.Warnings[:0:0]
		for _, w := range r.Warnings {
			if w != line {
				kept = append(kept, w)
			}
		}
		r.Warnings = kept
	}
}

// markerTrace is the trace a committed marker is judged by: the strictest
// of the resolution's and that of the project the person's own placement
// (roots) gives the directory, when one does. A marker selecting a tracked
// organisation must not, by that selection alone, silence the warning about
// itself being committed to a clone the person placed under a none one.
func (c *Catalog) markerTrace(r *Resolution, dir, home string) string {
	trace := c.traceOf(r)
	if placed, ok := c.projectForPath(dir, home); ok && c.TraceFor(placed, "") != TraceTracked {
		return TraceNone
	}
	return trace
}

// traceOf is a resolution's trace: the adopted file's bound organisations
// when a repository file is the definition, else TraceFor's answer.
func (c *Catalog) traceOf(r *Resolution) string {
	if r.bound != nil {
		return c.TraceOf(r.bound)
	}
	return c.TraceFor(r.Project, r.Org)
}

// fromDir is rules 3 and 4 for one directory: the nearest marker or
// repository file walking up from it, then the longest root containing it.
// ok is false when none fired, which is the one answer that lets Resolve go
// on to the next rule. suffix is appended to the reason, so a resolution
// reached through the main checkout says so in `antler context` rather than
// looking like the cwd's own. f is the repository file found from dir.
//
// The marker and the file compete by depth: the deeper directory is nearer,
// and in one directory the marker wins, because a personal pin beats a
// shared file (ruling 7).
func (c *Catalog) fromDir(dir string, in ResolveInput, suffix string, f repoInPlay) (*Resolution, bool, error) {
	var m *Marker
	if !in.SkipMarker {
		found, err := FindMarker(dir)
		if err != nil {
			return nil, false, err
		}
		if found != nil && found.Name() != "" {
			m = found
		}
	}
	if rp := f.rp; rp != nil && (m == nil || len(rp.Dir) > len(m.Dir)) {
		if f.bad != nil {
			return nil, false, f.bad
		}
		reason := fmt.Sprintf("%s/%s at %s%s", RepoProjectDir, RepoProjectFile, showValue(tilde(rp.Dir, in.HomeDirectory)), suffix)
		r, err := c.project(rp.Config.Name, reason, f.adoptable())
		if err != nil {
			return nil, false, err
		}
		c.settle(r, f)
		r.Rule = RuleRepoFile
		return r, true, nil
	}
	if m != nil {
		if f.bad != nil && f.names(m.Name()) {
			return nil, false, c.refusedFor(m.Name(), f)
		}
		reason := fmt.Sprintf("%s at %s%s", MarkerName, showValue(tilde(m.Dir, in.HomeDirectory)), suffix)
		r, err := c.byName(m.Name(), reason, f.adoptable())
		if err != nil {
			return nil, false, err
		}
		if err := c.checkMarkerPlacement(m, r, dir, in); err != nil {
			return nil, false, err
		}
		r.marker = m
		r.Rule = RuleMarker
		c.settle(r, f)
		if rp := f.rp; rp != nil && (rp.Config == nil || r.Project != rp.Config.Name) {
			w := fmt.Sprintf("%s is not used: %s selects %s", showValue(rp.Path), showValue(m.Path), showValue(m.Name()))
			if f.bad != nil {
				w += ": " + f.bad.Error()
			}
			r.Warnings = append(r.Warnings, w)
		}
		r.Warnings = append(r.Warnings, MarkerWarnings(m, in.Tracked, c.markerTrace(r, dir, in.HomeDirectory))...)
		return r, true, nil
	}
	if name, ok := c.projectForPath(dir, in.HomeDirectory); ok {
		r, err := c.byName(name, "roots match"+suffix, nil)
		if r != nil {
			r.Rule = RuleRoots
		}
		return r, err == nil, err
	}
	return nil, false, nil
}

// ResolveName is byName for a caller outside the package: what a marker's
// selection names, as a project (empty for an organisation pin) and the
// organisation it resolves to. It is offered no repository file: a pinned
// clone elsewhere must not resolve through the cwd's.
func (c *Catalog) ResolveName(name string) (project, org string, err error) {
	r, err := c.byName(name, "", nil)
	if err != nil {
		return "", "", err
	}
	return r.Project, r.Org, nil
}

// byName resolves a name that may be a project or an organisation. adopt,
// when not nil, is a repository file's project: it answers for its name in
// place of the catalog's entry, and is a project even when the catalog has
// none of that name.
//
// `project:` / `org:` qualifiers exist for the case where one name is both,
// which is legal -- an organisation and its only project may reasonably share
// a name -- and would otherwise be silently decided by precedence.
func (c *Catalog) byName(name, reason string, adopt *Project) (*Resolution, error) {
	switch {
	case strings.HasPrefix(name, "project:"):
		return c.project(strings.TrimPrefix(name, "project:"), reason, adopt)
	case strings.HasPrefix(name, "org:"):
		return c.organisation(strings.TrimPrefix(name, "org:"), reason)
	}
	_, isProject := c.Projects[name]
	isProject = isProject || (adopt != nil && adopt.Name == name)
	_, isOrg := c.Organisations[name]
	switch {
	case isProject && isOrg:
		return nil, fmt.Errorf("%q is both a project and an organisation; say project:%s or org:%s", name, showValue(name), showValue(name))
	case isProject:
		return c.project(name, reason, adopt)
	case isOrg:
		return c.organisation(name, reason)
	}
	return nil, fmt.Errorf("no project or organisation named %q.\n%s", name, c.candidates())
}

func (c *Catalog) project(name, reason string, adopt *Project) (*Resolution, error) {
	p, ok := c.Projects[name]
	if adopt != nil && adopt.Name == name {
		p, ok = *adopt, true
	}
	if !ok {
		return nil, fmt.Errorf("no project named %q.\n%s", name, c.candidates())
	}
	org, ok := c.Organisations[p.Organisation]
	if !ok {
		return nil, fmt.Errorf("project %q names organisation %q, which no profile declares", name, p.Organisation)
	}
	if err := c.Resolvable(p.Organisation); err != nil {
		return nil, err
	}
	roles, warnings := c.RolesOf(org)
	r := &Resolution{
		Project: name, Org: org.Name, Roles: roles,
		Reason: reason, Warnings: append(warnings, c.Clashes...),
		Location: p.Location, project: &p,
		Primary: org.Name, Bound: c.resolvableBound(p), Declared: p.Bound(),
	}
	if p.Location == LocationCentral {
		r.ProjectFile = p.Origin
	}
	return r, nil
}

func (c *Catalog) organisation(name, reason string) (*Resolution, error) {
	org, ok := c.Organisations[name]
	if !ok {
		return nil, fmt.Errorf("no organisation named %q.\n%s", name, c.candidates())
	}
	if err := c.Resolvable(name); err != nil {
		return nil, err
	}
	roles, warnings := c.RolesOf(org)
	return &Resolution{
		Org: org.Name, Roles: roles,
		Reason: reason, Warnings: append(warnings, c.Clashes...),
		Primary: org.Name, Bound: []string{org.Name}, Declared: []string{org.Name},
	}, nil
}

// resolvableBound is p.Bound() less every "also" organisation Resolvable
// refuses. The primary has already been checked by the caller. A refused one
// is a clash at every load (catalog.go), and is absent here so nothing
// downstream -- a narrowing, a route, a fan-out -- can reach it.
func (c *Catalog) resolvableBound(p Project) []string {
	out := []string{p.Organisation}
	for _, o := range p.Also {
		if c.Resolvable(o) == nil {
			out = append(out, o)
		}
	}
	return out
}

// bindsSeveral reports whether any project this run could resolve to binds
// more than one organisation: a catalog entry, or the repository file found
// from the cwd. Without one no --for can narrow.
func (c *Catalog) bindsSeveral(here repoInPlay) bool {
	if here.rp != nil && here.rp.Config != nil && len(here.rp.Config.Organisations.Also) > 0 {
		return true
	}
	for _, p := range c.Projects {
		if len(p.Also) > 0 {
			return true
		}
	}
	return false
}

// IsBound reports whether org is one of the resolution's bound organisations.
func (r *Resolution) IsBound(org string) bool {
	if r == nil {
		return false
	}
	for _, b := range r.Bound {
		if b == org {
			return true
		}
	}
	return false
}

// projectForPath finds the project whose declared roots contain cwd.
//
// The longest matching root wins, so a project rooted at a subdirectory of
// another project's root is still reachable -- without that, declaring a
// parent directory as one project's root would swallow every clone beneath it.
func (c *Catalog) projectForPath(cwd, home string) (string, bool) {
	abs, err := filepath.Abs(cwd)
	if err != nil {
		return "", false
	}
	// The cwd is matched as given and as the path it resolves to, as a
	// root is below: a clone reached through a symlinked directory is
	// still under the roots that name its real path.
	cwds := []string{abs}
	if real, err := filepath.EvalSymlinks(abs); err == nil && real != abs {
		cwds = append(cwds, real)
	}
	best, bestLen := "", -1
	for _, name := range sortedKeys(c.Projects) {
		for _, root := range c.Projects[name].Roots {
			r := expandHome(root, home)
			if r == "" {
				continue
			}
			// A root is matched as written and as the path it resolves to.
			// git answers a worktree's main checkout with symlinks resolved
			// (#243), while a root is whatever its author typed -- so a root
			// under a symlinked directory missed the main checkout it names,
			// and resolution fell to the default organisation it exists to
			// avoid. The written length ranks, so a nested root still wins.
			forms := []string{r}
			if real, err := filepath.EvalSymlinks(r); err == nil && real != r {
				forms = append(forms, real)
			}
			for _, f := range forms {
				for _, d := range cwds {
					if (d == f || strings.HasPrefix(d, f+string(os.PathSeparator))) && len(r) > bestLen {
						best, bestLen = name, len(r)
					}
				}
			}
		}
	}
	return best, best != ""
}

func (c *Catalog) candidates() string {
	var b strings.Builder
	if len(c.Projects) > 0 {
		b.WriteString("  projects:      " + strings.Join(showValues(sortedKeys(c.Projects)), ", ") + "\n")
	}
	if len(c.Organisations) > 0 {
		b.WriteString("  organisations: " + strings.Join(showValues(sortedKeys(c.Organisations)), ", ") + "\n")
	}
	if b.Len() == 0 {
		return "  no profiles found on the search path."
	}
	return strings.TrimRight(b.String(), "\n")
}

// ErrNothingResolved is what every "no rule fired" failure wraps, so a caller
// can tell "nothing selected this directory" from a rule that fired and
// failed (a marker naming an organisation that is not installed).
var ErrNothingResolved = errors.New("nothing resolved")

// noText is ErrNothingResolved carried as a %w operand without adding words
// to the message.
type noText struct{}

func (noText) Error() string        { return "" }
func (noText) Is(target error) bool { return target == ErrNothingResolved }

// ambiguous is the failure when no rule fired. It never picks a winner.
func (c *Catalog) ambiguous() error {
	if len(c.Organisations) == 0 {
		return fmt.Errorf("no profiles found on the search path, so there is nothing to act on%w", noText{})
	}
	// The last line names the durable fix as well as the per-run ones. Since
	// the repo can ship more than one organisation, the common case for this
	// error is no longer a misconfiguration -- it is somebody who has simply
	// never said which of them is theirs, and telling them only about --for
	// sends them round this loop on every command.
	return fmt.Errorf("cannot tell which project or organisation you mean.\n%s\n"+
		"  select one with --for <name>, $ANTLER_PROJECT, or `antler context --init`\n"+
		"  or settle it once with \"defaultOrganisation\": \"<name>\" in %s%w",
		c.candidates(), Path(), noText{})
}

// expandHome resolves a leading ~ in a declared root. Profiles are written by
// hand and shared between machines, so "~/src/thing" is the natural way to
// write a path and has to work.
func expandHome(p, home string) string {
	if p == "~" || strings.HasPrefix(p, "~"+string(os.PathSeparator)) {
		if home == "" {
			h, err := os.UserHomeDir()
			if err != nil {
				return ""
			}
			home = h
		}
		p = filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(p, "~"), string(os.PathSeparator)))
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return ""
	}
	return abs
}

// tilde collapses $HOME back to ~ for printing, matching what the rest of the
// tool does with paths in output.
func tilde(p, home string) string {
	if home == "" {
		h, err := os.UserHomeDir()
		if err != nil {
			return p
		}
		home = h
	}
	if p == home {
		return "~"
	}
	if strings.HasPrefix(p, home+string(os.PathSeparator)) {
		return "~" + p[len(home):]
	}
	return p
}

// SortedRoles is the roles a resolution filled, in printing order.
func (r *Resolution) SortedRoles() []Role {
	var out []Role
	for _, role := range AllRoles {
		if _, ok := r.Roles[role]; ok {
			out = append(out, role)
		}
	}
	// AllRoles covers every legal role, so anything left is a future one.
	var extra []string
	for role := range r.Roles {
		known := false
		for _, k := range AllRoles {
			if role == k {
				known = true
				break
			}
		}
		if !known {
			extra = append(extra, string(role))
		}
	}
	sort.Strings(extra)
	for _, e := range extra {
		out = append(out, Role(e))
	}
	return out
}
