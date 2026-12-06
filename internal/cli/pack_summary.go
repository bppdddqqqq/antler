package cli

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/bppdddqqqq/antler/internal/pack"
	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/pkg/config"
)

// packSummary is the text the gate prints before it asks, exactly: what the
// pack declares -- every organisation, every source with its host and the
// credential key it will be sent, every plugin -- and, for a pack already
// installed, what changed since that version. The spec's promise is that
// nothing a pack can reach goes unshown before the person says yes, so every
// source is listed, not only the changed ones.
//
// installedVersion is "" for a first install. verb is "INSTALL" or "UPDATE".
// orphans are the installed organisations this update stops resolving, and
// revived those that do not resolve now and will through the pack.
func packSummary(verb string, c *pack.Contents, rec pack.Record, installedVersion string,
	changes []pack.Change, dest string, orphans []orphan, revived map[string]bool) string {
	var b strings.Builder
	// Every value is one line, whatever it holds. The summary is the text a
	// person says yes to, and almost all of it comes from the pack: a profile
	// key, a plugin directory, a file name inside a warning. A newline in
	// any of them would print a line of the summary's own format -- a host
	// that is not there, a warning that is not -- so each argument goes
	// through render.Line here rather than at each call site, where the next
	// field added would be the one that forgot.
	line := summaryLine(&b)

	line("  pack %s %s  (%s)", c.Manifest.Name, c.Manifest.Version, packOriginNote(rec))
	if installedVersion == "" {
		line("  new pack: nothing of it is installed yet")
	} else {
		line("  replaces installed %s", installedVersion)
	}

	writeDeclarations(line, c, c.Manifest.Name)

	if installedVersion != "" {
		if len(changes) == 0 {
			line("  changes since %s: none", installedVersion)
		} else {
			line("  changes since %s", installedVersion)
			for _, ch := range changes {
				line("    %s", ch.String())
			}
		}
	}
	for _, w := range c.Warnings {
		line("  warning: %s", w)
	}
	// Ruling 8: an installed organisation extending one of the pack's takes
	// its roles and defaults from it, so an update moves that organisation's
	// work too -- and so does a FIRST install, which can take a name the
	// person's own organisation already extends, or revive one that has
	// been broken since its parent went (final review I1). Said before the
	// person says yes, with the plugins install.sh will then enable in that
	// organisation's clones.
	for _, d := range c.Descendants {
		org, origin, parent := strconv.Quote(d.Org), config.ShowValue(render.Tilde(d.Origin)), config.ShowValue(d.Extends)
		switch {
		case revived[d.Org]:
			line("  warning: organisation %s (%s) does not resolve now, and extends %s, which this pack declares; it will resolve again through this pack, with its roles and defaults%s%s",
				org, origin, parent, enabledIn(c, d), projectsOf(d))
		case installedVersion == "":
			line("  warning: organisation %s (%s) extends %s, which this pack declares; its roles and defaults will follow this pack's%s%s",
				org, origin, parent, enabledIn(c, d), projectsOf(d))
		default:
			line("  warning: organisation %s (%s) extends %s from this pack; its roles and defaults follow this pack's%s",
				org, origin, parent, projectsOf(d))
		}
	}
	// A project of the pack's binding an organisation the pack does not
	// declare -- under "also"; as its primary it is refused -- puts that
	// installed organisation's sources to work, with the person's
	// credentials, in roots the pack chose. Said before the person says yes,
	// host by host. Its plugins are not enabled there (fix round 2): an
	// organisation's own pack decides what loads in its clones.
	//
	// A bound organisation can also be an ancestor of one the project
	// enables, and then its plugin does load there, through extends: the
	// sentence says which plugins the binding leaves out and which a
	// crossing line below enables anyway, so it never denies what that
	// line says.
	for _, bd := range c.Binds {
		crossed := map[string]bool{}
		for _, x := range c.Crossings {
			if x.Project == bd.Project {
				crossed["org-"+config.ShowValue(x.Org)] = true
			}
		}
		var left, through []string
		for _, pl := range bindPlugins(bd) {
			if crossed[pl] {
				through = append(through, pl)
			} else {
				left = append(left, pl)
			}
		}
		const head = "  warning: project %s binds organisation %s (%s), which this pack does not declare; its sources %s will be read in %s"
		args := []any{bd.Project, strconv.Quote(bd.Org), config.ShowValue(render.Tilde(bd.Origin)),
			bindSources(bd), pack.RootsOf(config.Project{Roots: bd.Roots})}
		switch {
		case len(through) == 0:
			line(head+", but ./install.sh will not enable %s there: an organisation's own pack decides what loads in its clones",
				append(args, strings.Join(left, ", "))...)
		case len(left) == 0:
			line(head+", and ./install.sh enables %s there only through the project's extends, said below",
				append(args, strings.Join(through, ", "))...)
		default:
			line(head+", but ./install.sh will not enable %s there: an organisation's own pack decides what loads in its clones; it enables %s there through the project's extends, said below",
				append(args, strings.Join(left, ", "), strings.Join(through, ", "))...)
		}
	}
	// Task 9b: a project's organisation extending another pack's makes
	// ./install.sh enable that pack's organisation plugin -- its skills,
	// hooks and MCP servers -- in the roots this pack chose. That stays
	// legal (a team pack extending a company pack gets the company's
	// skills), so it is said here, once per plugin and project, and the
	// person's yes is what approves it.
	//
	// An ancestor no pack declares -- the person's profiles, where
	// install.sh imports a checkout's, or $ANTLER_PROFILE_PATH -- is said
	// too, conditionally: its plugin is the checkout's, which install.sh
	// finds and antler cannot see, so the line errs toward saying more.
	for _, x := range c.Crossings {
		if x.Source == config.CrossingFromPack {
			line("  project %s enables org-%s from pack %s in %s  (through %s extends %s)",
				config.ShowValue(x.Project), config.ShowValue(x.Org), config.ShowValue(x.Pack),
				pack.RootsOf(config.Project{Roots: x.Roots}), config.ShowValue(x.Child), config.ShowValue(x.Parent))
			continue
		}
		line("  project %s enables org-%s from %s in %s, wherever ./install.sh finds that plugin in its checkout  (through %s extends %s)",
			config.ShowValue(x.Project), config.ShowValue(x.Org), config.CrossingSource(x.Crossing),
			pack.RootsOf(config.Project{Roots: x.Roots}), config.ShowValue(x.Child), config.ShowValue(x.Parent))
	}
	for _, o := range orphans {
		line("  warning: organisation %s (%s) extends %s from this pack, and will not resolve after this update: %s",
			strconv.Quote(o.Org), config.ShowValue(render.Tilde(o.Origin)), config.ShowValue(o.Extends), config.ShowValue(o.Reason))
	}
	fmt.Fprintf(&b, "  %s pack %s into %s?", verb, render.Line(c.Manifest.Name), render.Line(render.Tilde(dest)))
	return b.String()
}

// bindSources is "<source> at <host>, ..." for a bound organisation's
// sources, or "(none)".
func bindSources(bd pack.Bind) string {
	if len(bd.Sources) == 0 {
		return "(none)"
	}
	parts := make([]string, len(bd.Sources))
	for i, s := range bd.Sources {
		parts[i] = config.ShowValue(s.Name) + " at " + config.ShowValue(s.Host)
	}
	return strings.Join(parts, ", ")
}

// bindPlugins is org-<o> then each ancestor's, nearest first: what
// install.sh would enable for a bound organisation in the project's roots,
// and does not when the binding is another pack's.
func bindPlugins(bd pack.Bind) []string {
	out := []string{"org-" + config.ShowValue(bd.Org)}
	for _, a := range bd.Lineage {
		out = append(out, "org-"+config.ShowValue(a))
	}
	return out
}

// enabledIn is "; ./install.sh will enable org-a, org-b in its clones" for
// the pack's organisation plugins on d's lineage, nearest first, and "" when
// there are none: those are the skills its clones start loading.
func enabledIn(c *pack.Contents, d pack.Descendant) string {
	var dirs []string
	for _, a := range d.Lineage {
		for _, p := range c.Plugins {
			if p.Kind == "org" && p.Target == a {
				dirs = append(dirs, p.Dir)
			}
		}
	}
	if len(dirs) == 0 {
		return ""
	}
	return "; ./install.sh will enable " + strings.Join(dirs, ", ") + " in its clones"
}

// projectsOf is "; its projects are enabled in <name> (<roots>), ..." for the
// projects a descendant serves, and "" when it serves none. A parent pack
// changes what loads in those clones as much as in its own projects', and
// only the descendant's projects say where, so the gate names them.
func projectsOf(d pack.Descendant) string {
	if len(d.Projects) == 0 {
		return ""
	}
	parts := make([]string, len(d.Projects))
	for i, p := range d.Projects {
		parts[i] = config.ShowValue(p.Name) + " (" + pack.RootsOf(config.Project{Roots: p.Roots}) + ")"
	}
	return "; its projects are enabled in " + strings.Join(parts, ", ")
}

// packOriginNote is where the pack came from as the summary's first line
// says it: "git <url>@<ref>, commit <8>" or "file <name>, sha256 <12>".
func packOriginNote(rec pack.Record) string {
	s := rec.Origin()
	switch {
	case rec.Commit != "":
		s += ", commit " + shortHex(rec.Commit, 8)
	case rec.SHA256 != "":
		s += ", sha256 " + shortHex(rec.SHA256, 12)
	}
	return s
}

func shortHex(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func orNoneList(names []string) string {
	if len(names) == 0 {
		return "(none)"
	}
	return strings.Join(names, ", ")
}

// summaryLine is the one way a line of a pack summary is written: every
// string argument through render.Line first (see packSummary).
func summaryLine(b *strings.Builder) func(format string, a ...any) {
	return func(format string, a ...any) {
		for i, v := range a {
			if s, ok := v.(string); ok {
				a[i] = render.Line(s)
			}
		}
		fmt.Fprintf(b, format+"\n", a...)
	}
}

// writeDeclarations is what c declares: every organisation and overlay --
// an organisation marked "(extends <parent>)" when it extends one, and
// "(trace tracked)" when it is, since tracked
// relaxes the confidentiality rail and a person must see that before saying
// yes; absent means none, as in a profile -- every source with its host
// and credential key, every source outside the pack its organisations
// reach, every project with its organisation, its roots and
// the file declaring it (a profile's block or a project config), every
// plugin. An install,
// an update and a remove print the same block, so what a person approves is
// said one way.
//
// marketplace is the pack's name, which its plugins are registered under.
func writeDeclarations(line func(string, ...any), c *pack.Contents, marketplace string) {
	// An organisation with neither roles nor extends is an overlay on one
	// declared elsewhere: it can change that organisation's defaults -- its
	// project key, its repositories -- for every command run under it, so
	// it is shown, apart from the organisations the pack declares.
	var orgs, overlays []string
	type src struct{ name, kind, host, key string }
	var srcs []src
	for _, d := range c.Docs {
		for name, o := range d.Organisations {
			if o.Declares() {
				// The effective trace when Validate computed it: tracked
				// only when every ancestor is (ruling 10). An installed copy
				// that did not validate has none, and its own declaration
				// is all there is to show.
				trace := pack.TraceOf(o)
				if t, ok := c.Traces[name]; ok {
					trace = t
				}
				row := config.ShowValue(name)
				if o.Extends != "" {
					row += " (extends " + config.ShowValue(o.Extends) + ")"
				}
				if trace == config.TraceTracked {
					row += " (trace " + config.TraceTracked + ")"
				}
				orgs = append(orgs, row)
			} else {
				overlays = append(overlays, name)
			}
		}
		for name, s := range d.Sources {
			srcs = append(srcs, src{name, s.Kind, s.Host, s.CredentialKey})
		}
	}
	sort.Strings(orgs)
	sort.Strings(overlays)
	sort.Slice(srcs, func(i, j int) bool { return srcs[i].name < srcs[j].name })

	line("  %-15s%s", "organisations", orNoneList(orgs))
	if len(overlays) > 0 {
		line("  %-15s%s  (defaults for organisations declared elsewhere)", "overlays", strings.Join(overlays, ", "))
	}
	if len(srcs) == 0 {
		line("  %-15s%s", "sources", "(none)")
	} else {
		line("  sources")
		for _, s := range srcs {
			row := fmt.Sprintf("    %-18s %-11s %-27s", render.Line(s.name), render.Line(s.kind), render.Line(s.host))
			if s.key != "" {
				row += " key " + render.Line(s.key)
			}
			line("%s", strings.TrimRight(row, " "))
		}
	}
	// Ruling 8: a source the pack's organisations use but do not declare --
	// inherited through extends, or named directly in roles -- is where the
	// person's token goes on the pack's behalf, so it is shown with its host
	// and its key, and where it comes from, like the pack's own.
	if len(c.Reaches) > 0 {
		line("  %-15s%s", "reaches", "(sources this pack's organisations use but do not declare)")
		for _, r := range c.Reaches {
			key := r.Source.CredentialKey
			if key == "" {
				key = "(none)"
			}
			line("    %s %s  %s  %s  key %s  (from %s, %s)",
				config.ShowValue(r.Org), string(r.Role), config.ShowValue(r.Source.Name), config.ShowValue(r.Source.Host),
				config.ShowValue(key), config.ShowValue(r.From), config.ShowValue(render.Tilde(r.Origin)))
		}
	}
	// A project's roots are where install.sh enables its organisation's
	// plugin at local scope, and where every command re-resolves to it.
	// Its file says which of the pack's files to read for the rest of it.
	byName := pack.ProjectsOf(c)
	projects := make([]string, 0, len(byName))
	for n := range byName {
		projects = append(projects, n)
	}
	sort.Strings(projects)
	if len(projects) == 0 {
		line("  %-15s%s", "projects", "(none)")
	} else {
		line("  projects")
		for _, n := range projects {
			p := byName[n]
			row := fmt.Sprintf("    %s -> %s  roots %s", render.Line(n), render.Line(p.Organisation), render.Line(pack.RootsOf(p)))
			if len(p.Also) > 0 {
				// Ruling 19: a project binding several organisations names
				// each, the primary first -- every one is read with the
				// person's credentials. A project binding one keeps its row.
				also := make([]string, len(p.Also))
				for i, o := range p.Also {
					also[i] = config.ShowValue(o)
				}
				row = fmt.Sprintf("    %s  primary %s, also %s  roots %s", render.Line(n), config.ShowValue(p.Organisation),
					strings.Join(also, ", "), render.Line(pack.RootsOf(p)))
			}
			if p.Origin != "" {
				row += "  (" + render.Line(render.Tilde(p.Origin)) + ")"
			}
			line("%s", row)
		}
	}
	if len(c.Plugins) == 0 {
		line("  %-15s%s", "plugins", "(none)")
	} else {
		dirs := make([]string, 0, len(c.Plugins))
		for _, p := range c.Plugins {
			dirs = append(dirs, p.Dir+pluginRuns(p))
		}
		line("  %-15s%s  (marketplace %s)", "plugins", strings.Join(dirs, ", "), marketplace)
	}
}

// pluginRuns is " (hooks, mcp)" for a plugin that ships what runs rather
// than what is read -- a hook on the person's tool calls, an MCP server --
// naming each, and "" for one that ships neither.
func pluginRuns(p pack.Plugin) string {
	var runs []string
	if p.Hooks {
		runs = append(runs, "hooks")
	}
	if p.MCP {
		runs = append(runs, "mcp")
	}
	if len(runs) == 0 {
		return ""
	}
	return " (" + strings.Join(runs, ", ") + ")"
}

// packRemoveSummary is the gate's text for pack remove: what goes with the
// pack -- its organisations and overlays, the sources they resolve to, its
// plugins -- then the question. c is the installed copy's contents, which
// stand on its discovered profiles alone when it no longer validates, and
// unreadable says why, so the person is told the list may be short.
//
// orphans are the installed organisations that stop resolving with the
// pack, each naming the pack's organisation it extends (ruling 8).
func packRemoveSummary(name, version string, c *pack.Contents, dest string, unreadable error, orphans []orphan) string {
	var b strings.Builder
	line := summaryLine(&b)
	line("  pack %s %s  (%s)", name, version, render.Tilde(dest))
	writeDeclarations(line, c, name)
	if unreadable != nil {
		line("  warning: the installed copy could not be read (%v), so it may declare more than is shown", unreadable.Error())
	}
	for _, d := range orphans {
		line("  warning: organisation %s (%s) extends %s, which goes with this pack; %s will not resolve until something declares %s",
			strconv.Quote(d.Org), config.ShowValue(render.Tilde(d.Origin)), config.ShowValue(d.Extends),
			config.ShowValue(d.Org), config.ShowValue(d.Extends))
	}
	fmt.Fprintf(&b, "  REMOVE pack %s %s?", render.Line(name), render.Line(version))
	return b.String()
}
