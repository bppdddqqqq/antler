package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
)

// ProjectTUI is a project's board: which sections antler tui draws, and how
// often it refetches them, where this project resolves. It carries nothing
// about how a terminal looks -- theme and mouse are the person's, in their own
// config.json "tui" block -- because that is a fact about them, not a project.
//
// RefetchMinutes is a pointer because absent and 0 are different answers in a
// layer: absent falls through to the next, 0 turns a global timer off here.
type ProjectTUI struct {
	Sections       []Section `json:"sections"`
	RefetchMinutes *int      `json:"refetchMinutes"`
	// Hide lists tab titles to leave off the board. nil is not stated, and
	// falls through to the next layer; [] is stated: hide nothing here, which
	// stops a lower layer's list.
	Hide []string `json:"hide"`
	// sectionsRaw is sections as written, for antler config to show the board
	// in force as somebody wrote it rather than with every field the
	// descriptor has; nil for a block built in code.
	sectionsRaw json.RawMessage
}

// UnmarshalJSON refuses a key the block does not have, saying which two it
// takes and where the personal ones belong. Every refusal begins "tui: ", so
// a caller setting the block aside reads "... because tui: ..." once.
//
// A value of the wrong JSON type is refused in the same words, before the
// decoder sees it: encoding/json's own sentence names the Go value it failed
// to fill ("config.block", "[]config.Section"), which is nothing in the
// person's file -- and a section that is not an object would arrive from
// inside the section's own decoder looking exactly like a "sections" that is
// not a list.
func (t *ProjectTUI) UnmarshalJSON(raw []byte) error {
	if err := projectTUIShape(raw); err != nil {
		return err
	}
	type block ProjectTUI
	var p block
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		var loose block
		if json.Unmarshal(raw, &loose) != nil {
			return err
		}
		return fmt.Errorf("tui: %s. A project's tui takes %q, %q and %q; %q and %q are personal, and stay in your own config.json %q block",
			strings.TrimPrefix(err.Error(), "json: "), "sections", "refetchMinutes", "hide", "theme", "mouse", "tui")
	}
	*t = ProjectTUI(p)
	if t.Sections != nil {
		var asWritten struct {
			Sections json.RawMessage `json:"sections"`
		}
		if json.Unmarshal(raw, &asWritten) == nil {
			t.sectionsRaw = asWritten.Sections
		}
	}
	return nil
}

// tuiKeyKind is one key of a tui block and the JSON kind it takes.
//
// items is what each entry of an array must be: "an object" for sections, "a
// string" for hide.
type tuiKeyKind struct{ key, kind, items string }

// projectTUIKeys and globalTUIKeys are each block's typed keys, in the order
// a refusal checks them; projectTUITakes and globalTUITakes complete it.
var (
	projectTUIKeys = []tuiKeyKind{{"sections", "an array", "an object"}, {"refetchMinutes", "a number", ""}, {"hide", "an array", "a string"}}
	globalTUIKeys  = []tuiKeyKind{{"sections", "an array", "an object"}, {"theme", "an object", ""}, {"refetchMinutes", "a number", ""}, {"hide", "an array", "a string"}, {"mouse", "a boolean", ""}}
)

const (
	projectTUITakes = `a project's tui is an object taking "sections" (a list of sections), "refetchMinutes" (a number) and "hide" (a list of tab titles)`
	globalTUITakes  = `your tui is an object taking "sections" (a list of sections), "theme" (an object), "refetchMinutes" (a number), "hide" (a list of tab titles) and "mouse" (true or false)`
)

// projectTUIShape is why a project's tui block is not the shape it takes, or nil.
func projectTUIShape(raw []byte) error { return tuiBlockShape(raw, projectTUITakes, projectTUIKeys) }

// tuiBlockShape is why a tui block -- a project's or the person's own -- is
// not the shape it takes, in a sentence naming the key, or nil. null anywhere
// is left to the decoder, which reads it as absent. One helper for both
// blocks, so the two cannot come to refuse one mistake in two voices, and
// neither lets encoding/json's sentence, which names the Go value it failed
// to fill, reach a person.
func tuiBlockShape(raw []byte, takes string, keys []tuiKeyKind) error {
	if k := jsonKind(raw); k != "an object" && k != "null" {
		return fmt.Errorf("tui: it is %s; %s", k, takes)
	}
	var got map[string]json.RawMessage
	if json.Unmarshal(raw, &got) != nil {
		return nil // malformed JSON: the decoder's own sentence says where
	}
	for _, want := range keys {
		v, ok := got[want.key]
		if !ok {
			continue
		}
		switch k := jsonKind(v); {
		case k == "null":
		case k != want.kind:
			return fmt.Errorf("tui: %q is %s; %s", want.key, k, takes)
		case k == "an array":
			var items []json.RawMessage
			if json.Unmarshal(v, &items) == nil {
				for i, item := range items {
					ik := jsonKind(item)
					if want.items == "a string" {
						if ik != "a string" {
							return fmt.Errorf("tui: %q holds %s at position %d; each entry is a tab's title", want.key, ik, i+1)
						}
						var title string
						if json.Unmarshal(item, &title) == nil && strings.TrimSpace(title) == "" {
							return fmt.Errorf("tui: %q holds an empty title at position %d; each entry is a tab's title", want.key, i+1)
						}
						continue
					}
					if ik != "an object" {
						return fmt.Errorf("tui: %q holds %s at position %d; each section is an object", want.key, ik, i+1)
					}
				}
			}
		case k == "a number":
			var n int
			if json.Unmarshal(v, &n) != nil {
				return fmt.Errorf("tui: %q is %s; it takes a whole number of minutes", want.key, bytes.TrimSpace(v))
			}
		}
	}
	return nil
}

// jsonKind names the JSON type of a value as a message says it: "an
// object", "an array", "a string", "a number", "a boolean" or "null".
func jsonKind(raw []byte) string {
	v := bytes.TrimSpace(raw)
	if len(v) == 0 {
		return "nothing"
	}
	switch v[0] {
	case '{':
		return "an object"
	case '[':
		return "an array"
	case '"':
		return "a string"
	case 't', 'f':
		return "a boolean"
	case 'n':
		return "null"
	}
	return "a number"
}

// sectionRoleBlocks are the keys of Section whose value is a role's own
// block, the one level stripUnreadSectionKeys descends into.
var sectionRoleBlocks = map[string]bool{"issues": true, "code": true, "wiki": true}

// sectionKeyPaths is every dotted key a section may carry -- "title",
// "issues", "issues.project" -- read off Section's and its role blocks' json
// tags, so a field added to the descriptor is a key this build reads without
// a second list to keep in step.
func sectionKeyPaths() map[string]bool {
	out := map[string]bool{}
	var walk func(t reflect.Type, prefix string)
	walk = func(t reflect.Type, prefix string) {
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if !f.IsExported() {
				continue
			}
			name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			if name == "-" || name == "" {
				continue
			}
			out[prefix+name] = true
			if prefix == "" && f.Type.Kind() == reflect.Struct {
				walk(f.Type, name+".")
			}
		}
	}
	walk(reflect.TypeOf(Section{}), "")
	return out
}

// stripUnreadSectionKeys is the tui object of a project config of a newer
// minor with every key a section carries that this build does not read
// removed, and per section index the removed section-relative paths, sorted.
//
// It exists because dropping such a key silently and drawing the section
// would show a broader list under a title claiming a filter -- the silently
// wrong list planSections refuses -- so the caller remembers what was removed
// on the section, and Section.Validate refuses it by title when antler tui
// starts. Every other command never draws a section, so the file still loads.
//
// A value that is not the shape expected is left alone: the typed decode
// refuses it with its own words.
func stripUnreadSectionKeys(tuiRaw json.RawMessage) (json.RawMessage, map[int][]string, error) {
	var block map[string]json.RawMessage
	if err := json.Unmarshal(tuiRaw, &block); err != nil || block == nil {
		return tuiRaw, nil, err
	}
	var sections []json.RawMessage
	if json.Unmarshal(block["sections"], &sections) != nil || sections == nil {
		return tuiRaw, nil, nil
	}
	known := sectionKeyPaths()
	stripped := map[int][]string{}
	for i, raw := range sections {
		var sec map[string]json.RawMessage
		if json.Unmarshal(raw, &sec) != nil || sec == nil {
			continue
		}
		var removed []string
		for k, v := range sec {
			name, ok := knownFold(known, "", k)
			if !ok {
				removed = append(removed, k)
				delete(sec, k)
				continue
			}
			if !sectionRoleBlocks[name] {
				continue
			}
			var inner map[string]json.RawMessage
			if json.Unmarshal(v, &inner) != nil || inner == nil {
				continue
			}
			changed := false
			for ik := range inner {
				if _, ok := knownFold(known, name+".", ik); !ok {
					removed = append(removed, k+"."+ik)
					delete(inner, ik)
					changed = true
				}
			}
			if changed {
				b, err := json.Marshal(inner)
				if err != nil {
					return nil, nil, err
				}
				sec[k] = b
			}
		}
		if len(removed) == 0 {
			continue
		}
		sort.Strings(removed)
		stripped[i] = removed
		b, err := json.Marshal(sec)
		if err != nil {
			return nil, nil, err
		}
		sections[i] = b
	}
	if len(stripped) == 0 {
		return tuiRaw, nil, nil
	}
	b, err := json.Marshal(sections)
	if err != nil {
		return nil, nil, err
	}
	block["sections"] = b
	out, err := json.Marshal(block)
	if err != nil {
		return nil, nil, err
	}
	return out, stripped, nil
}

// knownFold answers the known path prefix+k names, matched the way
// encoding/json matches a key to a field: exactly, else case-insensitively.
// A case variant is therefore read by the strict decoder, as it is at a known
// minor, rather than stripped as unread and refused with advice to update
// antler that no update would make true.
func knownFold(known map[string]bool, prefix, k string) (string, bool) {
	if known[prefix+k] {
		return k, true
	}
	for p := range known {
		if name, ok := strings.CutPrefix(p, prefix); ok && !strings.Contains(name, ".") && strings.EqualFold(name, k) {
			return name, true
		}
	}
	return "", false
}
