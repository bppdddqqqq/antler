package config

import (
	"fmt"
	"sort"
	"strings"
)

// maxExtendsDepth is how many ancestors an organisation may have: enough for
// company -> division -> department -> team. A deeper chain is almost
// certainly a loop nobody noticed, and it would make `antler config`
// unreviewable, so it is broken by name rather than followed.
const maxExtendsDepth = 4

// firstExtendsSchema is the schema that introduced organisations.*.extends.
var firstExtendsSchema = SchemaVersion{3, 2}

// writtenSchema is v as the document spelled it: an integer schema is
// written "3", not "3.0".
func writtenSchema(v SchemaVersion, legacy bool) string {
	if legacy {
		return fmt.Sprint(v.Major)
	}
	return v.String()
}

// lineage is one organisation's ancestors, nearest first, or why it has none
// that can be built: cause is the Clashes line ("...; <o> does not resolve"),
// reason the same fact without that tail -- what Organisation.Broken holds and
// Resolvable wraps in its own "does not resolve" -- and root the reason of the
// organisation where the chain actually breaks, which a descendant names
// rather than only its next link.
type lineage struct {
	chain               []string
	cause, reason, root string
}

// resolveLineage fills Lineage, the flattened Roles/RoleFrom/AlwaysShowFields
// and Broken for every organisation, and appends one Clashes line per root
// cause. Called last in BuildCatalog, so every catalog -- Assemble's, a pack
// validation's, a test's -- has it.
//
// A broken lineage refuses that organisation and its descendants, never the
// configuration: making it fatal would stop every command on the machine
// because of one team's profile.
func (c *Catalog) resolveLineage() {
	memo := map[string]lineage{}
	reported := map[string]bool{}
	for _, name := range sortedKeys(c.Organisations) {
		o := c.Organisations[name]
		l := c.lineageOf(name, memo)
		if l.cause != "" {
			o.Broken, o.brokenLine, o.Lineage, o.RoleFrom = l.reason, l.cause, nil, nil
			if !reported[l.cause] {
				reported[l.cause] = true
				c.Clashes = append(c.Clashes, l.cause)
			}
			c.Organisations[name] = o
			continue
		}
		o.Lineage = l.chain
		// Farthest ancestor first, the organisation itself last, so the
		// nearest declaration of a role wins. Each layer's DECLARED roles
		// are read, never a value already flattened, or the order the map
		// is walked in would leak into the result.
		roles, from := map[Role]string{}, map[Role]string{}
		for i := len(l.chain) - 1; i >= -1; i-- {
			src := o
			if i >= 0 {
				src = c.Organisations[l.chain[i]]
			}
			for r, s := range src.declared {
				roles[r], from[r] = s, src.Name
			}
		}
		o.Roles, o.RoleFrom = roles, from
		// A list is overridden whole: the organisation's own when it
		// declares one ([] clears it), else the nearest ancestor's.
		o.AlwaysShowFields = o.declaredShow
		if o.AlwaysShowFields == nil {
			for _, a := range l.chain {
				if f := c.Organisations[a].declaredShow; f != nil {
					o.AlwaysShowFields = f
					break
				}
			}
		}
		c.Organisations[name] = o
	}
}

// lineageOf is name's lineage, memoised. It recurses into the parent only
// when name is on no cycle, and a walk into a cycle stops at the first
// member it reaches (that member's own cycle check), so it terminates on
// every input.
func (c *Catalog) lineageOf(name string, memo map[string]lineage) lineage {
	if l, ok := memo[name]; ok {
		return l
	}
	var l lineage
	o := c.Organisations[name]
	parent := o.Extends
	if parent != "" {
		if p, ok := c.Organisations[parent]; !ok || !p.Declares() {
			// A roleless entry only reaches the catalog folded into a
			// declaration, and a skipped pack's claims never reach it, so
			// "absent" covers an overlay-only parent and a claimed one.
			l = brokenAt(name, fmt.Sprintf("organisation %q extends %q, which no profile declares (an overlay or a skipped pack's claim declares nothing)",
				name, parent))
		} else if cycle := c.cycleThrough(name); cycle != nil {
			l.reason = cycleReason(cycle)
			l.root, l.cause = l.reason, l.reason+"; none of them resolves"
		} else {
			pl := c.lineageOf(parent, memo)
			switch {
			case pl.cause != "":
				// The root cause, however far up: "extends kid, which does
				// not resolve" alone sends the reader up the chain one link
				// at a time.
				l = brokenAt(name, fmt.Sprintf("organisation %q extends %q, which does not resolve: %s", name, parent, pl.root))
				l.root = pl.root
			case len(pl.chain)+1 > maxExtendsDepth:
				walk := append([]string{name, parent}, pl.chain...)
				l = brokenAt(name, fmt.Sprintf("organisation %q extends a chain longer than %d (%s)",
					name, maxExtendsDepth, strings.Join(showValues(walk), " -> ")))
			default:
				l.chain = append([]string{parent}, pl.chain...)
			}
		}
	}
	memo[name] = l
	return l
}

// cycleThrough is the cycle name is on, in walk order from name, or nil when
// following extends from name never comes back to it. Bounded by a visited
// set: the walk ends at a repeat, a missing parent or an organisation that
// extends nothing.
func (c *Catalog) cycleThrough(name string) []string {
	path := []string{name}
	seen := map[string]bool{name: true}
	cur := c.Organisations[name].Extends
	for cur != "" {
		if cur == name {
			return path
		}
		o, ok := c.Organisations[cur]
		if !ok || seen[cur] {
			return nil
		}
		seen[cur] = true
		path = append(path, cur)
		cur = o.Extends
	}
	return nil
}

// brokenAt is the lineage of an organisation that breaks for reason: its
// own root cause unless the caller says otherwise, and its Clashes line.
func brokenAt(name, reason string) lineage {
	return lineage{reason: reason, root: reason, cause: reason + "; " + showValue(name) + " does not resolve"}
}

// cycleReason names a cycle's members sorted, and the cycle in walk order from
// the alphabetically first member, so every member's line is the same line.
func cycleReason(cycle []string) string {
	first := 0
	for i, n := range cycle {
		if n < cycle[first] {
			first = i
		}
	}
	walk := append(append([]string{}, cycle[first:]...), cycle[:first]...)
	walk = append(walk, walk[0])
	members := append([]string{}, cycle...)
	sort.Strings(members)
	quoted := make([]string, len(members))
	for i, m := range members {
		quoted[i] = fmt.Sprintf("%q", m)
	}
	return fmt.Sprintf("organisations %s extend each other (%s)",
		strings.Join(quoted, ", "), strings.Join(showValues(walk), " -> "))
}

// Layers is the organisation then each ancestor, nearest first; nil when the
// name is unknown. A broken organisation's layers are itself alone.
func (c *Catalog) Layers(name string) []Organisation {
	o, ok := c.Organisations[name]
	if !ok {
		return nil
	}
	out := []Organisation{o}
	for _, a := range o.Lineage {
		out = append(out, c.Organisations[a])
	}
	return out
}

// Resolvable is nil for a declared organisation whose lineage builds, else
// the refusal: no organisation named <o> / organisation "<o>" does not
// resolve: <reason>. It is the one check every resolution reaching an
// organisation goes through.
func (c *Catalog) Resolvable(name string) error {
	o, ok := c.Organisations[name]
	if !ok || !o.Declares() {
		return fmt.Errorf("no organisation named %q", name)
	}
	if o.Broken != "" {
		return &UnresolvableError{Org: name, Reason: o.Broken}
	}
	return nil
}

// UnresolvableError is Resolvable's refusal of an organisation that is
// declared but whose lineage cannot be built, typed so that a caller that
// does not fail on a resolution error -- `antler config` -- can still tell
// it apart from an organisation nobody declares and say why.
type UnresolvableError struct{ Org, Reason string }

func (e *UnresolvableError) Error() string {
	return fmt.Sprintf("organisation %q does not resolve: %s", e.Org, e.Reason)
}

// ExtendedBy is every organisation whose lineage includes name, sorted.
func (c *Catalog) ExtendedBy(name string) []string {
	var out []string
	for _, n := range sortedKeys(c.Organisations) {
		for _, a := range c.Organisations[n].Lineage {
			if a == name {
				out = append(out, n)
				break
			}
		}
	}
	return out
}
