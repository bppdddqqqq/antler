package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// fieldMeta is a create, edit or transition screen: the fields the server will
// accept, keyed by fieldId and *in the order the server listed them*.
//
// The order is not cosmetic. reportMissing prints one line per missing required
// field and names the first of them in its closing hint, so a Go map here would
// print a different block -- and a different hint -- from the Python implementation's on any issue
// with two required fields missing. Key ordering is the recurring failure of
// this port; see docs/go-port-handover.md section 3.
type fieldMeta struct {
	order []string
	byID  map[string]map[string]any
}

func newFieldMeta() *fieldMeta {
	return &fieldMeta{byID: map[string]map[string]any{}}
}

func (m *fieldMeta) add(id string, spec map[string]any) {
	if _, seen := m.byID[id]; !seen {
		m.order = append(m.order, id)
	}
	m.byID[id] = spec
}

func (m *fieldMeta) get(id string) map[string]any { return m.byID[id] }
func (m *fieldMeta) len() int                     { return len(m.order) }

// sortedIDs is what an error message lists, which Python spells sorted(meta).
func (m *fieldMeta) sortedIDs() []string {
	out := append([]string{}, m.order...)
	sort.Strings(out)
	return out
}

// resolve turns what a --field named into the screen's field id: the id
// itself, or a field's NAME, compared without case (#213, #266). Reads have
// always taken a name -- `antler issue KEY --field Product` -- and a write
// refusing the same word, while listing only ids nobody can read, sent people
// to the web UI to learn "Epic Link" is customfield_10008. The screen's own
// names answer it with no further request, and they are the names of THIS
// screen, so a name another project uses for a different field cannot match.
// A name two fields share is refused rather than guessed.
func (m *fieldMeta) resolve(key, where string) (string, error) {
	if m.get(key) != nil {
		return key, nil
	}
	var hits []string
	for _, id := range m.order {
		if name := str(m.byID[id]["name"]); name != "" && strings.EqualFold(name, key) {
			hits = append(hits, id)
		}
	}
	switch len(hits) {
	case 1:
		return hits[0], nil
	case 0:
		return "", fmt.Errorf("field %s is not available on %s.\n  Available: %s",
			pyRepr(key), where, m.available())
	}
	sort.Strings(hits)
	var named []string
	for _, id := range hits {
		named = append(named, m.label(id))
	}
	return "", fmt.Errorf("field %s names %d fields on %s: %s.\n  pass the id instead, e.g. --field %s=<value>",
		pyRepr(key), len(hits), where, strings.Join(named, ", "), hits[0])
}

// label is a field as a person and the command line both read it: "Name (id)",
// or the bare id when the screen gave it no name of its own.
func (m *fieldMeta) label(id string) string {
	if name := str(m.byID[id]["name"]); name != "" && !strings.EqualFold(name, id) {
		return name + " (" + id + ")"
	}
	return id
}

// available is the refusal's list: every field on the screen, by id order.
func (m *fieldMeta) available() string {
	var out []string
	for _, id := range m.sortedIDs() {
		out = append(out, m.label(id))
	}
	if len(out) == 0 {
		return "(none)"
	}
	return strings.Join(out, ", ")
}

// fromValues indexes a createmeta `values` array, whose entries carry their own
// fieldId.
func fieldMetaFromValues(values []any) *fieldMeta {
	m := newFieldMeta()
	for _, raw := range values {
		f, _ := raw.(map[string]any)
		m.add(str(f["fieldId"]), f)
	}
	return m
}

// fromFieldsObject indexes an editmeta or transition `fields` object, which is
// keyed by field id instead, and injects fieldId so coerce's error messages read
// the same either way. Python does this with dict(spec, fieldId=fid).
func fieldMetaFromFieldsObject(raw json.RawMessage) (*fieldMeta, error) {
	m := newFieldMeta()
	if len(strings.TrimSpace(string(raw))) == 0 || string(raw) == "null" {
		return m, nil
	}
	order, byKey, err := decodeOrderedJSONObject(raw)
	if err != nil {
		return nil, err
	}
	for _, id := range order {
		spec, _ := byKey[id].(map[string]any)
		if spec == nil {
			spec = map[string]any{}
		}
		withID := map[string]any{"fieldId": id}
		for k, v := range spec {
			withID[k] = v
		}
		m.add(id, withID)
	}
	return m, nil
}

// decodeOrderedJSONObject reads a JSON object keeping its key order, which
// encoding/json throws away when decoding into a map.
func decodeOrderedJSONObject(raw []byte) ([]string, map[string]any, error) {
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	tok, err := dec.Token()
	if err != nil {
		return nil, nil, err
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return nil, nil, fmt.Errorf("not a JSON object")
	}
	var order []string
	out := map[string]any{}
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return nil, nil, err
		}
		key, ok := kt.(string)
		if !ok {
			return nil, nil, fmt.Errorf("non-string key")
		}
		var val any
		if err := dec.Decode(&val); err != nil {
			return nil, nil, err
		}
		if _, seen := out[key]; !seen {
			order = append(order, key)
		}
		out[key] = val
	}
	return order, out, nil
}

// ---------- coercion ----------

// coerceKinds are the schema types Jira wants as {"name": v} rather than a bare
// string.
var coerceKinds = map[string]bool{
	"user": true, "priority": true, "component": true, "version": true,
	"resolution": true, "issuetype": true, "group": true,
}

// coerce shapes a string from the command line into what one field's schema
// expects. An array-valued field splits its value on commas.
func coerce(field map[string]any, raw string) (any, error) {
	schema, _ := field["schema"].(map[string]any)
	kind := str(schema["items"])
	if kind == "" {
		kind = str(schema["type"])
	}
	allowed := list_(field["allowedValues"])

	one := func(v string) (any, error) {
		if len(allowed) > 0 {
			for _, rawAV := range allowed {
				av, _ := rawAV.(map[string]any)
				for _, key := range []string{"value", "name", "key"} {
					if strings.EqualFold(pyStr(av[key]), v) {
						return newOrdered().set(key, av[key]), nil
					}
				}
			}
			options := make([]string, 0, len(allowed))
			for _, rawAV := range allowed {
				av, _ := rawAV.(map[string]any)
				options = append(options, firstOf(av, "value", "name", "key"))
			}
			return nil, fmt.Errorf("%s is not a valid value for %s (%s). Allowed: %s",
				pyRepr(v), str(field["fieldId"]), str(field["name"]),
				strings.Join(options, ", "))
		}
		if coerceKinds[kind] {
			return newOrdered().set("name", v), nil
		}
		if kind == "option" {
			return newOrdered().set("value", v), nil
		}
		if kind == "number" {
			// Python's int()/float() raise on nonsense and the traceback is
			// not worth reproducing; a clean error is the one divergence here.
			if strings.Contains(v, ".") {
				f, err := strconv.ParseFloat(v, 64)
				if err != nil {
					return nil, fmt.Errorf("could not read %s as a number for %s",
						pyRepr(v), str(field["fieldId"]))
				}
				return rawFloat(render.PyFloat(f)), nil
			}
			n, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil {
				return nil, fmt.Errorf("could not read %s as a number for %s",
					pyRepr(v), str(field["fieldId"]))
			}
			return n, nil
		}
		return v, nil
	}

	if _, isArray := schema["items"]; isArray {
		out := []any{}
		for _, part := range strings.Split(raw, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			v, err := one(part)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	}
	return one(raw)
}

// pyStr is str(x) for the scalars an allowedValues entry holds, so a numeric
// option matches the string the user typed -- Python compares
// str(av.get(key, "")).lower().
func pyStr(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case bool:
		return pyBool(x)
	case json.Number:
		return x.String()
	}
	return fmt.Sprintf("%v", v)
}

// applyFields folds --field id=value pairs into a payload, coerced per each
// field's schema.
func applyFields(meta *fieldMeta, pairs []string, payload *ordered, where string) error {
	for _, pair := range pairs {
		if !strings.Contains(pair, "=") {
			return fmt.Errorf("--field expects <fieldId>=<value>, got %s", pyRepr(pair))
		}
		parts := strings.SplitN(pair, "=", 2)
		key, raw := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
		fid, err := meta.resolve(key, where)
		if err != nil {
			return err
		}
		spec := meta.get(fid)
		v, err := coerce(spec, raw)
		if err != nil {
			return err
		}
		payload.set(fid, v)
	}
	return nil
}

// missingReport is the block reportMissing prints: every required field the
// payload does not carry, with its allowed values and how to supply one. ""
// when nothing is missing. It is text rather than a print so a planner can
// return it -- the TUI plans under the alt screen, where a print scribbles
// over the frame.
func missingReport(meta *fieldMeta, payload *ordered, what string) string {
	type row struct{ id, name string }
	var missing []row
	for _, id := range meta.order {
		spec := meta.byID[id]
		if req, _ := spec["required"].(bool); req && !payload.has(id) {
			missing = append(missing, row{id, str(spec["name"])})
		}
	}
	if len(missing) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "\ncannot %s - required field(s) missing:\n\n", what)
	for _, r := range missing {
		av := list_(meta.byID[r.id]["allowedValues"])
		names := make([]string, 0, 6)
		for i, rawv := range av {
			if i >= 6 {
				break
			}
			v, _ := rawv.(map[string]any)
			names = append(names, firstOf(v, "value", "name", "key"))
		}
		extra := ""
		if len(names) > 0 {
			extra = "   allowed: " + strings.Join(names, ", ")
		}
		fmt.Fprintf(&b, "  %-24s %s%s\n", r.id, r.name, extra)
	}
	fmt.Fprintf(&b, "\n  supply each with:  --field %s=<value>\n", missing[0].id)
	return b.String()
}

// reportMissing names every required field the payload does not carry, then
// refuses. It prints to stdout and returns the error the caller dies with, so
// the block and the one-line reason land the way Python's print-then-die does.
func reportMissing(env *Env, meta *fieldMeta, payload *ordered, what string) error {
	r := missingReport(meta, payload, what)
	if r == "" {
		return nil
	}
	fmt.Fprint(env.Stdout, r)
	return fmt.Errorf("nothing was changed.")
}

// ---------- screens ----------

// resolveType matches an issue type name case-insensitively, failing with the
// real ones listed.
func (e *Env) resolveType(ctx context.Context, project, name string) (map[string]any, error) {
	types, err := e.issueTypes(ctx, project)
	if err != nil {
		return nil, err
	}
	for _, raw := range types {
		t, _ := raw.(map[string]any)
		if strings.EqualFold(str(t["name"]), name) {
			return t, nil
		}
	}
	names := make([]string, 0, len(types))
	for _, raw := range types {
		t, _ := raw.(map[string]any)
		names = append(names, str(t["name"]))
	}
	sort.Strings(names)
	return nil, fmt.Errorf("no issue type %s in %s. Available: %s",
		pyRepr(name), project, strings.Join(names, ", "))
}

// subtaskTypeNames is the list the --parent refusal prints, in the server's own
// order.
func (e *Env) subtaskTypeNames(ctx context.Context, project string) []string {
	types, _ := e.issueTypes(ctx, project)
	out := []string{}
	for _, raw := range types {
		t, _ := raw.(map[string]any)
		if sub, _ := t["subtask"].(bool); sub {
			out = append(out, str(t["name"]))
		}
	}
	return out
}

// typeFields is one issue type's create screen.
func (e *Env) typeFields(ctx context.Context, c *transport.Client, project, typeID string) (*fieldMeta, error) {
	var d map[string]any
	if _, _, err := c.JSONRaw(ctx,
		fmt.Sprintf("/rest/api/2/issue/createmeta/%s/issuetypes/%s", project, typeID),
		urlValues("maxResults", "200"), &d); err != nil {
		return nil, err
	}
	return fieldMetaFromValues(list_(d["values"])), nil
}

// editMeta is one issue's edit screen.
func (e *Env) editMeta(ctx context.Context, c *transport.Client, key string) (*fieldMeta, error) {
	raw, _, err := c.JSONRaw(ctx, "/rest/api/2/issue/"+key+"/editmeta", nil, nil)
	if err != nil {
		return nil, err
	}
	fields, err := rawField(raw, "fields")
	if err != nil {
		return nil, err
	}
	return fieldMetaFromFieldsObject(normaliseFieldsObject(fields))
}
