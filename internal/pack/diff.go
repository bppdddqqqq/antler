package pack

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"

	"github.com/bppdddqqqq/antler/pkg/config"
)

// Change is one line of what an install or update changes, as the gate
// summary prints it.
type Change struct {
	Op   string // "+", "-", "~"
	Kind string // "organisation", "overlay", "source", "project", "enables", "plugin", "profile"
	Name string
	Note string // "jira  jira.example.invalid", "host a -> b  (credential key k will be sent to b)"
}

func (c Change) String() string {
	s := c.Op + " " + c.Kind + " " + c.Name
	if c.Note != "" {
		s += "  " + c.Note
	}
	return s
}

// Diff compares the installed contents (nil for a first install) with the
// staged ones: organisations, then overlays, then sources, then projects,
// then the other packs' plugins its projects enable through extends, then
// plugins, then profiles, each in name order. An overlay -- an organisation entry
// without roles -- changes the defaults of one declared elsewhere, so a
// change to its content is a "~" too.
//
// A source whose host changed is always a "~" with the credential note; a
// changed kind, key or contract is a "~" naming each field. An
// organisation whose trace changed is a "~" too, and one arriving tracked
// says so: tracked relaxes the confidentiality rail (ruling 15).
//
// The credential notes are config.MovedHosts', the same function `profile
// import` prints from, so a pack and a profile say one thing about a token
// going somewhere new. It is keyed on the credential key rather than the
// source name, which is what catches a source renamed while its host moved
// (ruling 6): by name that is an add and a remove, and the token's new
// destination would go unsaid.
func Diff(installed, staged *Contents) []Change {
	if installed == nil {
		installed = &Contents{}
	}
	if staged == nil {
		staged = &Contents{}
	}
	var out []Change
	out = append(out, diffOrganisations(organisationsOf(installed), organisationsOf(staged))...)
	out = append(out, diffOverlays(overlaysOf(installed), overlaysOf(staged))...)
	out = append(out, diffSources(sourcesOf(installed), sourcesOf(staged))...)
	out = append(out, diffProjects(ProjectsOf(installed), ProjectsOf(staged))...)
	out = append(out, diffCrossings(installed.Crossings, staged.Crossings)...)
	out = append(out, diffNames("plugin", pluginsOf(installed), pluginsOf(staged))...)
	out = append(out, diffNames("profile", profilesOf(installed), profilesOf(staged))...)
	return out
}

// diffNames is "-" and "+" for names present on one side only, name order.
func diffNames(kind string, old, new map[string]bool) []Change {
	var out []Change
	for _, n := range unionOf(old, new) {
		switch {
		case old[n] && !new[n]:
			out = append(out, Change{Op: "-", Kind: kind, Name: n})
		case new[n] && !old[n]:
			out = append(out, Change{Op: "+", Kind: kind, Name: n})
		}
	}
	return out
}

func diffSources(old, new map[string]config.Source) []Change {
	moves := map[string]config.HostMove{}
	for _, m := range config.MovedHosts(&config.Document{Sources: old}, &config.Document{Sources: new}) {
		moves[m.Source] = m
	}
	var out []Change
	for _, n := range unionOf(old, new) {
		was, inOld := old[n]
		now, inNew := new[n]
		switch {
		case inOld && !inNew:
			out = append(out, Change{Op: "-", Kind: "source", Name: n, Note: was.Kind + "  " + was.Host})
		case inNew && !inOld:
			// A new name carrying a key that already went to another host is
			// that token moving, whatever the source is called now.
			if m, ok := moves[n]; ok && m.From != "" {
				out = append(out, Change{Op: "~", Kind: "source", Name: n, Note: m.Note()})
				continue
			}
			out = append(out, Change{Op: "+", Kind: "source", Name: n, Note: now.Kind + "  " + now.Host})
		default:
			if note := sourceChange(was, now, moves[n]); note != "" {
				out = append(out, Change{Op: "~", Kind: "source", Name: n, Note: note})
			}
		}
	}
	return out
}

// sourceChange names each field of one source that differs, "" for none.
// m is the source's credential move, the zero value when it has none.
func sourceChange(was, now config.Source, m config.HostMove) string {
	var notes []string
	field := func(name, a, b string) {
		if a != b {
			notes = append(notes, fmt.Sprintf("%s %s -> %s", name, orNone(a), orNone(b)))
		}
	}
	field("kind", was.Kind, now.Kind)
	field("key", was.CredentialKey, now.CredentialKey)
	field("contract", was.Contract, now.Contract)
	switch {
	case m.Source != "":
		notes = append(notes, m.Note())
	case !strings.EqualFold(was.Host, now.Host):
		// The key already went to the new host from another source, or there
		// is no key: still a move, and still said with where any key goes.
		note := fmt.Sprintf("host %s -> %s", was.Host, now.Host)
		if now.CredentialKey != "" {
			note += fmt.Sprintf("  (credential key %s will be sent to %s)", now.CredentialKey, now.Host)
		}
		notes = append(notes, note)
	}
	return strings.Join(notes, "  ")
}

func orNone(s string) string {
	if s == "" {
		return "(none)"
	}
	return s
}

func unionOf[V any](a, b map[string]V) []string {
	seen := map[string]bool{}
	var out []string
	for _, m := range []map[string]V{a, b} {
		for k := range m {
			if !seen[k] {
				seen[k] = true
				out = append(out, k)
			}
		}
	}
	sort.Strings(out)
	return out
}

// sourcesOf is every source the contents' profiles declare; on a name
// declared twice the later document wins, as it does on the search path.
func sourcesOf(c *Contents) map[string]config.Source {
	out := map[string]config.Source{}
	for _, d := range c.Docs {
		for n, s := range d.Sources {
			out[n] = s
		}
	}
	return out
}

// organisationsOf is every declared organisation (roles or extends); any
// other entry is an overlay on somebody else's, and declares nothing.
func organisationsOf(c *Contents) map[string]config.Organisation {
	out := map[string]config.Organisation{}
	for _, d := range c.Docs {
		for n, o := range d.Organisations {
			if o.Declares() {
				out[n] = o
			}
		}
	}
	return out
}

// TraceOf is an organisation's trace as the gate says it: an undeclared
// one reads as none, as everywhere else.
func TraceOf(o config.Organisation) string {
	if o.Trace == "" {
		return config.TraceNone
	}
	return o.Trace
}

// diffOrganisations is diffNames for organisations, with each one's trace,
// parent and roles: a new organisation says what it extends and whether it
// arrives tracked, and a trace, an extends or a roles list that changed is
// a "~" line of its own. A re-parented organisation, or one whose roles
// changed, moves the work of every organisation extending it (Phase 4
// ruling 10). The roles compared are the DECLARED ones: a diff is of
// documents, and what a child inherits is said by its parent's own line.
func diffOrganisations(old, new map[string]config.Organisation) []Change {
	var out []Change
	for _, n := range unionOf(old, new) {
		was, inOld := old[n]
		now, inNew := new[n]
		switch {
		case inOld && !inNew:
			out = append(out, Change{Op: "-", Kind: "organisation", Name: n})
		case inNew && !inOld:
			var notes []string
			if now.Extends != "" {
				notes = append(notes, "extends "+now.Extends)
			}
			if TraceOf(now) == config.TraceTracked {
				notes = append(notes, "trace "+config.TraceTracked)
			}
			out = append(out, Change{Op: "+", Kind: "organisation", Name: n, Note: strings.Join(notes, ", ")})
		default:
			if TraceOf(was) != TraceOf(now) {
				out = append(out, Change{Op: "~", Kind: "organisation", Name: n,
					Note: fmt.Sprintf("trace %s -> %s", TraceOf(was), TraceOf(now))})
			}
			if was.Extends != now.Extends {
				out = append(out, Change{Op: "~", Kind: "organisation", Name: n,
					Note: fmt.Sprintf("extends %s -> %s", orNone(was.Extends), orNone(now.Extends))})
			}
			if a, b := RolesOf(was), RolesOf(now); a != b {
				out = append(out, Change{Op: "~", Kind: "organisation", Name: n,
					Note: fmt.Sprintf("roles %s -> %s", a, b)})
			}
		}
	}
	return out
}

// RolesOf is an organisation's declared roles as the diff says them:
// role=source in role order, space-joined, "(none)" for none.
func RolesOf(o config.Organisation) string {
	var parts []string
	for _, r := range config.AllRoles {
		if s := o.Roles[r]; s != "" {
			parts = append(parts, string(r)+"="+s)
		}
	}
	return orNone(strings.Join(parts, " "))
}

// diffOverlays is diffNames for overlays, plus "~" for one whose content
// changed: an overlay's whole job is the defaults it carries.
func diffOverlays(old, new map[string]config.Organisation) []Change {
	var out []Change
	for _, n := range unionOf(old, new) {
		was, inOld := old[n]
		now, inNew := new[n]
		switch {
		case inOld && !inNew:
			out = append(out, Change{Op: "-", Kind: "overlay", Name: n})
		case inNew && !inOld:
			out = append(out, Change{Op: "+", Kind: "overlay", Name: n})
		case !reflect.DeepEqual(was, now):
			out = append(out, Change{Op: "~", Kind: "overlay", Name: n, Note: "its defaults changed"})
		}
	}
	return out
}

// overlaysOf is every organisation entry declaring nothing (neither roles
// nor extends): defaults laid over an organisation some other document
// declares.
func overlaysOf(c *Contents) map[string]config.Organisation {
	out := map[string]config.Organisation{}
	for _, d := range c.Docs {
		for n, o := range d.Organisations {
			if !o.Declares() {
				out[n] = o
			}
		}
	}
	return out
}

// diffProjects is a project's organisation and roots, each side. A project's
// roots are where install.sh enables its organisation's plugin at local
// scope and where commands re-resolve to it, so a change to them is said
// like a change to a source's host.
func diffProjects(old, new map[string]config.Project) []Change {
	var out []Change
	for _, n := range unionOf(old, new) {
		was, inOld := old[n]
		now, inNew := new[n]
		switch {
		case inOld && !inNew:
			out = append(out, Change{Op: "-", Kind: "project", Name: n, Note: ProjectNote(was)})
		case inNew && !inOld:
			out = append(out, Change{Op: "+", Kind: "project", Name: n, Note: ProjectNote(now)})
		default:
			var notes []string
			if was.Organisation != now.Organisation {
				notes = append(notes, fmt.Sprintf("organisation %s -> %s", was.Organisation, now.Organisation))
			}
			// Ruling 19: an update widening what a project reads with the
			// person's credentials is said before they say yes.
			if a, b := alsoOf(was), alsoOf(now); a != b {
				notes = append(notes, fmt.Sprintf("also %s -> %s", a, b))
			}
			if a, b := RootsOf(was), RootsOf(now); a != b {
				notes = append(notes, fmt.Sprintf("roots %s -> %s", a, b))
			}
			if !sameJSON(was.Settings, now.Settings) {
				notes = append(notes, "its settings changed")
			}
			if len(notes) > 0 {
				out = append(out, Change{Op: "~", Kind: "project", Name: n, Note: strings.Join(notes, "  ")})
			}
		}
	}
	return out
}

// diffCrossings is "+" and "-" for another pack's organisation plugin that a
// project of the pack starts or stops enabling through extends (task 9b),
// by project then plugin. Its roots moving is the project's own "~" line.
func diffCrossings(old, new []Crossing) []Change {
	key := func(x Crossing) string { return x.Project + "\x00" + x.Org }
	was, now := map[string]Crossing{}, map[string]Crossing{}
	for _, x := range old {
		was[key(x)] = x
	}
	for _, x := range new {
		now[key(x)] = x
	}
	var out []Change
	for _, k := range unionOf(was, now) {
		x, inOld := was[k]
		y, inNew := now[k]
		switch {
		case inOld && !inNew:
			out = append(out, Change{Op: "-", Kind: "enables", Name: "org-" + x.Org, Note: CrossingNote(x)})
		case inNew && !inOld:
			out = append(out, Change{Op: "+", Kind: "enables", Name: "org-" + y.Org, Note: CrossingNote(y)})
		}
	}
	return out
}

// CrossingNote is "from pack <p> in <roots>  (project <n>, through <child>
// extends <parent>)", as the diff says a crossing.
//
// An ancestor no pack declares is "from your profiles" or "from
// $ANTLER_PROFILE_PATH", with the condition the gate line says.
func CrossingNote(x Crossing) string {
	where := ""
	if x.Source != config.CrossingFromPack {
		where = ", wherever ./install.sh finds that plugin in its checkout"
	}
	return fmt.Sprintf("from %s in %s%s  (project %s, through %s extends %s)",
		config.CrossingSource(x.Crossing), RootsOf(config.Project{Roots: x.Roots}), where, config.ShowValue(x.Project),
		config.ShowValue(x.Child), config.ShowValue(x.Parent))
}

// sameJSON is two raw values meaning the same thing: a project moved from
// a profile's block into its own file, or a file reindented, carries its
// settings in other bytes and has not changed them. Absent and null are
// the same; anything that does not decode is compared byte for byte.
func sameJSON(a, b json.RawMessage) bool {
	var va, vb any
	if len(a) > 0 && json.Unmarshal(a, &va) != nil || len(b) > 0 && json.Unmarshal(b, &vb) != nil {
		return reflect.DeepEqual(a, b)
	}
	return reflect.DeepEqual(va, vb)
}

// ProjectNote is "<organisation>  roots <a, b>", as Diff says a project,
// with "  also [<b>, <c>]" after it when the project binds further
// organisations: a project added or removed widens or narrows what the
// person's credentials read just as an "also" change on one kept does.
func ProjectNote(p config.Project) string {
	note := p.Organisation + "  roots " + RootsOf(p)
	if len(p.Also) > 0 {
		note += "  also " + alsoOf(p)
	}
	return note
}

// alsoOf is a project's "also" organisations as "[a, b]", "[]" for none.
func alsoOf(p config.Project) string {
	return "[" + strings.Join(p.Also, ", ") + "]"
}

// RootsOf is a project's roots comma-separated, "(none)" for none.
func RootsOf(p config.Project) string {
	if len(p.Roots) == 0 {
		return "(none)"
	}
	return strings.Join(p.Roots, ", ")
}

// ProjectsOf is every project the contents declare -- profile blocks, then
// project configs, which win -- for the summary and the diff. The later
// document wins a name declared twice, as on the search path; Validate
// refuses a pack declaring one twice, so that is only an installed copy
// this antler would no longer accept.
func ProjectsOf(c *Contents) map[string]config.Project {
	out := map[string]config.Project{}
	for _, d := range c.Docs {
		for n, p := range d.Projects {
			out[n] = p
		}
	}
	for _, p := range c.Projects {
		out[p.Name] = p.Project()
	}
	return out
}

func pluginsOf(c *Contents) map[string]bool {
	out := map[string]bool{}
	for _, p := range c.Plugins {
		out[p.Dir] = true
	}
	return out
}

func profilesOf(c *Contents) map[string]bool {
	out := map[string]bool{}
	for _, d := range c.Docs {
		out[d.Name] = true
	}
	return out
}
