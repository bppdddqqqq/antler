package jirav2

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// Me asks Data Center who the PAT belongs to. Data Center identifies an
// account by its login (the "name" field), never by a display name or an
// email -- both of those can be blank or duplicated across accounts.
func (a *Adapter) Me(ctx context.Context) (tracker.User, error) {
	if a.me != nil {
		return *a.me, nil
	}
	var d struct {
		Name string `json:"name"`
		Key  string `json:"key"`
		// AccountID is Cloud's identity and is absent on Data Center.
		// /rest/api/2 is served by BOTH -- measured in P0 -- and the
		// difference between them is exactly this field: Cloud removed
		// usernames from every API version, so `name` is absent there.
		AccountID   string `json:"accountId"`
		DisplayName string `json:"displayName"`
		Email       string `json:"emailAddress"`
	}
	if err := a.c.JSON(ctx, "/rest/api/2/myself", nil, &d); err != nil {
		return tracker.User{}, err
	}
	// Rail: a response that identifies NOBODY is not a pass -- printing OK
	// beside a blank is how a dead VPN once read as a working setup.
	//
	// What changed is which field counts, not the rail. It used to test
	// `name` alone, which meant a perfectly good Cloud token reported as an
	// unreachable host: measured live on 2026-09-21, `antler whoami` against a
	// Cloud site said "the server did not identify the owner of this PAT.
	// Is the VPN up?" while the request had in fact returned 200. The rail
	// is "identifies nobody"; the login is one of two ways to be identified.
	id := userID(d.Name, d.AccountID, d.Key)
	if id == "" {
		return tracker.User{}, fmt.Errorf("the server did not identify the owner of this PAT. %s", a.c.NetworkHint())
	}
	u := tracker.User{ID: id, DisplayName: d.DisplayName, Email: d.Email}
	a.me = &u
	return u, nil
}

// jiraFieldEntry is one row of GET /rest/api/2/field: an id and the display
// name an admin configured it under.
type jiraFieldEntry struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// FieldMap lists every field this Data Center deployment knows about,
// lowercased display name to id. Custom fields resolve by name, never by a
// hardcoded id -- a given custom field is a different number on every
// deployment -- and this is the request that resolution goes through.
//
// This is the uncached primitive: disk-caching the result, keyed per source so
// a second Jira deployment cannot answer out of this one's map, is
// internal/jira.Fields' job (its CacheKey), not this adapter's.
func (a *Adapter) FieldMap(ctx context.Context) (map[string]string, error) {
	var fields []jiraFieldEntry
	if err := a.c.JSON(ctx, "/rest/api/2/field", nil, &fields); err != nil {
		return nil, err
	}
	m := make(map[string]string, len(fields))
	for _, f := range fields {
		if f.ID == "" {
			continue
		}
		m[strings.ToLower(strings.TrimSpace(f.Name))] = f.ID
	}
	return m, nil
}

// wireFieldSchema is one entry of a createmeta issuetype's "values" array,
// and one entry of a transition's "fields" object.
// allowedValues is kept raw: its entries carry no fixed shape (a "value", a
// "name", or a "key" identifies the option depending on the field kind), so
// picking the one label out of each is toAllowedValue's job, not a
// struct tag's.
type wireFieldSchema struct {
	FieldID  string `json:"fieldId"`
	Name     string `json:"name"`
	Required bool   `json:"required"`
	Schema   struct {
		Type  string `json:"type"`
		Items string `json:"items"`
	} `json:"schema"`
	HasDefaultValue bool             `json:"hasDefaultValue"`
	Operations      []string         `json:"operations"`
	AllowedValues   []map[string]any `json:"allowedValues"`
}

// toAllowedValue reads one allowedValues entry into the model: the label a
// person or an agent can act on, and WHICH of the three keys carried it --
// the same firstOf(value, name, key) reduction the Python implementation makes for its own
// screen, except that the key is kept rather than thrown away, because
// {"name": x} and {"value": x} are not interchangeable in a write and
// nothing else on the model says which one this field wants.
//
// A value that is not a string still renders (a numeric option id, say);
// the Python implementation formats the same entry with str(), and narrowing this to
// strings would print "None" where a number belongs. An entry naming none of
// the three renders as the literal "None", not an empty string, because that
// is what a value screen has always meant when it could name nothing.
func toAllowedValue(v map[string]any) tracker.AllowedValue {
	av := tracker.AllowedValue{Label: "None"}
	if s := wireScalar(v["id"]); s != "" {
		av.ID = s
	}
	for _, k := range []string{"value", "name", "key"} {
		if s := wireScalar(v[k]); s != "" {
			av.Label, av.Key = s, k
			break
		}
	}
	return av
}

// wireScalar renders a JSON scalar the way Python's str() would, and reports
// "" for absent, null and the empty string alike -- the three cases
// the Python implementation's own `x.get("value") or ...` chain skips over.
func wireScalar(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	default:
		return fmt.Sprintf("%v", t)
	}
}

// toFieldSchema converts one decoded entry. Type prefers schema.items over
// schema.type -- an array field's own type is always "array", so the item
// kind (e.g. "string", "component") is the one worth carrying, and Array is
// what records that the field was a list in the first place.
func (w wireFieldSchema) toFieldSchema() tracker.FieldSchema {
	kind := w.Schema.Items
	if kind == "" {
		kind = w.Schema.Type
	}
	fs := tracker.FieldSchema{
		ID:              w.FieldID,
		Name:            w.Name,
		Required:        w.Required,
		Type:            kind,
		Array:           w.Schema.Items != "",
		HasDefaultValue: w.HasDefaultValue,
		Operations:      w.Operations,
	}
	if len(w.AllowedValues) > 0 {
		fs.AllowedValues = make([]tracker.AllowedValue, len(w.AllowedValues))
		for i, v := range w.AllowedValues {
			fs.AllowedValues[i] = toAllowedValue(v)
		}
	}
	return fs
}

// CreateMeta is what an issue type requires before it can be created,
// resolved from /rest/api/2/issue/createmeta/{project}/issuetypes/{issueType}.
//
// issueType is the type's id, not its name: resolving a name to an id is the
// OTHER createmeta request -- listing a project's issue types with no type
// segment -- and that one stays raw in internal/cli (env.issueTypes),
// because `issue create`'s write path resolves the very same name against
// the very same list, and this method has no business duplicating that
// lookup for one caller and not the other.
func (a *Adapter) CreateMeta(ctx context.Context, project, issueType string) ([]tracker.FieldSchema, error) {
	// Data Center answers under "values", Cloud under "fields".
	var d struct {
		Values []wireFieldSchema `json:"values"`
		Fields []wireFieldSchema `json:"fields"`
	}
	raw, _, err := a.c.JSONRaw(ctx,
		fmt.Sprintf("/rest/api/2/issue/createmeta/%s/issuetypes/%s", project, issueType),
		url.Values{"maxResults": {"200"}}, &d)
	if err != nil {
		return nil, err
	}
	key, list := "values", d.Values
	if d.Fields != nil {
		key, list = "fields", d.Fields
	}
	a.lastRaw = innerDocument(raw, key)
	out := make([]tracker.FieldSchema, len(list))
	for i, v := range list {
		out[i] = v.toFieldSchema()
	}
	return out, nil
}

// wireTransition is one entry of a GET .../transitions response's
// "transitions" array. Fields is kept raw rather than decoded into a map:
// transitionFields needs the object's own key order, which a Go
// map would scramble -- the same reason jira_fieldmeta.go's fieldMeta exists
// on the write side of this same command.
type wireTransition struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	To   struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"to"`
	Fields json.RawMessage `json:"fields"`
}

// transitionFields walks a transition's own "fields" object and returns one
// FieldSchema per entry, in the object's own key order -- the order the
// no-target listing's "requires:" hint prints them in. Decoding into a
// map[string]wireFieldSchema would answer the same set in a random order,
// which is exactly the defect docs/go-port-handover.md section 3 names as
// this port's recurring failure.
//
// The entry's key is the field id. A transition screen's entries carry no
// "fieldId" of their own the way a createmeta screen's do, which is why
// the Python implementation's own write path splices one in (dict(spec, fieldId=fid)).
func transitionFields(raw json.RawMessage) ([]tracker.FieldSchema, error) {
	if len(bytes.TrimSpace(raw)) == 0 || string(raw) == "null" {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return nil, fmt.Errorf("transition fields: not a JSON object")
	}
	var out []tracker.FieldSchema
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, _ := kt.(string)
		var spec wireFieldSchema
		if err := dec.Decode(&spec); err != nil {
			return nil, err
		}
		fs := spec.toFieldSchema()
		fs.ID = key
		out = append(out, fs)
	}
	return out, nil
}

// Transitions lists the workflow moves an issue can currently make, from
// GET /rest/api/2/issue/{key}/transitions?expand=transitions.fields -- the
// expand is not optional: without it the response carries no "fields"
// object at all, and Requires would be silently empty on every transition
// rather than merely on the ones that truly need nothing.
//
// This is the read half only. `antler issue transition <KEY> <TARGET>` still
// re-fetches the same endpoint itself for the write: applying --field and
// --resolution needs each field's full schema and allowedValues, which this
// model deliberately does not carry (see FieldSchema's own scope, and
// CreateMeta's doc comment for the identical split on the create side).
func (a *Adapter) Transitions(ctx context.Context, key string) ([]tracker.Transition, error) {
	var d struct {
		Transitions []wireTransition `json:"transitions"`
	}
	raw, _, err := a.c.JSONRaw(ctx, "/rest/api/2/issue/"+key+"/transitions",
		url.Values{"expand": {"transitions.fields"}}, &d)
	if err != nil {
		return nil, err
	}
	a.lastRaw = innerDocument(raw, "transitions")
	out := make([]tracker.Transition, len(d.Transitions))
	for i, t := range d.Transitions {
		screen, err := transitionFields(t.Fields)
		if err != nil {
			return nil, err
		}
		out[i] = tracker.Transition{ID: t.ID, Name: t.Name, ToName: t.To.Name, ToID: t.To.ID, Fields: screen}
	}
	return out, nil
}

// wireLinkType is one entry of a GET /rest/api/2/issueLinkType response's
// "issueLinkTypes" array.
type wireLinkType struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Inward  string `json:"inward"`
	Outward string `json:"outward"`
}

// LinkTypes lists the ways two issues may be related. Every field the
// listing prints -- name, and the outward/inward pair that reads as the
// sentence a link creates -- is already on tracker.LinkType, so this is a
// plain decode with no reduction to make.
func (a *Adapter) LinkTypes(ctx context.Context) ([]tracker.LinkType, error) {
	var d struct {
		IssueLinkTypes []wireLinkType `json:"issueLinkTypes"`
	}
	raw, _, err := a.c.JSONRaw(ctx, "/rest/api/2/issueLinkType", nil, &d)
	if err != nil {
		return nil, err
	}
	a.lastRaw = innerDocument(raw, "issueLinkTypes")
	out := make([]tracker.LinkType, len(d.IssueLinkTypes))
	for i, t := range d.IssueLinkTypes {
		out[i] = tracker.LinkType{ID: t.ID, Name: t.Name, Inward: t.Inward, Outward: t.Outward}
	}
	return out, nil
}

var (
	_ tracker.IssueTypeLister = (*Adapter)(nil)
	_ tracker.AssigneeFinder  = (*Adapter)(nil)
)

// IssueTypes are the types project takes, in the server's order.
func (a *Adapter) IssueTypes(ctx context.Context, project string) ([]tracker.IssueType, error) {
	type wire struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Subtask bool   `json:"subtask"`
	}
	// Data Center answers under "values", Cloud under "issueTypes".
	var d struct {
		Values     []wire `json:"values"`
		IssueTypes []wire `json:"issueTypes"`
	}
	if _, _, err := a.c.JSONRaw(ctx, fmt.Sprintf("/rest/api/2/issue/createmeta/%s/issuetypes", project),
		url.Values{"maxResults": {"200"}}, &d); err != nil {
		return nil, err
	}
	list := append(d.Values, d.IssueTypes...)
	out := make([]tracker.IssueType, len(list))
	for i, v := range list {
		out[i] = tracker.IssueType{ID: v.ID, Name: v.Name, Subtask: v.Subtask}
	}
	return out, nil
}

// Assignable asks Jira who may be given an issue. The parameters are the ones
// it documents for each deployment; no live server has answered this yet.
func (a *Adapter) Assignable(ctx context.Context, key, text string, limit int) ([]tracker.User, error) {
	search := "username"
	if a.isCloud() {
		search = "query"
	}
	var d []struct {
		Name        string `json:"name"`
		AccountID   string `json:"accountId"`
		DisplayName string `json:"displayName"`
	}
	if _, _, err := a.c.JSONRaw(ctx, "/rest/api/2/user/assignable/search",
		url.Values{"issueKey": {key}, search: {text}, "maxResults": {fmt.Sprint(limit)}}, &d); err != nil {
		return nil, err
	}
	out := make([]tracker.User, len(d))
	for i, u := range d {
		id := u.Name
		if a.isCloud() {
			id = u.AccountID
		}
		out[i] = tracker.User{ID: id, DisplayName: u.DisplayName}
	}
	return out, nil
}
