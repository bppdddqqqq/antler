// Package jsonorder builds a JSON object that keeps the order its fields were
// added in.
//
// Every payload this tool sends or prints is compared byte for byte against
// the Python implementation's, and Python emits a dict in insertion order while Go's encoder
// sorts a map. A struct would fix the order but not compose -- notif's rows
// differ in shape between a Jira row and a pull-request one, and gain fields as
// they are classified.
//
// It lives in its own package because both layers need it and neither should
// import the other: internal/cli builds bodies for the commands that have not
// moved onto an adapter, and pkg/forge's adapters build their own. It is
// under pkg/ because tracker.Fields carries an Object, and an exported field
// whose type a caller outside the module cannot name is not an API.
package jsonorder

import (
	"bytes"
	"encoding/json"
)

// Object is a JSON object with a remembered key order.
type Object struct {
	keys []string
	vals map[string]json.RawMessage
}

// New is an empty object.
func New() *Object { return &Object{vals: map[string]json.RawMessage{}} }

// Set adds or replaces a field, keeping a replaced field where it already sits.
func (o *Object) Set(key string, v any) *Object {
	raw, err := MarshalPlain(v)
	if err != nil {
		return o
	}
	return o.SetRaw(key, raw)
}

// SetRaw is Set for a value that is already JSON.
func (o *Object) SetRaw(key string, raw json.RawMessage) *Object {
	if _, seen := o.vals[key]; !seen {
		o.keys = append(o.keys, key)
	}
	o.vals[key] = raw
	return o
}

// Has reports whether a field was set, which is not the same as it being
// non-empty.
func (o *Object) Has(key string) bool { _, ok := o.vals[key]; return ok }

// Keys is the field order, for a caller that has to walk the object rather
// than encode it -- a confirmation summary listing what a write will change,
// for instance.
func (o *Object) Keys() []string { return append([]string(nil), o.keys...) }

// Raw is one field's JSON as it was set, and whether it was set at all.
func (o *Object) Raw(key string) (json.RawMessage, bool) {
	v, ok := o.vals[key]
	return v, ok
}

func (o *Object) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, k := range o.keys {
		if i > 0 {
			b.WriteByte(',')
		}
		kb, err := MarshalPlain(k)
		if err != nil {
			return nil, err
		}
		b.Write(kb)
		b.WriteByte(':')
		b.Write(o.vals[k])
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// MarshalPlain encodes without Go's HTML escaping, which would turn a "<" in a
// description into "<" -- a difference the dry-run line is diffed on.
func MarshalPlain(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}
