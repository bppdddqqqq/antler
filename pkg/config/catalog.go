package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
)

// Catalog is every discovered profile's tables, unioned into one.
//
// Union by name, later wins. The alternative -- one profile active at a time --
// is what schema 1 did, and it means a user who wants their own project
// alongside their employer's has to fork the shipped profile and re-fork it on
// every update.
type Catalog struct {
	Sources       map[string]Source
	Organisations map[string]Organisation
	Projects      map[string]Project

	// Origins records which document each name finally came from, so
	// `antler context --list` can say where a value was defined.
	Origins map[string]string
	// Clashes are names defined more than once, plus other configuration
	// problems that deserve a warning rather than a hard failure -- an
	// overlay naming an organisation no profile ever declares roles for is
	// the other member. Reported, never fatal: a deliberate override is the
	// reason later-wins exists, and the user is told rather than
	// second-guessed; an orphan overlay is told about for the same reason,
	// through the same channel, rather than a second one.
	Clashes []string
	// Deprecations is one line per profile still carrying a projects block
	// (ruling 13). Kept apart from Clashes on purpose: those reach antler
	// context, every resolution's warnings and doctor.sh, and a block that
	// still loads under every 3.x is said where the catalog is listed.
	Deprecations []string
	// SetAside is each pack project not read because its pack does not
	// declare its primary -- a projects/*.json (addProjectConfigs) or a
	// profile block (BuildCatalog) installed before pack add refused one.
	// Its roots are where an install from before that rule enabled the
	// other organisation's plugin, so the scripts look there for what is
	// still enabled (`context --list --json`'s setAside).
	SetAside []SetAsideProject
	// Docs is every document that contributed, in search-path order.
	Docs []*Document

	// userSettings is the user's own projects.<name>.settings, by project
	// name, for applyLayers to merge between the project's settings and a
	// marker's. Keyed by name whether or not the catalog declares it: a
	// project defined only by a clone's .antler/project.json never enters
	// the catalog, and the person's override applies to it all the same.
	userSettings map[string]json.RawMessage
	// userConfig is the file userSettings came from, for UserSettingsFor.
	userConfig string
	// userOrphans is the clash line for each user projects entry the
	// catalog does not declare, by name, so a resolution that adopts a
	// repository file declaring that name can drop a line that is false
	// there.
	userOrphans map[string]string
}

func newCatalog() *Catalog {
	return &Catalog{
		Sources:       map[string]Source{},
		Organisations: map[string]Organisation{},
		Projects:      map[string]Project{},
		Origins:       map[string]string{},
	}
}

// pendingOverlay is an overlay whose organisation had not been declared yet
// when the overlay was discovered -- a sorted directory listing does not put
// roles-bearing profiles before the overlays that target them ("acme-fields.json"
// sorts before "acme.json"). It is claimed by that organisation's own
// declaration, wherever it turns up later on the search path.
type pendingOverlay struct {
	defaults []json.RawMessage
	origins  []string
}

// BuildCatalog unions documents in order. Later documents win.
func BuildCatalog(docs []*Document) *Catalog {
	c := newCatalog()
	c.Docs = docs
	pending := map[string]*pendingOverlay{}
	for _, d := range docs {
		c.Clashes = append(c.Clashes, d.Warnings...)
	}
	// Refused at install (ruling 6), reported here: a conflict can still
	// arrive through $ANTLER_PROFILE_PATH or a hand-copied file, and making
	// it fatal at load would stop a setup that works today.
	c.Clashes = append(c.Clashes, CredentialKeyConflicts(docs)...)
	for _, d := range docs {
		if d.Unloaded {
			// A skipped pack's claims are never part of the union: what it
			// declares does not resolve (Phase 2 ruling 16), so it cannot
			// be a parent either. Discovery keeps them out of Docs; this is
			// the second line.
			continue
		}
		for _, name := range sortedKeys(d.Sources) {
			c.note("source", name, d.Origin, func() bool { _, ok := c.Sources[name]; return ok })
			c.Sources[name] = d.Sources[name]
		}
		for _, name := range sortedKeys(d.Organisations) {
			incoming := d.Organisations[name]
			if !incoming.Declares() {
				// An entry with neither roles nor extends is an overlay: a field
				// mapping for an organisation some other profile declares,
				// never a second way to define one. If the organisation is
				// already in the catalog, fold the overlay straight into it.
				// If it is not there YET, the declaration may still arrive
				// later on the search path, so the overlay is queued rather
				// than manufactured into an organisation of its own -- a
				// roleless organisation in the catalog is the phantom that
				// broke every command downstream, far from here.
				if existing, ok := c.Organisations[name]; ok {
					existing.Overlays = append(existing.Overlays, incoming.Defaults)
					c.Organisations[name] = existing
				} else {
					p := pending[name]
					if p == nil {
						p = &pendingOverlay{}
						pending[name] = p
					}
					p.defaults = append(p.defaults, incoming.Defaults)
					p.origins = append(p.origins, d.Origin)
				}
				continue
			}
			// A declaration (roles or extends). Carry forward whatever this
			// name already accumulated before assigning over it: a prior
			// declaration's own Overlays (this is a genuine clash between two
			// full profiles, noted below exactly as any other clash is) and
			// any overlay that arrived as an orphan before this declaration
			// did. Replacing the organisation must not discard either.
			if existing, ok := c.Organisations[name]; ok {
				incoming.Overlays = existing.Overlays
			}
			if p, ok := pending[name]; ok {
				incoming.Overlays = append(incoming.Overlays, p.defaults...)
				delete(pending, name)
			}
			c.note("organisation", name, d.Origin, func() bool { _, ok := c.Organisations[name]; return ok })
			incoming.declared, incoming.declaredShow = incoming.Roles, incoming.AlwaysShowFields
			c.Organisations[name] = incoming
		}
		for _, name := range sortedKeys(d.Projects) {
			// A pack's block whose organisation that pack does not declare is
			// set aside, as a projects/*.json is (addProjectConfigs): pack add
			// refuses one now, and this is the copy installed before it did.
			if pack := PackOf(d.Origin); pack != "" && !c.PackDeclares(pack, d.Projects[name].Organisation) {
				c.Clashes = append(c.Clashes, foreignPrimaryNotRead(name, d.Origin, d.Projects[name].Organisation, pack))
				c.SetAside = append(c.SetAside, SetAsideProject{Project: name, Organisation: d.Projects[name].Organisation,
					Roots: d.Projects[name].Roots, Origin: d.Origin})
				continue
			}
			c.note("project", name, d.Origin, func() bool { _, ok := c.Projects[name]; return ok })
			c.Projects[name] = d.Projects[name]
		}
	}
	// Any overlay still pending named an organisation that no profile, on the
	// whole search path, ever declared roles for -- a typo, or a fragment
	// imported for a profile that was never installed. Silently dropping it
	// would hide exactly that mistake, and turning it into an organisation of
	// its own would trade one silent failure for a worse one (see above), so
	// it is surfaced the same way a name clash is.
	for _, name := range sortedKeys(pending) {
		p := pending[name]
		c.Clashes = append(c.Clashes, fmt.Sprintf(
			"organisation %q: overlaid by %s, but no profile declares its roles",
			name, strings.Join(showValues(p.origins), ", ")))
	}
	// Last, after the union: lineage always follows the declaration that
	// won (ruling 7), and every catalog built anywhere carries it.
	c.resolveLineage()
	return c
}

func (c *Catalog) note(kind, name, origin string, exists func() bool) {
	key := kind + ":" + name
	if exists() {
		c.Clashes = append(c.Clashes, fmt.Sprintf("%s %q defined in %s and %s; %s wins",
			kind, name, showValue(c.Origins[key]), showValue(origin), showValue(origin)))
	}
	c.Origins[key] = origin
}

// addProjectConfigs puts the central project configs into the catalog,
// after BuildCatalog: a project config beats a profile's projects entry of
// the same name wherever that profile sits on the search path, because the
// deprecated form never wins (ruling 6). Among the configs, later wins --
// and the person's own directory is last (Discovery.Projects).
//
// A clash is said through note, like any other, unless the two definitions
// bind different organisations: then the line says so, because the project
// and its writes have moved to another server, which "X wins" alone hides.
//
// A pack's project whose primary that pack does not declare is set aside
// with a warning (fix round 2). pack add and pack update refuse one now; this
// is the copy installed before they did, and taking it would have install.sh
// enable another organisation's plugin in roots this pack chose.
func (c *Catalog) addProjectConfigs(pcs []*ProjectConfig) {
	kept := pcs[:0:0]
	for _, pc := range pcs {
		if pack := ProjectPackOf(pc.Origin); pack != "" && !c.PackDeclares(pack, pc.Organisations.Primary) {
			c.Clashes = append(c.Clashes, foreignPrimaryNotRead(pc.Name, pc.Origin, pc.Organisations.Primary, pack))
			c.SetAside = append(c.SetAside, SetAsideProject{Project: pc.Name, Organisation: pc.Organisations.Primary,
				Roots: pc.Roots, Origin: pc.Origin})
			continue
		}
		kept = append(kept, pc)
	}
	pcs = kept
	for _, pc := range pcs {
		c.Clashes = append(c.Clashes, pc.Warnings...)
		name := pc.Name
		key := "project:" + name
		if prev, ok := c.Projects[name]; ok && prev.Organisation != pc.Organisations.Primary {
			c.Clashes = append(c.Clashes, fmt.Sprintf("project %q: %s binds it to organisation %s, %s to organisation %s; %s wins",
				name, showValue(c.Origins[key]), showValue(prev.Organisation),
				showValue(pc.Origin), showValue(pc.Organisations.Primary), showValue(pc.Origin)))
			c.Origins[key] = pc.Origin
		} else {
			c.note("project", name, pc.Origin, func() bool { return ok })
		}
		c.Projects[name] = pc.Project()
	}
	// Ruling 2: an "also" that does not resolve costs that organisation's
	// sources for this project and nothing else -- the project still
	// resolves for its primary (Phase 4 ruling 6). Only the definition that
	// won is judged: a losing one binds nothing. Lineage is already built
	// (BuildCatalog), so Resolvable sees a broken chain.
	for _, pc := range pcs {
		if c.Projects[pc.Name].Origin != pc.Origin {
			continue
		}
		for _, o := range pc.Organisations.Also {
			err := c.Resolvable(o)
			if err == nil {
				continue
			}
			why := "which no profile declares"
			var unres *UnresolvableError
			if errors.As(err, &unres) {
				why = "which does not resolve: " + unres.Reason
			}
			c.Clashes = append(c.Clashes, fmt.Sprintf("project %q binds organisation %q, %s; its sources are not read for this project",
				pc.Name, o, why))
		}
	}
}

// WithProjectConfigs is addProjectConfigs for a caller that builds a catalog
// of its own to ask which projects an organisation serves: a pack's gate,
// before the pack installs.
func (c *Catalog) WithProjectConfigs(pcs []*ProjectConfig) {
	c.addProjectConfigs(pcs)
}

// UserSettingsFor is the person's own config file when its
// projects.<project>.settings applies to project, and "" when none does.
// `antler context` names it: an override merged key by key is otherwise
// invisible in what a run resolved to.
func (c *Catalog) UserSettingsFor(project string) string {
	if project == "" {
		return ""
	}
	if _, ok := c.userSettings[project]; !ok {
		return ""
	}
	return c.userConfig
}

// profileDeprecations is Catalog.Deprecations for docs: one line per
// profile whose projects block is not empty, its projects sorted.
func profileDeprecations(docs []*Document) []string {
	var out []string
	for _, d := range docs {
		if d.Unloaded || len(d.Projects) == 0 {
			continue
		}
		name := d.Name
		if name == "" {
			name = d.Origin
		}
		out = append(out, fmt.Sprintf(
			"profile %s declares projects %s in its projects block, which is deprecated; move each to projects/<name>.json -- in a pack, or %s%c",
			showValue(name), strings.Join(showValues(sortedKeys(d.Projects)), ", "), shownUserProjectDir(), filepath.Separator))
	}
	return out
}

// applyUserProjects applies the user's own projects entries. Roots replace a
// project's: a declared list replaces rather than merges, and an entry with no
// roots key changes nothing. Settings are kept by project name for
// applyLayers, which merges them over the project's own settings whichever
// file defined it -- a clone's .antler/project.json included, which is why a
// name the catalog lacks keeps its settings too. A name nothing declares is
// reported as a clash, the way an orphaned overlay is: dropping it silently
// would hide a typo that leaves rule 4, or the override, dead. A resolution
// adopting a repository file of that name drops the line (Catalog.settle).
// Any other key is reported the same way, under the entry's name, and the
// entry's roots and settings still apply.
func (c *Catalog) applyUserProjects(projects map[string]UserProject, origin string) {
	for _, name := range sortedKeys(projects) {
		entry := projects[name]
		var untaken []string
		for _, k := range entry.ignored {
			if why := k.why(name); why != "" {
				c.Clashes = append(c.Clashes, fmt.Sprintf("projects.%s.%s in %s is ignored, because %s",
					showValue(name), k.key, showValue(origin), why))
				continue
			}
			untaken = append(untaken, k.key)
		}
		if len(untaken) > 0 {
			c.Clashes = append(c.Clashes, fmt.Sprintf(
				"projects.%s in %s: ignored %s; an entry there takes only %q, %q and %q, "+
					"and a project's organisation belongs in a profile or project config",
				showValue(name), showValue(origin), quoteAll(untaken), "roots", "settings", "tui"))
		}
		if entry.Settings != nil {
			if c.userSettings == nil {
				c.userSettings = map[string]json.RawMessage{}
			}
			c.userSettings[name] = entry.Settings
			c.userConfig = origin
		}
		p, ok := c.Projects[name]
		if !ok {
			line := fmt.Sprintf(
				"project %q: %s set in %s, but no profile or project config declares it",
				name, orphanedKeys(entry), showValue(origin))
			c.Clashes = append(c.Clashes, line)
			if c.userOrphans == nil {
				c.userOrphans = map[string]string{}
			}
			c.userOrphans[name] = line
			continue
		}
		roots := entry.Roots
		if roots == nil {
			continue
		}
		p.Roots = append([]string{}, (*roots)...)
		c.Projects[name] = p
		c.Origins["project:"+name] += " (roots: " + origin + ")"
	}
}

func quoteAll(keys []string) string {
	q := make([]string, len(keys))
	for i, k := range keys {
		q[i] = fmt.Sprintf("%q", k)
	}
	return strings.Join(q, ", ")
}

// Origin says which document a name finally came from. kind is
// "source", "organisation" or "project".
func (c *Catalog) Origin(kind, name string) string { return c.Origins[kind+":"+name] }

// Confidential reports whether any discovered profile is marked confidential.
//
// The boundary test derives its search terms only from those, so it asserts
// this: if the flag could be dropped from every profile the test would pass by
// having nothing to look for, which is the one way an enforcement test fails
// silently.
func (c *Catalog) Confidential() []*Document {
	var out []*Document
	for _, d := range c.Docs {
		if d.Confidential {
			out = append(out, d)
		}
	}
	return out
}

// RolesOf resolves an organisation's role map against the catalog's sources.
//
// A role naming a source nobody declares is a dangling role: reported as a
// warning and omitted, not an error. One broken role must not stop the other
// two working -- a profile whose wiki source was removed should still let you
// read a ticket.
func (c *Catalog) RolesOf(org Organisation) (map[Role]Source, []string) {
	roles := map[Role]Source{}
	var warnings []string
	for _, r := range AllRoles {
		name, ok := org.Roles[r]
		if !ok {
			continue
		}
		s, ok := c.Sources[name]
		if !ok {
			line := fmt.Sprintf("organisation %q fills role %q with source %q, which no profile declares",
				org.Name, r, name)
			if from, ok := org.RoleFrom[r]; ok && from != org.Name {
				line += fmt.Sprintf(" (inherited from %q)", from)
			}
			warnings = append(warnings, line)
			continue
		}
		roles[r] = s
	}
	return roles, warnings
}

// RegisteredStrings is one setting as every scoped layer of an organisation
// declares it: the organisation's own default, then each of its `projects`
// entries in name order, de-duplicated and blanks dropped.
//
// It answers "every project this organisation registers" for a tracker that
// searches across projects (#162) -- Jira's key lives on a projects entry
// when an organisation compounds several, which is exactly the case where no
// one of them is the answer. Nothing is merged: each layer contributes the
// value it declares, and a layer declaring none contributes nothing.
func (c *Catalog) RegisteredStrings(org, section, key string) []string {
	if c == nil {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	add := func(raw json.RawMessage) {
		var sections map[string]json.RawMessage
		var keys map[string]json.RawMessage
		var v string
		if len(raw) == 0 || json.Unmarshal(raw, &sections) != nil ||
			json.Unmarshal(sections[section], &keys) != nil ||
			json.Unmarshal(keys[key], &v) != nil || v == "" || seen[v] {
			return
		}
		seen[v] = true
		out = append(out, v)
	}
	// The organisation's own defaults first, then each ancestor's, nearest
	// first: with no lineage this is exactly the organisation's own. A
	// parent's projects are not walked -- a child does not answer for them.
	for _, l := range c.Layers(org) {
		add(l.Defaults)
	}
	names := make([]string, 0, len(c.Projects))
	for name, p := range c.Projects {
		if p.Organisation == org {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		add(c.Projects[name].Settings)
	}
	return out
}

// orphanedKeys names what an entry for a project nothing declares holds:
// each of roots, settings and tui it carries, joined. A typo in the project
// name is what that line exists to catch, so it must name the key the person
// actually wrote -- a block set aside as malformed included, since it was
// still written there. An entry holding none of the three is "an entry".
func orphanedKeys(entry UserProject) string {
	written := map[string]bool{"roots": entry.Roots != nil, "settings": entry.Settings != nil, "tui": entry.TUI != nil}
	for _, k := range entry.ignored {
		if k.bad != nil {
			written[k.key] = true
		}
	}
	var keys []string
	for _, k := range []string{"roots", "settings", "tui"} {
		if written[k] {
			keys = append(keys, k)
		}
	}
	switch len(keys) {
	case 0:
		return "an entry"
	case 1:
		return keys[0]
	}
	return strings.Join(keys[:len(keys)-1], ", ") + " and " + keys[len(keys)-1]
}

// SetAsideProject is one entry of Catalog.SetAside.
type SetAsideProject struct {
	Project      string
	Organisation string // the primary its pack does not declare
	Roots        []string
	Origin       string
}

// DeclaringPack is the installed pack whose plugin org-<org> is, and ""
// when no pack declares org: the pack the winning declaration came from,
// else the first loaded pack document declaring it in search-path order. A
// pack's organisation shadowed by $ANTLER_PROFILE_PATH, or re-declaring a
// profile's name, is still that pack's, so its plugin never falls back to
// the checkout's plugins/org-<org> (final fix wave I1): only an
// organisation no pack declares has the checkout's.
func (c *Catalog) DeclaringPack(org string) string {
	if p := PackOf(c.Origin("organisation", org)); p != "" {
		return p
	}
	for _, d := range c.Docs {
		if d.Unloaded {
			continue
		}
		if p := PackOf(d.Origin); p != "" {
			if o, ok := d.Organisations[org]; ok && o.Declares() {
				return p
			}
		}
	}
	return ""
}

// PackDeclares is whether a document read from the installed pack named
// pack declares org -- with roles or an extends, not merely as an overlay.
func (c *Catalog) PackDeclares(pack, org string) bool {
	for _, d := range c.Docs {
		if d.Unloaded || PackOf(d.Origin) != pack {
			continue
		}
		if o, ok := d.Organisations[org]; ok && o.Declares() {
			return true
		}
	}
	return false
}

// foreignPrimaryNotRead is the warning for a pack's project -- a
// projects/*.json or a profile block -- set aside because its pack does not
// declare its primary.
func foreignPrimaryNotRead(project, origin, org, pack string) string {
	return fmt.Sprintf("project %s (%s) is not read: it names organisation %s as its primary, which its pack %s does not declare; a project belongs in organisation %s's own pack, or in %s",
		showValue(project), showValue(origin), showValue(org), showValue(pack), showValue(org), shownUserProjectDir())
}
