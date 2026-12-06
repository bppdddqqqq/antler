package pack

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/bppdddqqqq/antler/internal/version"
	"github.com/bppdddqqqq/antler/pkg/config"
)

// Plugin is one directory under a pack's plugins/.
type Plugin struct {
	Dir    string // "org-example" -- also its plugin name
	Kind   string // "org" | "project"
	Target string // the organisation or project it belongs to
	Hooks  bool   // ships hooks: hooks/hooks.json, or "hooks" in its plugin.json
	MCP    bool   // ships an MCP server: .mcp.json, or "mcpServers" in its plugin.json
}

// Contents is what a staged pack declares, once every file in it has loaded.
type Contents struct {
	Manifest *Manifest
	Docs     []*config.Document      // every profiles/*.json, filename order
	Projects []*config.ProjectConfig // every projects/*.json, filename order
	Plugins  []Plugin                // sorted by Dir
	Warnings []string                // requires.schema minor, document warnings, shadowed or overridden declarations

	// Reaches is every source the pack's organisations use that the pack
	// does not declare -- inherited through extends or named directly in
	// roles -- sorted by organisation, then role order. The gate shows each
	// with its host and credential key, because that is where the person's
	// token goes (Phase 4 ruling 8).
	Reaches []Reach
	// Descendants is every installed organisation outside the pack that
	// extends one of its organisations, sorted by organisation: an update
	// changes their roles and defaults under them.
	Descendants []Descendant
	// Traces is each declared organisation's effective trace in the
	// universe: tracked only when it and every ancestor declare it. Nil for
	// contents that did not validate, which the summary falls back from.
	Traces map[string]string
	// Binds is every organisation a projects/*.json of the pack binds under
	// "also" that the pack does not declare, sorted by project then bound
	// order. A primary the pack does not declare -- a project config's, or a
	// profile block's organisation -- is refused before any summary, and a
	// profile block carries no "also", so nothing else can be one. Such an
	// organisation is installed already, but the pack is what puts its
	// sources to work in the project's roots with the person's credentials,
	// so the gate names it before the person says yes. Neither its plugin
	// nor its ancestors' is enabled there: projects[].alsoEnabled leaves it
	// out, and the scripts expand lineage only from what is enabled.
	Binds []Bind
	// Crossings is every organisation plugin of another pack that a project
	// of the pack enables through extends (task 9b), sorted by project, then
	// nearest first: its primary's lineage, then each "also" organisation the
	// pack declares, each plugin once per project. install.sh enables every
	// ancestor's plugin in a clone, so a pack organisation extending another
	// pack's puts that pack's plugin in the roots this pack chose. It stays
	// legal, and the gate names it, which makes it part of what is approved.
	Crossings []Crossing
}

// Crossing is one organisation plugin of another pack that a project of the
// pack enables in its roots, and the extends that reaches it.
type Crossing struct {
	Project string
	Roots   []string
	config.Crossing
}

// Bind is one installed organisation a pack's project binds.
type Bind struct {
	Project, Org, Origin string
	Roots                []string
	Sources              []config.Source // its roles' sources, in role order, each once
	Lineage              []string        // its ancestors, nearest first
}

// Reach is one source a pack's organisation uses that the pack does not
// declare.
type Reach struct {
	Org    string // the pack's organisation
	Role   config.Role
	Source config.Source
	From   string // the organisation the role came from: Org itself when named directly, else an ancestor
	Origin string // the document declaring the source
}

// Descendant is an installed organisation outside the pack extending one of
// its organisations: Extends is the nearest of the pack's, Lineage its whole
// chain once the pack is in place, nearest first.
type Descendant struct {
	Org, Origin, Extends string
	Lineage              []string
	// Projects is every installed project whose primary is the descendant,
	// by name: the roots where its clones load what this pack ships, which
	// the pack's own projects never name.
	Projects []DescendantProject
}

// DescendantProject is one project a descendant serves, with its roots.
type DescendantProject struct {
	Name  string
	Roots []string
}

const marketplacePath = ".claude-plugin/marketplace.json"

// Validate parses everything in dir against the other installed documents
// (every discovered profile NOT from this pack) and the other central
// project configs (Discovery.OtherProjects: every one NOT from this pack,
// the person's own included). It names the file in each refusal.
//
// This is "every document parsed" in the spec's "validates before it swaps":
// it runs on the staged tree, and the live copy is replaced only when it
// returns no error. Paths in a refusal are relative to the pack's root, the
// way the pack's author sees them -- a staging directory's name says nothing.
func Validate(dir string, others []*config.Document, otherProjects []*config.ProjectConfig) (*Contents, error) {
	return validate(dir, others, otherProjects, false)
}

// validate is Validate, and with installed the same check of a pack already
// in place: antler wrote that copy's install record itself, so the refusal
// of a pack shipping one does not apply to it. Everything else does --
// `pack list` reports an installed pack this antler would refuse, which is
// what a downgrade or a hand edit leaves.
func validate(dir string, others []*config.Document, otherProjects []*config.ProjectConfig, installed bool) (*Contents, error) {
	if err := onlyFilesAndDirectories(dir); err != nil {
		return nil, err
	}
	m, warnings, err := validateManifest(dir, installed)
	if err != nil {
		return nil, err
	}
	c := &Contents{Manifest: m, Warnings: warnings}
	if err := c.readProfiles(dir); err != nil {
		return nil, err
	}
	if err := c.readProjects(dir); err != nil {
		return nil, err
	}
	if err := c.readPlugins(dir); err != nil {
		return nil, err
	}
	if err := c.checkMarketplace(dir); err != nil {
		return nil, err
	}
	if err := c.checkAgainst(others, otherProjects); err != nil {
		return nil, err
	}
	return c, nil
}

// validateManifest is steps 1 and 2: the file that makes dir a pack, what it
// requires of this antler, and the record a pack may not ship.
func validateManifest(dir string, installed bool) (*Manifest, []string, error) {
	raw, err := os.ReadFile(filepath.Join(dir, config.PackManifestName))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, fmt.Errorf("%s has no %s at its root; is this a pack?", dir, config.PackManifestName)
	}
	if err != nil {
		return nil, nil, err
	}
	m, err := ParseManifest(raw, config.PackManifestName)
	if err != nil {
		return nil, nil, err
	}
	warnings, err := CheckRequires(m, version.Number, config.CurrentSchema)
	if err != nil {
		return nil, nil, err
	}
	if _, err := os.Lstat(filepath.Join(dir, RecordName)); err == nil && !installed {
		return nil, nil, fmt.Errorf("%s ships %s, which antler writes itself", m.Name, RecordName)
	}
	return m, warnings, nil
}

// onlyFilesAndDirectories walks the whole staged tree once, without
// following links, and refuses anything that is not a regular file or a
// directory. A pack's files must be its own: a symlink anywhere -- profiles/
// itself, a manifest, a skill deep under a plugin -- could point Validate,
// discovery or Claude Code at any file on the machine, or let a later write
// into the pack land outside it. Extract refuses links in an archive; this
// is the same rule for a git clone, checked where both routes meet.
func onlyFilesAndDirectories(dir string) error {
	return filepath.WalkDir(dir, func(path string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == dir {
			return nil
		}
		rel, rerr := filepath.Rel(dir, path)
		if rerr != nil {
			rel = path
		}
		// A file name is the pack author's text, and every message and
		// summary naming the file prints it: one that cannot print would
		// break or disguise that line. Refused here, the one place both
		// install routes meet, so no pack-supplied name ever carries one.
		if !config.SafeName(e.Name()) {
			return fmt.Errorf("%s: a pack's file and directory names may hold only printable characters", config.ShowValue(filepath.ToSlash(rel)))
		}
		if t := e.Type(); t.IsDir() || t.IsRegular() {
			return nil
		}
		what := "not a regular file or a directory"
		if e.Type()&fs.ModeSymlink != 0 {
			what = "a symlink"
		}
		return fmt.Errorf("%s is %s; a pack holds only its own files and directories", config.ShowValue(filepath.ToSlash(rel)), what)
	})
}

// entries lists rel's directory under dir in name order; a missing directory
// is empty, since every part of a pack but its manifest is optional.
func entries(dir, rel string) ([]fs.DirEntry, error) {
	list, err := os.ReadDir(filepath.Join(dir, filepath.FromSlash(rel)))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return list, err
}

// readProfiles is step 3, through the same parser discovery uses.
func (c *Contents) readProfiles(dir string) error {
	list, err := entries(dir, "profiles")
	if err != nil {
		return err
	}
	byName := map[string]string{}
	for _, e := range list {
		rel := "profiles/" + e.Name()
		if e.IsDir() {
			return fmt.Errorf("%s is a directory; antler reads only profiles/*.json, so nothing in it would load", rel)
		}
		if !strings.HasSuffix(e.Name(), ".json") {
			continue // discovery reads only *.json, so neither does this
		}
		raw, err := os.ReadFile(filepath.Join(dir, "profiles", e.Name()))
		if err != nil {
			return err
		}
		d, err := config.ParseProfile(raw, rel)
		if err != nil {
			return err
		}
		if prev, ok := byName[d.Name]; ok {
			return fmt.Errorf("%s: profile name %q is also declared by %s; a pack's profiles need names of their own", rel, d.Name, prev)
		}
		byName[d.Name] = rel
		c.Docs = append(c.Docs, d)
		c.Warnings = append(c.Warnings, d.Warnings...)
	}
	return nil
}

// readProjects is step 4 (ruling 15): each projects/*.json through the
// parser discovery uses, so what installs is what loads. The parser holds a
// file's name to its file's, and refuses what a project config may not
// carry, naming the file relative to the pack.
func (c *Contents) readProjects(dir string) error {
	list, err := entries(dir, "projects")
	if err != nil {
		return err
	}
	for _, e := range list {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue // discovery reads only *.json files, so neither does this
		}
		rel := "projects/" + e.Name()
		raw, err := os.ReadFile(filepath.Join(dir, "projects", e.Name()))
		if err != nil {
			return err
		}
		p, err := config.ParseProjectConfig(raw, rel, config.LocationCentral)
		if err != nil {
			return err
		}
		c.Projects = append(c.Projects, p)
		c.Warnings = append(c.Warnings, p.Warnings...)
	}
	return nil
}

// declaresOrganisation is a declared organisation (roles or extends): any
// other entry is an overlay on somebody else's, and a plugin cannot belong
// to that.
func declaresOrganisation(docs []*config.Document, name string) bool {
	for _, d := range docs {
		if o, ok := d.Organisations[name]; ok && o.Declares() {
			return true
		}
	}
	return false
}

func hasProjectConfig(pcs []*config.ProjectConfig, name string) bool {
	for _, p := range pcs {
		if p.Name == name {
			return true
		}
	}
	return false
}

func declaresProject(docs []*config.Document, name string) bool {
	for _, d := range docs {
		if _, ok := d.Projects[name]; ok {
			return true
		}
	}
	return false
}

// readPlugins is step 5 (ruling 8).
func (c *Contents) readPlugins(dir string) error {
	list, err := entries(dir, "plugins")
	if err != nil {
		return err
	}
	for _, e := range list {
		name := e.Name()
		if !e.IsDir() {
			return fmt.Errorf("plugins/%s is not a directory; plugins/ holds only plugin directories", name)
		}
		var p Plugin
		switch {
		case strings.HasPrefix(name, "org-") && len(name) > len("org-"):
			p = Plugin{Dir: name, Kind: "org", Target: strings.TrimPrefix(name, "org-")}
		case strings.HasPrefix(name, "project-") && len(name) > len("project-"):
			p = Plugin{Dir: name, Kind: "project", Target: strings.TrimPrefix(name, "project-")}
		default:
			return fmt.Errorf("plugins/%s: a plugin directory is org-<organisation> or project-<project>", name)
		}
		manifest := "plugins/" + name + "/.claude-plugin/plugin.json"
		raw, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(manifest)))
		if err != nil {
			return fmt.Errorf("%s: %w", manifest, err)
		}
		var pj struct {
			Name       string          `json:"name"`
			Version    string          `json:"version"`
			Hooks      json.RawMessage `json:"hooks"`
			MCPServers json.RawMessage `json:"mcpServers"`
		}
		if err := json.Unmarshal(raw, &pj); err != nil {
			return fmt.Errorf("%s: %w", manifest, err)
		}
		if pj.Name != name {
			return fmt.Errorf("%s: name %q differs from its directory %q; Claude Code knows a plugin by that name", manifest, pj.Name, name)
		}
		if pj.Version != c.Manifest.Version {
			return fmt.Errorf("%s: version %q differs from the pack's %q; Claude Code skips an update whose version did not change, so bump both",
				manifest, pj.Version, c.Manifest.Version)
		}
		switch p.Kind {
		case "org":
			if !declaresOrganisation(c.Docs, p.Target) {
				return fmt.Errorf("plugins/%s: organisation %q is not one this pack's profiles declare with roles", name, p.Target)
			}
		case "project":
			if !declaresProject(c.Docs, p.Target) && !hasProjectConfig(c.Projects, p.Target) {
				return fmt.Errorf("plugins/%s: project %q is not one this pack's profiles declare, and there is no projects/%s.json", name, p.Target, p.Target)
			}
		}
		// What runs rather than what is read: a hook runs on the person's
		// tool calls and an MCP server is a process, so the gate says which
		// plugins bring one.
		p.Hooks = declared(pj.Hooks) || exists(dir, "plugins/"+name+"/hooks/hooks.json")
		p.MCP = declared(pj.MCPServers) || exists(dir, "plugins/"+name+"/.mcp.json")
		c.Plugins = append(c.Plugins, p)
	}
	sort.Slice(c.Plugins, func(i, j int) bool { return c.Plugins[i].Dir < c.Plugins[j].Dir })
	return nil
}

// declared is a plugin.json key present with a value other than null.
func declared(v json.RawMessage) bool { return len(v) > 0 && string(v) != "null" }

func exists(dir, rel string) bool {
	_, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(rel)))
	return err == nil
}

// marketplaceEntryKeys are the keys a shipped marketplace entry may carry:
// what names and describes it. Claude Code reads more -- hooks, mcpServers,
// commands, a strict flag -- and each would install or run something
// Validate never read.
var marketplaceEntryKeys = map[string]bool{"name": true, "source": true, "description": true, "version": true}

type marketplace struct {
	Name  string `json:"name"`
	Owner struct {
		Name string `json:"name"`
	} `json:"owner"`
	Description string              `json:"description,omitempty"`
	Plugins     []marketplacePlugin `json:"plugins"`
}

type marketplacePlugin struct {
	Name   string `json:"name"`
	Source string `json:"source"`
}

// checkMarketplace is step 6: a pack may ship its own marketplace, but it
// is registered under the pack's name and must offer exactly its plugins --
// an entry pointing anywhere else would install something Validate never
// read.
func (c *Contents) checkMarketplace(dir string) error {
	raw, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(marketplacePath)))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var mk marketplace
	if err := json.Unmarshal(raw, &mk); err != nil {
		return fmt.Errorf("%s: %w", marketplacePath, err)
	}
	if mk.Name != c.Manifest.Name {
		return fmt.Errorf("%s: name %q differs from the pack's %q; the marketplace is registered under the pack's name", marketplacePath, mk.Name, c.Manifest.Name)
	}
	want := make([]string, 0, len(c.Plugins))
	for _, p := range c.Plugins {
		want = append(want, "./plugins/"+p.Dir)
	}
	var entries struct {
		Plugins []map[string]json.RawMessage `json:"plugins"`
	}
	if err := json.Unmarshal(raw, &entries); err != nil {
		return fmt.Errorf("%s: %w", marketplacePath, err)
	}
	for i, e := range entries.Plugins {
		for _, k := range sortedNames(e) {
			if !marketplaceEntryKeys[k] {
				return fmt.Errorf("%s: entry %q carries %q; an entry may carry only name, source, description and version, "+
					"and what a plugin ships belongs in its own directory", marketplacePath, mk.Plugins[i].Name, k)
			}
		}
	}
	got := make([]string, 0, len(mk.Plugins))
	for _, p := range mk.Plugins {
		// Claude Code enables a plugin by this name, and install.sh enables
		// org-<org>@<pack> by the directory's: the two must be one.
		if p.Source != "./plugins/"+p.Name {
			return fmt.Errorf("%s: entry %q has source %q; each entry is named for its directory, ./plugins/<name>", marketplacePath, p.Name, p.Source)
		}
		got = append(got, p.Source)
	}
	sort.Strings(got)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		return fmt.Errorf("%s: its plugins must be exactly [%s], one per plugins/ directory; it lists [%s]",
			marketplacePath, strings.Join(want, ", "), strings.Join(got, ", "))
	}
	return nil
}

// checkAgainst is step 7: what the pack's documents and project configs
// mean beside every other installed one.
func (c *Contents) checkAgainst(others []*config.Document, otherProjects []*config.ProjectConfig) error {
	universe := append(append([]*config.Document{}, c.Docs...), others...)
	for _, d := range c.Docs {
		if bad := config.UnresolvedReferences(d, universe); len(bad) > 0 {
			return fmt.Errorf("%s cannot be installed:\n  %s", d.Origin, strings.Join(bad, "\n  "))
		}
	}
	if err := c.checkProjectConfigs(universe); err != nil {
		return err
	}
	if bad := config.ConflictsInvolving(c.Docs, others); len(bad) > 0 {
		return fmt.Errorf("pack %s cannot be installed:\n  %s", c.Manifest.Name, strings.Join(bad, "\n  "))
	}
	for _, d := range c.Docs {
		for _, decl := range declarations(d) {
			for _, o := range others {
				if !declarationIn(o, decl) {
					continue
				}
				if err := c.besideDocument(decl, "", "", o); err != nil {
					return err
				}
			}
		}
		for _, n := range sortedNames(d.Projects) {
			if err := c.besideProjectConfigs(n, d.Origin, d.Projects[n].Organisation, otherProjects); err != nil {
				return err
			}
		}
	}
	for _, p := range c.Projects {
		decl := declaration{"project", p.Name}
		for _, o := range others {
			if !declarationIn(o, decl) {
				continue
			}
			if err := c.besideDocument(decl, p.Origin, p.Organisations.Primary, o); err != nil {
				return err
			}
		}
		if err := c.besideProjectConfigs(p.Name, p.Origin, p.Organisations.Primary, otherProjects); err != nil {
			return err
		}
	}
	c.lineage(others, otherProjects)
	return nil
}

// lineage fills Reaches, Descendants and Traces from the catalog the pack
// would make beside every other installed document, read in discovery
// order, and warns of a declared tracked that an ancestor's none overrides
// (ruling 10). Called once the pack is known to install: a broken lineage
// was refused by UnresolvedReferences before this.
func (c *Contents) lineage(others []*config.Document, otherProjects []*config.ProjectConfig) {
	cat := config.BuildCatalog(InDiscoveryOrder(others, c.Docs))
	// A descendant's projects are named by the central project configs too,
	// which the documents alone never carry.
	cat.WithProjectConfigs(otherProjects)
	ownSource, ownDoc := map[string]bool{}, map[string]bool{}
	var orgs []string
	for _, d := range c.Docs {
		ownDoc[d.Origin] = true
		for n := range d.Sources {
			ownSource[n] = true
		}
		for n, o := range d.Organisations {
			if o.Declares() {
				orgs = append(orgs, n)
			}
		}
	}
	orgs = uniqueSorted(orgs)
	c.Traces = map[string]string{}
	c.Reaches, c.Descendants = nil, nil
	descendants := map[string]string{} // organisation -> the document declaring it
	for _, n := range orgs {
		if !ownDoc[cat.Origin("organisation", n)] {
			// A document read after packs ($ANTLER_PROFILE_PATH) declares
			// this name too and wins: its roles and trace are what run, not
			// the pack's, and besideDocument has said so. What the gate
			// would compute here would describe the shadow as the pack's.
			continue
		}
		o := cat.Organisations[n]
		for _, r := range config.AllRoles {
			s, ok := o.Roles[r]
			if !ok || s == "" || ownSource[s] {
				continue
			}
			src := cat.Sources[s]
			if src.Name == "" {
				src.Name = s
			}
			c.Reaches = append(c.Reaches, Reach{Org: n, Role: r, Source: src, From: o.RoleFrom[r], Origin: cat.Origin("source", s)})
		}
		for _, x := range cat.ExtendedBy(n) {
			if origin := cat.Origin("organisation", x); !ownDoc[origin] {
				descendants[x] = origin
			}
		}
		c.Traces[n] = cat.TraceOf([]string{n})
		if o.Trace == config.TraceTracked && c.Traces[n] != config.TraceTracked {
			for _, a := range o.Lineage {
				if cat.Organisations[a].Trace != config.TraceTracked {
					c.Warnings = append(c.Warnings, fmt.Sprintf(
						"organisation %q declares trace tracked, but %q, which it extends, is none; %s reads as none",
						n, a, config.ShowValue(n)))
					break
				}
			}
		}
	}
	// One line per installed organisation, naming the nearest of the pack's
	// organisations it extends: that is the one whose change it sees first.
	ours := map[string]bool{}
	for _, n := range orgs {
		ours[n] = true
	}
	c.Binds = nil
	projects := ProjectsOf(c)
	for _, pn := range sortedNames(projects) {
		p := projects[pn]
		// Only "also": a primary the pack does not declare is refused
		// (checkProjectConfigs), so it never reaches a summary.
		for _, o := range p.Also {
			org, ok := cat.Organisations[o]
			if ours[o] || !ok {
				continue
			}
			roles, _ := cat.RolesOf(org)
			b := Bind{Project: pn, Org: o, Origin: cat.Origin("organisation", o), Roots: p.Roots, Lineage: org.Lineage}
			seen := map[string]bool{}
			for _, r := range config.AllRoles {
				if s, ok := roles[r]; ok && !seen[s.Name] {
					seen[s.Name] = true
					b.Sources = append(b.Sources, s)
				}
			}
			c.Binds = append(c.Binds, b)
		}
	}
	c.Crossings = nil
	packOf := func(o string) string {
		if ours[o] {
			return c.Manifest.Name
		}
		// Any pack declaring it, not only the winning declaration's: its
		// plugin is that pack's or none, never the checkout's
		// (organisations[].plugin), and the crossing follows the plugin.
		return cat.DeclaringPack(o)
	}
	for _, pn := range sortedNames(projects) {
		p := projects[pn]
		// What install.sh enables there: the primary, and each "also"
		// organisation the pack declares (projects[].alsoEnabled).
		enabled := []string{p.Organisation}
		for _, o := range p.Also {
			if ours[o] {
				enabled = append(enabled, o)
			}
		}
		seen := map[string]bool{}
		for _, o := range enabled {
			for _, x := range cat.Crossings(o, packOf, config.PackShipsOrgPlugin) {
				if !seen[x.Org] {
					seen[x.Org] = true
					c.Crossings = append(c.Crossings, Crossing{Project: pn, Roots: p.Roots, Crossing: x})
				}
			}
		}
	}
	for _, x := range sortedNames(descendants) {
		for _, a := range cat.Organisations[x].Lineage {
			if ours[a] {
				d := Descendant{Org: x, Origin: descendants[x], Extends: a, Lineage: cat.Organisations[x].Lineage}
				for _, pn := range sortedNames(cat.Projects) {
					if p := cat.Projects[pn]; p.Organisation == x {
						d.Projects = append(d.Projects, DescendantProject{Name: pn, Roots: p.Roots})
					}
				}
				c.Descendants = append(c.Descendants, d)
				break
			}
		}
	}
}

// InDiscoveryOrder is docs placed among others where discovery reads a
// pack: after the person's own profiles and the other packs, before
// $ANTLER_PROFILE_PATH, which is read last and wins. others is in discovery
// order already (Discovery.Others). A skipped pack's claims resolve nothing
// and are dropped, and a document is kept once.
func InDiscoveryOrder(others, docs []*config.Document) []*config.Document {
	userDir := config.UserProfileDir()
	var before, after []*config.Document
	for _, d := range others {
		if d.Unloaded {
			continue
		}
		if config.PackOf(d.Origin) != "" || userDir != "" && filepath.Dir(d.Origin) == userDir {
			before = append(before, d)
		} else {
			after = append(after, d)
		}
	}
	out := make([]*config.Document, 0, len(before)+len(docs)+len(after))
	seen := map[*config.Document]bool{}
	for _, d := range append(append(before, docs...), after...) {
		if !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	return out
}

func uniqueSorted(names []string) []string {
	sort.Strings(names)
	out := names[:0]
	for i, n := range names {
		if i == 0 || n != names[i-1] {
			out = append(out, n)
		}
	}
	return out
}

// checkProjectConfigs is what a project config of the pack's means inside
// it: its primary is an organisation the pack itself declares, each "also"
// one something declares, and its name is no profile block's of the pack's
// own. universe is the pack's documents and every other installed one; a
// skipped pack's claims resolve nothing, as in config.UnresolvedReferences.
//
// The primary is held to the pack's own documents (fix round 2): a
// project's roots are where its primary's organisation plugin loads, and an
// organisation's own pack decides what loads in its clones -- so another
// pack may not choose them. An "also" organisation is read only, and
// install.sh never enables its plugin for a pack that does not declare it
// (antler context --list --json's projects[].alsoEnabled).
func (c *Contents) checkProjectConfigs(universe []*config.Document) error {
	own := map[string]bool{}
	for _, d := range c.Docs {
		for n, o := range d.Organisations {
			if o.Declares() {
				own[n] = true
			}
		}
	}
	orgs := map[string]bool{}
	for _, d := range universe {
		if d.Unloaded {
			continue
		}
		for n, o := range d.Organisations {
			// An overlay declares nothing, so nothing can belong to it.
			if o.Declares() {
				orgs[n] = true
			}
		}
	}
	// A profile's deprecated projects block is held to the same rule (fix
	// round 3): its organisation is the project's primary, and its roots are
	// where install.sh enables that organisation's plugin.
	for _, d := range c.Docs {
		for _, n := range sortedNames(d.Projects) {
			if o := d.Projects[n].Organisation; !own[o] {
				return foreignPrimary(d.Origin, n, o)
			}
		}
	}
	for _, p := range c.Projects {
		// Ruling 15: a project is declared once in a pack. A profile's block
		// and a file of one name would be two answers, and which one the
		// catalog took would be a precedence rule nobody reads in the pack.
		for _, d := range c.Docs {
			if _, ok := d.Projects[p.Name]; ok {
				return fmt.Errorf("%s: project %q is also declared by %s in this pack; a pack declares a project once", p.Origin, p.Name, d.Origin)
			}
		}
		if o := p.Organisations.Primary; !own[o] {
			return foreignPrimary(p.Origin, p.Name, o)
		}
		// Ruling 19: each "also" organisation is read with the person's
		// credentials for this project, so it is held to the primary's rule
		// rather than left to the catalog, which only warns of one that does
		// not resolve.
		for _, o := range p.Organisations.Also {
			if !orgs[o] {
				return fmt.Errorf("%s: organisation %q (in \"also\") is declared neither by this pack nor by anything installed", p.Origin, o)
			}
		}
	}
	return nil
}

// foreignPrimary refuses a pack's project -- a projects/*.json, or a
// profile's projects block -- whose primary the pack does not declare.
func foreignPrimary(origin, project, org string) error {
	return fmt.Errorf("%s: project %q names organisation %q as its primary, which this pack does not declare; "+
		"a project belongs in organisation %s's own pack, which decides what loads in its clones, or in %s",
		origin, project, org, config.ShowValue(org), config.ShownUserProjectDir())
}

// besideDocument is one of the pack's declarations against an installed
// document declaring the same name. file is the pack's project config
// declaring it, "" for a profile's declaration, and org the organisation
// that file binds.
func (c *Contents) besideDocument(decl declaration, file, org string, o *config.Document) error {
	// Ruling 5. The pack's own installed copy is the one an update
	// replaces, never a second pack. A skipped pack's claim on one of its
	// project configs is read from its projects/, not its profiles/.
	if pack := packOfOrigin(o.Origin); pack != "" {
		if pack == c.Manifest.Name {
			return nil
		}
		return fmt.Errorf("%s %q is already declared by pack %s (%s); two packs may not declare one name",
			decl.kind, decl.name, pack, config.ShowValue(o.Origin))
	}
	userDir := config.UserProfileDir()
	switch {
	case file != "":
		// Ruling 6: a project config beats a profile's projects block
		// whatever the order, so a pack's file over a profile outside any
		// pack -- the migration of a shipped profile's projects into a
		// pack -- installs, and says so. When the two bind different
		// organisations it says both, as the person's own file's line does:
		// the project, and its writes, move to the pack's.
		yours := userDir != "" && filepath.Dir(o.Origin) == userDir
		theirs := config.ShowValue(o.Origin)
		var msg string
		switch was := o.Projects[decl.name].Organisation; {
		case was != "" && was != org:
			msg = fmt.Sprintf("project %q: %s binds it to organisation %s, profile %q (%s) to organisation %s; %s wins over a profile's projects block",
				decl.name, file, config.ShowValue(org), o.Name, theirs, config.ShowValue(was), file)
		case yours:
			msg = fmt.Sprintf("project %q is also declared by your profile %q (%s); this pack's %s wins over a profile's projects block",
				decl.name, o.Name, theirs, file)
		default:
			msg = fmt.Sprintf("project %q is also declared by profile %q (%s); this pack's %s wins over a profile's projects block",
				decl.name, o.Name, theirs, file)
		}
		if yours {
			msg += fmt.Sprintf(", and antler profile remove %s retires yours", o.Name)
		}
		c.Warnings = append(c.Warnings, msg)
	case userDir != "" && filepath.Dir(o.Origin) == userDir:
		c.Warnings = append(c.Warnings, fmt.Sprintf(
			"%s %q is also declared by your profile %q (%s); this pack's wins over it, and antler profile remove %s retires yours",
			decl.kind, decl.name, o.Name, config.ShowValue(o.Origin), o.Name))
	default:
		c.Warnings = append(c.Warnings, fmt.Sprintf(
			"%s %q is also declared by profile %q (%s), which is read after packs and wins over this pack's while it stays on the search path",
			decl.kind, decl.name, o.Name, config.ShowValue(o.Origin)))
	}
	return nil
}

// besideProjectConfigs is one project the pack declares -- in file, bound
// to org -- against the installed central project configs of that name.
//
// Another pack's is ruling 5's refusal. The person's own
// (~/.config/antler/projects/<p>.json) is not refused: it is read after
// every pack's and always wins, so the pack cannot take the project, and
// its writes, anywhere -- but the person is told at the gate, naming both
// files and, when they differ, both organisations, because the pack's
// definition will not be the one that answers. Refusing instead would
// make a pack uninstallable for anybody who defined one of its projects
// first, and would fail pack list for an installed pack the moment the
// person wrote their own file.
func (c *Contents) besideProjectConfigs(name, file, org string, otherProjects []*config.ProjectConfig) error {
	for _, o := range otherProjects {
		if o.Name != name {
			continue
		}
		pack := config.ProjectPackOf(o.Origin)
		switch {
		case pack == c.Manifest.Name:
			continue
		case pack != "":
			return fmt.Errorf("project %q is already declared by pack %s (%s); two packs may not declare one name",
				name, pack, config.ShowValue(o.Origin))
		}
		theirs := config.ShowValue(o.Origin)
		if o.Organisations.Primary == org {
			c.Warnings = append(c.Warnings, fmt.Sprintf(
				"project %q: your own %s wins over this pack's %s, as the person's file always does", name, theirs, file))
			continue
		}
		c.Warnings = append(c.Warnings, fmt.Sprintf(
			"project %q: %s binds it to organisation %s, %s to organisation %s; %s wins, as the person's file always does",
			name, file, config.ShowValue(org), theirs, config.ShowValue(o.Organisations.Primary), theirs))
	}
	return nil
}

// packOfOrigin is the pack an installed document was read from: a profile
// under its profiles/, or -- for a skipped pack's claim -- a project config
// under its projects/. "" for anything outside a pack.
func packOfOrigin(origin string) string {
	if p := config.PackOf(origin); p != "" {
		return p
	}
	return config.ProjectPackOf(origin)
}

type declaration struct{ kind, name string }

// declarations is every name d declares, in a stable order. An organisation
// with neither roles nor extends is an overlay on somebody else's and
// declares nothing.
func declarations(d *config.Document) []declaration {
	var out []declaration
	for _, n := range sortedNames(d.Sources) {
		out = append(out, declaration{"source", n})
	}
	for _, n := range sortedNames(d.Organisations) {
		if d.Organisations[n].Declares() {
			out = append(out, declaration{"organisation", n})
		}
	}
	for _, n := range sortedNames(d.Projects) {
		out = append(out, declaration{"project", n})
	}
	return out
}

func declarationIn(d *config.Document, decl declaration) bool {
	switch decl.kind {
	case "source":
		_, ok := d.Sources[decl.name]
		return ok
	case "organisation":
		o, ok := d.Organisations[decl.name]
		return ok && o.Declares()
	case "project":
		_, ok := d.Projects[decl.name]
		return ok
	}
	return false
}

func sortedNames[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// WriteMarketplace writes .claude-plugin/marketplace.json when the pack ships
// none and there is at least one plugin (ruling 8), so every pack's plugins
// can be registered as one marketplace named after it.
func WriteMarketplace(dir string, c *Contents) error {
	if len(c.Plugins) == 0 {
		return nil
	}
	// The one directory between the pack's root and the file. A link there
	// would put the write wherever it points, outside the pack.
	parent := filepath.Join(dir, ".claude-plugin")
	if st, err := os.Lstat(parent); err == nil && !st.IsDir() {
		return fmt.Errorf(".claude-plugin is not a directory in %s; nothing was written", dir)
	}
	path := filepath.Join(dir, filepath.FromSlash(marketplacePath))
	if _, err := os.Lstat(path); err == nil {
		return nil
	}
	mk := marketplace{
		Name:        c.Manifest.Name,
		Description: fmt.Sprintf("antler pack %s %s", c.Manifest.Name, c.Manifest.Version),
		Plugins:     make([]marketplacePlugin, 0, len(c.Plugins)),
	}
	mk.Owner.Name = c.Manifest.Name
	for _, p := range c.Plugins {
		mk.Plugins = append(mk.Plugins, marketplacePlugin{Name: p.Dir, Source: "./plugins/" + p.Dir})
	}
	raw, err := json.MarshalIndent(mk, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	// Again, right before the create: MkdirAll follows a link, so one swapped
	// in since the first check would otherwise carry the write out of the
	// pack. A swap between this and the open is left: a pack directory is the
	// person's own, and nothing else writes there during an install.
	if st, err := os.Lstat(parent); err != nil || !st.IsDir() {
		return fmt.Errorf(".claude-plugin is not a directory in %s; nothing was written", dir)
	}
	// O_EXCL: a file -- or a link -- appearing at path since the check above
	// is refused rather than written through.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(raw, '\n')); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
