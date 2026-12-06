package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// Editing config.json by key, for antler config set, get and unset.
//
// The file is the person's own, so an edit keeps every key it does not touch
// where they put it: the document is decoded with its order intact
// (decodeOrderedObject), changed along one path, and written back in that
// order (encodeOrdered). A map round trip through encoding/json would sort
// every key in the file, which is a rewrite nobody asked for. These functions
// only move JSON; whether the result is a config antler can load is Parse's
// question, asked by the caller.

// SplitKey splits a dotted key path on ".", every segment non-empty:
// "tui.refetchMinutes", "projects.example.roots".
func SplitKey(key string) ([]string, error) {
	if key == "" {
		return nil, fmt.Errorf("a config key cannot be empty; it is dotted names, such as tui.refetchMinutes")
	}
	path := strings.Split(key, ".")
	for _, seg := range path {
		if seg == "" {
			return nil, fmt.Errorf("config key %q has an empty segment; it is dotted names, such as tui.refetchMinutes", key)
		}
	}
	return path, nil
}

// GetKey returns the value at path in a config document, as written. found is
// false when a key on the path is absent, or raw is empty (no file yet).
func GetKey(raw []byte, path []string) (json.RawMessage, bool, error) {
	if isBlank(raw) {
		return nil, false, nil
	}
	if !json.Valid(raw) {
		return nil, false, fmt.Errorf("the config file is not valid JSON")
	}
	cur := json.RawMessage(raw)
	for i, seg := range path {
		_, m, err := objectAt(cur, path[:i], "get")
		if err != nil {
			return nil, false, err
		}
		v, ok := m[seg]
		if !ok {
			return nil, false, nil
		}
		cur = v
	}
	return cur, true, nil
}

// SetKey returns the document with path set to value, creating intermediate
// objects, keeping every other key in its order, indented two spaces with a
// trailing newline. raw may be empty (no file yet).
func SetKey(raw []byte, path []string, value json.RawMessage) ([]byte, error) {
	if len(path) == 0 {
		return nil, fmt.Errorf("no key to set")
	}
	if !json.Valid(value) {
		return nil, fmt.Errorf("the value to set is not valid JSON")
	}
	if !isBlank(raw) && !json.Valid(raw) {
		return nil, fmt.Errorf("the config file is not valid JSON")
	}
	out, err := setIn(raw, nil, path, value)
	if err != nil {
		return nil, err
	}
	return document(out)
}

func setIn(raw json.RawMessage, above, path []string, value json.RawMessage) (json.RawMessage, error) {
	var keys []string
	m := map[string]json.RawMessage{}
	if !isBlank(raw) {
		var err error
		if keys, m, err = objectAt(raw, above, "set"); err != nil {
			return nil, err
		}
	}
	k := path[0]
	if _, ok := m[k]; !ok {
		keys = append(keys, k)
	}
	if len(path) == 1 {
		m[k] = value
	} else {
		child, err := setIn(m[k], append(append([]string(nil), above...), k), path[1:], value)
		if err != nil {
			return nil, err
		}
		m[k] = child
	}
	return encodeOrdered(keys, m), nil
}

// UnsetKey removes path; removed is false when it was not there, and out is
// then raw unchanged. An object left empty by the removal is kept (it is what
// the person wrote).
func UnsetKey(raw []byte, path []string) (out []byte, removed bool, err error) {
	if len(path) == 0 {
		return nil, false, fmt.Errorf("no key to unset")
	}
	if isBlank(raw) {
		return raw, false, nil
	}
	if !json.Valid(raw) {
		return nil, false, fmt.Errorf("the config file is not valid JSON")
	}
	next, removed, err := unsetIn(raw, nil, path)
	if err != nil || !removed {
		return raw, false, err
	}
	out, err = document(next)
	return out, err == nil, err
}

func unsetIn(raw json.RawMessage, above, path []string) (json.RawMessage, bool, error) {
	keys, m, err := objectAt(raw, above, "unset")
	if err != nil {
		return nil, false, err
	}
	k := path[0]
	v, ok := m[k]
	if !ok {
		return raw, false, nil
	}
	if len(path) == 1 {
		delete(m, k)
	} else {
		child, removed, err := unsetIn(v, append(append([]string(nil), above...), k), path[1:])
		if err != nil || !removed {
			return raw, false, err
		}
		m[k] = child
	}
	return encodeOrdered(keys, m), true, nil
}

// objectAt decodes raw, the value at path above, as an ordered object, and
// refuses anything else by naming what it is: setting tui.sections.0 is
// setting an element of a list, which a key path cannot address, so the
// refusal says to write the whole value.
func objectAt(raw json.RawMessage, above []string, verb string) ([]string, map[string]json.RawMessage, error) {
	if kind := kindOf(raw); kind != "" {
		if len(above) == 0 {
			return nil, nil, fmt.Errorf("the config file is %s, not a JSON object", kind)
		}
		key := strings.Join(above, ".")
		if verb == "get" {
			return nil, nil, fmt.Errorf("%s is %s, not an object; read the whole value instead: antler config get %s",
				key, kind, key)
		}
		return nil, nil, fmt.Errorf("%s is %s, not an object; set the whole value instead: antler config set %s '<json>'",
			key, kind, key)
	}
	return decodeOrderedObject(raw)
}

// kindOf names a JSON value that is not an object the way a person would, and
// answers "" for an object.
func kindOf(raw json.RawMessage) string {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 {
		return "empty"
	}
	switch t[0] {
	case '{':
		return ""
	case '[':
		return "a list"
	case '"':
		return "a string"
	case 't', 'f':
		return "true/false"
	case 'n':
		return "null"
	default:
		return "a number"
	}
}

// document indents a compact object two spaces, with the trailing newline a
// file ends in. json.Indent drops the whitespace between tokens before laying
// them out again, so a value kept as written is re-indented with the rest.
func document(obj json.RawMessage) ([]byte, error) {
	var out bytes.Buffer
	if err := json.Indent(&out, obj, "", "  "); err != nil {
		return nil, err
	}
	out.WriteByte('\n')
	if !json.Valid(out.Bytes()) {
		return nil, fmt.Errorf("editing the config produced invalid JSON")
	}
	return out.Bytes(), nil
}

// ValueOf reads a command-line value: JSON when it is valid JSON, else the
// text as a JSON string. So 15 is a number and acme a string, and a string
// that reads as JSON -- "123", "true" -- is written with its quotes.
func ValueOf(arg string) json.RawMessage {
	if json.Valid([]byte(arg)) {
		var b bytes.Buffer
		if json.Compact(&b, []byte(arg)) == nil {
			return b.Bytes()
		}
	}
	s, _ := marshalNoEscape(arg)
	return s
}

func isBlank(raw []byte) bool { return len(bytes.TrimSpace(raw)) == 0 }
