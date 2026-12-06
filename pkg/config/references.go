package config

import "fmt"

// UnresolvedReferences names what a profile points at that neither it nor
// any document in others declares: a role's source, a project's
// organisation, and an organisation of its own whose lineage cannot be
// built (Phase 4 ruling 6). `antler profile import` and a pack install
// refuse on it, because the alternative is a profile that installs cleanly
// and fails every command that reaches it.
func UnresolvedReferences(d *Document, others []*Document) []string {
	refs, lineages := SplitUnresolvedReferences(d, others)
	return append(refs, lineages...)
}

// SplitUnresolvedReferences is UnresolvedReferences in its two kinds: refs,
// a name pointing at nothing installed -- which installing the profile that
// declares it fixes -- and lineages, one line per broken lineage, each
// carrying its own remedy when it has one (a cycle has none an install
// gives). A caller adding a remedy of its own adds it to refs alone.
func SplitUnresolvedReferences(d *Document, others []*Document) (refs, lineages []string) {
	// d last, and once: a pack validates each document against a universe
	// that already holds it, and d's own declarations are the ones judged.
	docs := make([]*Document, 0, len(others)+1)
	for _, doc := range others {
		if doc != d && !doc.Unloaded {
			// A skipped pack's claims: nothing of it resolves.
			docs = append(docs, doc)
		}
	}
	docs = append(docs, d)
	sources, orgs := map[string]bool{}, map[string]bool{}
	for _, doc := range docs {
		for name := range doc.Sources {
			sources[name] = true
		}
		for name, o := range doc.Organisations {
			// An overlay declares nothing, so nothing can belong to it.
			if o.Declares() {
				orgs[name] = true
			}
		}
	}
	for _, oname := range sortedKeys(d.Organisations) {
		o := d.Organisations[oname]
		for _, role := range AllRoles {
			if s, ok := o.Roles[role]; ok && s != "" && !sources[s] {
				refs = append(refs, fmt.Sprintf("organisation %q fills %s with source %q, which no profile declares", oname, role, s))
			}
		}
	}
	for _, pname := range sortedKeys(d.Projects) {
		if p := d.Projects[pname]; p.Organisation != "" && !orgs[p.Organisation] {
			refs = append(refs, fmt.Sprintf("project %q belongs to organisation %q, which no profile declares", pname, p.Organisation))
		}
	}
	// Last, so the lines above read as they always have. The catalog is
	// built with d winning, which is what installing it would mean.
	// One line per root cause, as the catalog reports it at load: a cycle
	// among the profile's own organisations is one line, not one per member.
	cat := BuildCatalog(docs)
	said := map[string]bool{}
	for _, oname := range sortedKeys(d.Organisations) {
		o := d.Organisations[oname]
		broken := cat.Organisations[oname].brokenLine
		if !o.Declares() || broken == "" || said[broken] {
			continue
		}
		said[broken] = true
		line := broken
		if p, ok := cat.Organisations[o.Extends]; o.Extends != "" && (!ok || !p.Declares()) {
			line += "; install the profile or pack declaring it first"
		}
		lineages = append(lineages, line)
	}
	return refs, lineages
}
