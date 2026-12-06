package config

import (
	"encoding/json"
	"os"

	"github.com/bppdddqqqq/antler/internal/envvar"
)

// Assemble is the whole configuration pipeline: load the user's file, discover
// every profile, resolve which project is active, and flatten the precedence
// chain into the effective view.
//
// It replaces ApplyProfile as the one entry point. That matters beyond tidiness:
// ApplyProfile was called from four places and three of them passed one hardcoded
// profile name rather than the resolved profile, so under any other profile `antler whoami`
// and `antler config` -- the two commands you would run to find out which profile
// is active -- both reported the wrong one. One entry point is why that cannot
// recur.
//
// The chain, least specific first:
//
//	built-in < org defaults < ~/.config/antler/config.json sections
//	        < project settings < config.json projects.<name>.settings
//	        < .antler.json settings < $ANTLER_* < CLI flag
//
// mergeUnder keeps whatever a more specific layer already said, so the calls
// below run most-specific-first: the user's file is already in place from
// Load, then the marker, then the project, then the organisation.
func Assemble(in ResolveInput) (*Config, error) {
	c, err := Load(Path())
	if err != nil {
		return nil, err
	}
	found, err := DiscoverAll()
	if err != nil {
		return nil, err
	}

	if in.Cwd == "" && !in.SkipMarker {
		if wd, err := os.Getwd(); err == nil {
			in.Cwd = wd
		}
	}
	if in.EnvProject == "" {
		in.EnvProject = envvar.Get("PROJECT")
	}
	if in.DefaultProj == "" {
		in.DefaultProj = c.DefaultProject
	}
	if in.DefaultOrg == "" {
		in.DefaultOrg = c.DefaultOrganisation
	}
	if in.Tracked == nil {
		in.Tracked = GitTracked
	}
	if in.MainCheckout == nil && !in.SkipMarker {
		in.MainCheckout = GitMainCheckout
	}
	if in.FindRepo == nil && !in.SkipMarker {
		in.FindRepo = FindRepoProject
	}
	return AssembleFrom(c, Path(), found, in)
}

// AssembleFrom is Assemble over what it is handed: the person's own
// configuration user (as Load or Parse returned it; nil means none, the
// built-in defaults), the name userOrigin its project entries are reported
// under, the profiles and project configs found, and the selection in. It is
// the loader for a caller with no desktop to discover -- an app that holds
// its documents itself -- and Assemble is it with the desktop's reads in
// front.
//
// The resolution and the effective view depend on nothing read from the
// process: no environment variable, no working directory, no file the caller
// did not point at. in is taken as given, so a field left empty stays empty
// -- $ANTLER_PROJECT is not consulted for EnvProject, nor the user's
// defaultOrganisation for DefaultOrg, nor os.Getwd for Cwd. What in itself
// points at is the caller's choice: a Cwd is walked up for markers, and the
// FindRepo, MainCheckout and Tracked functions run as given (nil: not asked;
// SkipMarker skips the walk).
// The whole call is not quite free of the process, and two reads remain:
//
//   - Resolve's "cannot tell which project" error names Path(), the desktop
//     config file, as the place to settle a default. Only that message's text
//     depends on it.
//   - A "~" in a declared root, and a path shown back with "~", fall back to
//     os.UserHomeDir() when in.HomeDirectory is empty. A caller that sets
//     HomeDirectory avoids that fallback.
//
// user is taken over, not copied: the returned Config is user, assembled.
func AssembleFrom(user *Config, userOrigin string, found *Discovery, in ResolveInput) (*Config, error) {
	c := user
	if c == nil {
		c = builtin()
	}
	if found == nil {
		found = &Discovery{}
	}
	// The person's own configuration before any layer merges into it, which
	// ForBound builds another bound organisation's view from.
	c.base = c.copy()
	cat := BuildCatalog(found.Docs)
	cat.addProjectConfigs(found.Projects)
	// Ruling 16: a skipped pack is reported where every other problem with
	// the installed configuration is, so `antler context --list` and doctor.sh
	// say it without a command of their own.
	cat.Clashes = append(cat.Clashes, found.Warnings...)
	// Not Clashes (ruling 13): see Catalog.Deprecations.
	cat.Deprecations = profileDeprecations(found.Docs)
	cat.applyUserProjects(c.Projects, userOrigin)

	res, resErr := cat.Resolve(in)
	if resErr != nil {
		// NOT fatal. `antler context --list` is how you diagnose an ambiguous or
		// clashing setup, and dying here made it unreachable in exactly the
		// situation it exists for. `antler --help` and `antler config` are no use
		// dead either. The error is carried instead, and reported by whoever
		// actually needs a source to talk to.
		c.Catalog, c.ResolutionErr = cat, resErr
		return c, nil
	}

	// Before any profile layer merges into c.Eff, so a profile's own
	// "sources" block -- if one somehow existed -- could never be read here
	// instead of the user's.
	res.applyAccountEmails(c.Eff)

	c.Catalog = cat
	c.finish(res)
	return c, nil
}

// copy is c with an effective view of its own, for ForBound to layer a
// bound organisation over. Projects is shared and read only; base is nil.
func (c *Config) copy() *Config {
	n := *c
	n.Eff = c.Eff.clone()
	n.base = nil
	n.boundBuilt, n.boundFor = nil, boundOwner{}
	return &n
}

// finish layers the resolution res acts under over c -- the person's own
// configuration, with c.Catalog set -- and fills everything read from the
// result. Assemble runs it for the run's resolution; ForBound for another
// bound organisation's.
func (c *Config) finish(res *Resolution) {
	c.Resolution = res
	if org, ok := c.Catalog.Organisations[res.Org]; ok {
		c.AlwaysShowFields = org.AlwaysShowFields
		c.applyLayers(res, org)
	}
	c.showBoardInForce()
	c.Description = descriptionFor(c.Catalog, res)
	c.Targets = targetsOf(res)

	// The typed Bitbucket fields are conveniences over the effective view, so
	// they are filled from it after every layer has landed -- not before.
	if c.Bitbucket.Project == "" {
		c.Bitbucket.Project = c.Eff.String("bitbucket", "project")
	}
	if len(c.Bitbucket.Repos) == 0 {
		c.Bitbucket.Repos = c.Eff.Strings("bitbucket", "repos")
	}
}

// showBoardInForce puts the board antler tui draws into the effective view's
// tui section, when a project layer supplied it: antler config printing the
// person's global sections while antler tui planned a project's is #155 the
// other way round. Only sections, refetchMinutes and hide move, each when its own
// winning layer is a project's; theme and mouse are the person's, as written.
// It reads the resolution alone, so it holds whether or not the organisation
// is in the catalog.
func (c *Config) showBoardInForce() {
	b := c.board()
	sections, sl, refetch, rl := b.sections, b.sectionsLayer, b.refetch, b.refetchLayer
	fromProject := func(layer int) bool { return layer == boardUserProject || layer == boardProjectConfig }
	if !fromProject(sl) && !fromProject(rl) && !fromProject(b.hideLayer) {
		return
	}
	if c.Eff == nil {
		c.Eff = newEffective()
	}
	order, block := []string(nil), map[string]json.RawMessage{}
	if raw, ok := c.Eff.raw["tui"]; ok {
		if o, m, err := decodeOrderedObject(raw); err == nil {
			order, block = o, m
		}
	}
	put := func(k string, v any) {
		b, err := json.Marshal(v)
		if err != nil {
			return
		}
		if _, ok := block[k]; !ok {
			order = append(order, k)
		}
		block[k] = b
	}
	if fromProject(sl) {
		if raw := c.boardLayer(sl).sectionsRaw; raw != nil {
			put("sections", raw)
		} else {
			put("sections", sections)
		}
	}
	if fromProject(rl) {
		put("refetchMinutes", *refetch)
	}
	if fromProject(b.hideLayer) {
		put("hide", b.hide)
	}
	c.Eff.set("tui", encodeOrdered(order, block))
}

// applyLayers merges the scoped layers over the user's own config, then the
// organisation-wide ones under it.
//
// The split is by SCOPE, not by which file a value came from. A project entry
// and a .antler.json marker each name the thing they apply to, so they beat the
// bare sections seeded from config.json, which name nothing -- the principle
// TestAProjectsSettingsStillBeatAnOverlay already states for overlays, finally
// applied to the layer it had never reached. An organisation's defaults name
// no narrower scope than the user does, so they stay underneath, which is what
// "user config beats profile" has always meant. The organisation-wide layers
// are the organisation's own and then every ancestor's it extends, so a child's
// key beats its parent's and a key the child never mentions is inherited.
func (c *Config) applyLayers(res *Resolution, org Organisation) {
	// Least specific of the scoped layers first, so the most specific lands
	// last: the person's own override of a project outranks the project's
	// file, and a marker in this directory outranks both.
	if res.Project != "" {
		// The definition the resolution used -- the catalog's, or a
		// repository file's, which never enters the catalog. A Resolution
		// built by hand carries none, and its name is the catalog's.
		//
		// Each scoped layer reaches a bound organisation other than the
		// primary only as far as the kind rule lets it (ruling 5).
		if res.project != nil {
			c.mergeSectionsOver(c.kindSections(res.project.Settings, res))
		} else if p, ok := c.Catalog.Projects[res.Project]; ok {
			c.mergeSectionsOver(c.kindSections(p.Settings, res))
		}
		c.mergeSectionsOver(c.kindSections(c.Catalog.userSettings[res.Project], res))
	}
	if res.marker != nil {
		c.mergeSectionsOver(c.kindSections(res.marker.Settings, res))
	}
	// The organisation then each ancestor, nearest first (ruling 4). A
	// Config built by hand with no catalog, or a name the catalog does not
	// know, is the organisation alone -- which is also exactly the chain of
	// one that extends nothing.
	layers := []Organisation{org}
	if c.Catalog != nil {
		if ls := c.Catalog.Layers(org.Name); len(ls) > 0 {
			layers = ls
		}
	}
	// The organisation's defaults are the least specific layer and therefore
	// the one whose key order the output follows -- the Python implementation's BUILTIN_CONFIG
	// in the same role. Up a chain that is the FARTHEST ancestor's defaults,
	// then each nearer layer's new sections in its own order. Anything only
	// the user's file mentions goes after.
	var order []string
	seen := map[string]bool{}
	for i := len(layers) - 1; i >= 0; i-- {
		if o, _, err := decodeOrderedObject(layers[i].Defaults); err == nil {
			for _, k := range o {
				if !seen[k] {
					seen[k] = true
					order = append(order, k)
				}
			}
		}
	}
	// Most specific layer first, since mergeUnder keeps what is already
	// there: an organisation's overlays, then its defaults, then the same for
	// its parent, and so on up. Within one organisation the later-discovered
	// overlay goes first: the user's own file outranks one that arrived
	// earlier on the search path, for the same reason the search path is
	// ordered the way it is.
	for _, l := range layers {
		for i := len(l.Overlays) - 1; i >= 0; i-- {
			c.mergeSections(l.Overlays[i])
		}
		c.mergeSections(l.Defaults)
	}
	c.Eff.reorderUnder(order)
}

// userOnlySection is the one section no profile layer may fold into the
// effective view (#155). Config.TUI is read from the user's own file and from
// nowhere else, so a tui block on a project entry, a marker or a profile is
// never what antler tui plans. Merging it anyway made `antler config` report a
// dashboard the program does not use. Skipped rather than refused, because
// the rule it enforces is docs/configuration.md's "only your own config file
// supplies them", which has always been silent about the others.
const userOnlySection = "tui"

// mergeSections folds one raw settings object into the effective view, section
// by section, in the order the document wrote them.
func (c *Config) mergeSections(raw []byte) {
	if len(raw) == 0 {
		return
	}
	order, sections, err := decodeOrderedObject(raw)
	if err != nil {
		// A malformed settings block is the profile parser's to reject; by
		// here it has already been accepted, so there is nothing useful to
		// say and dropping it would be worse than ignoring it.
		return
	}
	for _, k := range order {
		if k == userOnlySection {
			continue
		}
		c.Eff.mergeUnder(k, sections[k])
	}
}

// mergeSectionsOver is mergeSections for a layer that names a scope: same
// section-by-section fold, but its keys win.
func (c *Config) mergeSectionsOver(raw []byte) {
	if len(raw) == 0 {
		return
	}
	order, sections, err := decodeOrderedObject(raw)
	if err != nil {
		return
	}
	for _, k := range order {
		if k == userOnlySection {
			continue
		}
		c.Eff.mergeOver(k, sections[k])
	}
}

// descriptionFor is the root help's one-liner. It comes from the document that
// declared the active organisation, not from whichever profile happened to
// load last -- with several profiles installed, the wrong one would describe
// the tool as belonging to a company the user is not currently working for.
func descriptionFor(cat *Catalog, res *Resolution) string {
	origin := cat.Origin("organisation", res.Org)
	for _, d := range cat.Docs {
		if d.Origin == origin && d.Description != "" {
			return d.Description
		}
	}
	for _, d := range cat.Docs {
		if d.Description != "" {
			return d.Description
		}
	}
	return ""
}

// targetsOf flattens a resolution back into the target list.
//
// Named for each source's KIND rather than its own name, because that column
// is what whoami prints and what the parity fixture compares byte for byte.
// That one override is why this goes through Source.Target() and then renames
// the field, rather than building the literal itself: a hand-rolled literal
// here is exactly the fifth call site Target() was written to retire, and it
// had already dropped AccountEmail -- the field whose absence shows up as
// Basic auth sent with an empty username, which reads as a bad token.
//
// This is the last thing holding Target alive; it goes when whoami moves to
// roles.
func targetsOf(res *Resolution) []Target {
	var out []Target
	for _, role := range res.SortedRoles() {
		s := res.Roles[role]
		t := s.Target()
		t.Name = s.Kind
		out = append(out, t)
	}
	return out
}
