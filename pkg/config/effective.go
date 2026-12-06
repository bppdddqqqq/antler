package config

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// Effective is the merged configuration as `antler config` prints it: built-in
// defaults from the profile, shallow-merged with the user file, in the order
// the built-in declares. Go sorts map keys and Python does not, so the order is
// carried explicitly -- `antler config` output is diffed byte for byte.
//
// Rail 6: read this through the accessors below rather than reaching into the
// map, so a rename is one edit rather than a search.
type Effective struct {
	order []string
	raw   map[string]json.RawMessage
}

func newEffective() *Effective {
	return &Effective{raw: map[string]json.RawMessage{}}
}

// clone is e with an order and a map of its own. The RawMessage values are
// shared: nothing here writes into one, only replaces it.
func (e *Effective) clone() *Effective {
	n := &Effective{order: append([]string(nil), e.order...), raw: make(map[string]json.RawMessage, len(e.raw))}
	for k, v := range e.raw {
		n.raw[k] = v
	}
	return n
}

func (e *Effective) set(key string, raw json.RawMessage) {
	if _, ok := e.raw[key]; !ok {
		e.order = append(e.order, key)
	}
	e.raw[key] = raw
}

// reorderUnder puts the keys `base` declares first, in ITS order, and leaves
// everything else after them in the order it already had.
//
// The top level needs this and the sections do not, because mergeUnder builds a
// section from the base's order outwards while the top level is seeded from the
// user's file and merged into. Without it, a top-level key the built-in does
// not declare -- `defaultProject` is the one anybody sets -- keeps the position
// it had in the user's file, while the Python implementation appends it after every built-in
// key. This type's own doc comment promises "the order the built-in declares",
// and `antler config` is diffed byte for byte.
func (e *Effective) reorderUnder(base []string) {
	if len(base) == 0 {
		return
	}
	declared := map[string]bool{}
	var front []string
	for _, k := range base {
		if _, ok := e.raw[k]; ok && !declared[k] {
			declared[k] = true
			front = append(front, k)
		}
	}
	for _, k := range e.order {
		if !declared[k] {
			front = append(front, k)
		}
	}
	e.order = front
}

// mergeSection applies one top-level key from a less-specific source, keeping
// what the more-specific one already said. A section present in both is merged
// key by key, which is what Python's load_config does with dict.update.
func (e *Effective) mergeUnder(key string, base json.RawMessage) {
	existing, ok := e.raw[key]
	if !ok {
		e.set(key, base)
		return
	}
	var b, x map[string]json.RawMessage
	if json.Unmarshal(base, &b) != nil || json.Unmarshal(existing, &x) != nil {
		return // a non-object section: the more specific one wins whole
	}
	order, _, err := decodeOrderedObject(base)
	if err != nil {
		return
	}
	xorder, _, err := decodeOrderedObject(existing)
	if err != nil {
		return
	}
	merged := map[string]json.RawMessage{}
	var keys []string
	for _, k := range order {
		keys = append(keys, k)
		merged[k] = b[k]
	}
	for _, k := range xorder {
		if _, seen := merged[k]; !seen {
			keys = append(keys, k)
		}
		if under, ok := merged[k]; ok && perKeySection(key, k) {
			merged[k] = mergeObjectKeys(under, x[k])
			continue
		}
		merged[k] = x[k]
	}
	e.set(key, encodeOrdered(keys, merged))
}

// mergeOver applies one top-level key from a MORE specific source: the keys it
// declares win over what is already there, and the keys it says nothing about
// are left alone.
//
// It is mergeUnder's mirror, and it exists for the layers that name a SCOPE --
// this project, this directory. Those have to beat the bare sections seeded
// from the user's own config.json, which name no scope at all. Without it a
// global `jira.project` outranked a projects entry that declared one, so the
// remedy this repo documents for an organisation with several projects did
// nothing, and a listing under another organisation answered about a project
// that server had never heard of.
//
// The EXISTING key order is kept and new keys are appended, because `antler
// config` is diffed byte for byte and a more specific layer should change
// values rather than reshuffle the document.
func (e *Effective) mergeOver(key string, top json.RawMessage) {
	existing, ok := e.raw[key]
	if !ok {
		e.set(key, top)
		return
	}
	var t, x map[string]json.RawMessage
	if json.Unmarshal(top, &t) != nil || json.Unmarshal(existing, &x) != nil {
		e.set(key, top) // a non-object section: the more specific one wins whole
		return
	}
	torder, _, err := decodeOrderedObject(top)
	if err != nil {
		return
	}
	xorder, _, err := decodeOrderedObject(existing)
	if err != nil {
		return
	}
	merged := map[string]json.RawMessage{}
	var keys []string
	for _, k := range xorder {
		keys = append(keys, k)
		merged[k] = x[k]
	}
	for _, k := range torder {
		if _, seen := merged[k]; !seen {
			keys = append(keys, k)
		}
		if under, ok := merged[k]; ok && perKeySection(key, k) {
			merged[k] = mergeObjectKeys(under, t[k])
			continue
		}
		merged[k] = t[k]
	}
	e.set(key, encodeOrdered(keys, merged))
}

// perKeySection is whether section.key is an object whose entries merge one
// by one across layers instead of the more specific layer replacing the whole
// object. jenkins.repos is keyed by repository: a project that names one
// repository must not erase the organisation's other repositories, which the
// replace-whole rule every list setting follows would do.
func perKeySection(section, key string) bool {
	return section == "jenkins" && key == "repos"
}

// mergeObjectKeys is over's entries laid on under's, each entry replaced whole
// and under's order kept. Either side that is not an object leaves over
// standing, as a non-object section does everywhere else.
func mergeObjectKeys(under, over json.RawMessage) json.RawMessage {
	uorder, u, err := decodeOrderedObject(under)
	if err != nil {
		return over
	}
	oorder, o, err := decodeOrderedObject(over)
	if err != nil {
		return over
	}
	keys := append([]string(nil), uorder...)
	for _, k := range oorder {
		if _, seen := u[k]; !seen {
			keys = append(keys, k)
		}
		u[k] = o[k]
	}
	return encodeOrdered(keys, u)
}

// Section returns one top-level block, decoded. A nil Effective reads as empty
// rather than panicking: every accessor here is reached from a command body,
// and a nil-pointer panic is not an error message.
func (e *Effective) Section(key string) map[string]any {
	if e == nil {
		return nil
	}
	raw, ok := e.raw[key]
	if !ok {
		return nil
	}
	var m map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if dec.Decode(&m) != nil {
		return nil
	}
	return m
}

// SectionKeys is one block's keys in the order the config declares them.
//
// Section decodes into a Go map, which sorts, and the reviewers block's order
// is load-bearing: reviewers_for_tags returns logins in config order, and that
// is the order they go onto a pull request in.
func (e *Effective) SectionKeys(key string) []string {
	if e == nil {
		return nil
	}
	raw, ok := e.raw[key]
	if !ok {
		return nil
	}
	order, _, err := decodeOrderedObject(raw)
	if err != nil {
		return nil
	}
	return order
}

// String reads one string out of a section, "" when it is absent or not one.
func (e *Effective) String(section, key string) string {
	s, _ := e.Section(section)[key].(string)
	return s
}

// Strings reads a list of strings out of a section.
func (e *Effective) Strings(section, key string) []string {
	list, _ := e.Section(section)[key].([]any)
	out := make([]string, 0, len(list))
	for _, v := range list {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// JenkinsRepo is the two jobs that join one repository to its Jenkins builds:
// the multibranch project that builds branches and commits, and the one that
// builds pull requests. They are job paths below the server root.
type JenkinsRepo struct {
	Branches, PullRequests string
}

// JenkinsRepos reads jenkins.repos, keyed by the code role's repository slug.
// A repository with no entry has no CI link, which is an empty answer rather
// than an error, so a missing or malformed section reads as empty.
func (e *Effective) JenkinsRepos() map[string]JenkinsRepo {
	out := map[string]JenkinsRepo{}
	m, _ := e.Section("jenkins")["repos"].(map[string]any)
	for repo, v := range m {
		fields, _ := v.(map[string]any)
		b, _ := fields["branches"].(string)
		p, _ := fields["pullRequests"].(string)
		out[repo] = JenkinsRepo{Branches: b, PullRequests: p}
	}
	return out
}

// StringMap reads a nested string-to-string map, which is what jira.fields is.
func (e *Effective) StringMap(section, key string) map[string]string {
	m, _ := e.Section(section)[key].(map[string]any)
	out := map[string]string{}
	for k, v := range m {
		if s, ok := v.(string); ok {
			out[k] = s
		}
	}
	return out
}

// JSON renders the effective config the way Python's json.dumps(indent=2) does.
func (e *Effective) JSON() []byte {
	if e == nil {
		return []byte("{}")
	}
	keys := make([]string, len(e.order))
	copy(keys, e.order)
	return indentTop(encodeOrdered(keys, e.raw))
}

func encodeOrdered(keys []string, m map[string]json.RawMessage) json.RawMessage {
	var b bytes.Buffer
	b.WriteByte('{')
	first := true
	for _, k := range keys {
		v, ok := m[k]
		if !ok {
			continue
		}
		if !first {
			b.WriteByte(',')
		}
		first = false
		kb, _ := marshalNoEscape(k)
		b.Write(kb)
		b.WriteByte(':')
		b.Write(v)
	}
	b.WriteByte('}')
	return b.Bytes()
}

// indentTop re-indents a compact object to two spaces without reordering it,
// which json.Indent does and json.Marshal does not.
func indentTop(raw json.RawMessage) []byte {
	var out bytes.Buffer
	if err := json.Indent(&out, raw, "", "  "); err != nil {
		return raw
	}
	return out.Bytes()
}

func marshalNoEscape(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// decodeOrderedObject reads a JSON object keeping key order, which
// encoding/json throws away when decoding into a map.
func decodeOrderedObject(raw []byte) ([]string, map[string]json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	tok, err := dec.Token()
	if err != nil {
		return nil, nil, err
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return nil, nil, fmt.Errorf("not a JSON object")
	}
	var order []string
	out := map[string]json.RawMessage{}
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return nil, nil, err
		}
		key, ok := kt.(string)
		if !ok {
			return nil, nil, fmt.Errorf("non-string key")
		}
		var val json.RawMessage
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
