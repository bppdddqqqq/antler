package config

import (
	"encoding/json"
	"fmt"
)

// An organisation's trace says whether work done for it may leave a trace of
// the toolchain in its repositories. None is the default and the safe
// answer, so every path that cannot be sure reads as none.
const (
	TraceNone    = "none"
	TraceTracked = "tracked"
)

// orgStringHints says what to write instead of a value readOrgStrings
// cannot read as a string, per key.
var orgStringHints = map[string]string{
	"trace":   `write "none" or "tracked"`,
	"extends": "write the name of the organisation it extends",
}

// readOrgStrings reads each organisation's key ("trace", "extends") from the
// raw document as a string, by its exact key: the fields it fills are
// json:"-" so that no case variant can reach them (the key walk has already
// refused one by name). An organisation is in the result only when the key
// is present, so an explicit "" stays distinguishable from an absent key.
// readable is false when the document's schema predates the key: a strict
// document was refused for it already, and a lenient integer one was warned
// that it is ignored -- so it IS ignored, and every organisation reads as
// not carrying it (no trace reads as none; no extends inherits nothing).
func readOrgStrings(top map[string]json.RawMessage, key string, readable bool) (map[string]string, error) {
	out := map[string]string{}
	if !readable {
		return out, nil
	}
	var orgs map[string]map[string]json.RawMessage
	if json.Unmarshal(top["organisations"], &orgs) != nil {
		// Not an object of objects: the typed decode refuses it with its
		// own error, so this adds nothing.
		return out, nil
	}
	for name, fields := range orgs {
		raw, ok := fields[key]
		if !ok {
			continue
		}
		var t string
		if err := json.Unmarshal(raw, &t); err != nil {
			return nil, fmt.Errorf("organisation %q: %s %s is not a string; %s", name, key, showValue(string(raw)), orgStringHints[key])
		}
		out[name] = t
	}
	return out, nil
}

// orgKeyPresent is the organisations whose entry carries key, whatever its
// value: nothing when organisations is not an object of objects, which the
// typed decode refuses with its own error.
func orgKeyPresent(top map[string]json.RawMessage, key string) map[string]bool {
	out := map[string]bool{}
	var orgs map[string]map[string]json.RawMessage
	if json.Unmarshal(top["organisations"], &orgs) != nil {
		return out
	}
	for name, fields := range orgs {
		if _, ok := fields[key]; ok {
			out[name] = true
		}
	}
	return out
}

// checkTrace refuses a trace value outside {"", none, tracked}, and any trace
// on an entry that is not a declaration (an overlay).
func checkTrace(o Organisation) error {
	if o.Trace == "" {
		return nil
	}
	if !o.Declares() {
		return fmt.Errorf("trace is declared where its roles are; an overlay may not set it")
	}
	if o.Trace != TraceNone && o.Trace != TraceTracked {
		return fmt.Errorf("trace %q is not %q or %q", o.Trace, TraceNone, TraceTracked)
	}
	return nil
}

// TraceOf is the strictest trace over orgs: tracked only when every one
// resolves and declares "tracked", and so does every organisation it
// extends. An empty list is none.
//
// trace is never inherited. A child's own declaration is required, so it
// never becomes tracked because its parent is; and every ancestor's is
// required too, so it cannot escape its parent's none -- the parent's roles
// are the parent's servers, and a marker in that parent's repositories is
// exactly the leak the rail exists for.
func (c *Catalog) TraceOf(orgs []string) string {
	if len(orgs) == 0 {
		return TraceNone
	}
	for _, name := range orgs {
		if c.Resolvable(name) != nil {
			return TraceNone
		}
		o := c.Organisations[name]
		if o.Trace != TraceTracked {
			return TraceNone
		}
		for _, a := range o.Lineage {
			if c.Organisations[a].Trace != TraceTracked {
				return TraceNone
			}
		}
	}
	return TraceTracked
}

// TraceFor is TraceOf for a resolution's shape: the project's bound
// organisations when project != "" (its primary and every "also"), else org.
func (c *Catalog) TraceFor(project, org string) string {
	if project != "" {
		p, ok := c.Projects[project]
		if !ok {
			return TraceNone
		}
		return c.TraceOf(p.Bound())
	}
	if org == "" {
		return TraceNone
	}
	return c.TraceOf([]string{org})
}
