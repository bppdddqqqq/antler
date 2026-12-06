package render

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// OrderedJSON re-renders a JSON document the way Python's
// json.dumps(obj, indent=2, ensure_ascii=False) does: two-space indent, keys in
// the order they arrived, non-ASCII left as UTF-8, and <, > and & unescaped.
//
// Decoding into a Go map and re-marshalling would sort every object's keys,
// which shows up in --json output as a wholesale reordering of the server's
// response. Re-indenting the raw bytes instead would keep whatever escaping the
// server chose, which Python's decode-and-re-encode does not. So this walks the
// token stream and writes the document out again.
func OrderedJSON(raw []byte) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var out bytes.Buffer
	if err := writeValue(&out, dec, 0); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func indent(w io.Writer, depth int) {
	io.WriteString(w, strings.Repeat("  ", depth))
}

func writeValue(w *bytes.Buffer, dec *json.Decoder, depth int) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	return writeToken(w, dec, tok, depth)
}

func writeToken(w *bytes.Buffer, dec *json.Decoder, tok json.Token, depth int) error {
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			return writeObject(w, dec, depth)
		case '[':
			return writeArray(w, dec, depth)
		}
		return fmt.Errorf("unexpected delimiter %v", t)
	case string:
		b, err := scalar(t)
		if err != nil {
			return err
		}
		w.Write(b)
	case json.Number:
		w.WriteString(t.String())
	case bool:
		if t {
			w.WriteString("true")
		} else {
			w.WriteString("false")
		}
	case nil:
		w.WriteString("null")
	default:
		return fmt.Errorf("unexpected token %T", tok)
	}
	return nil
}

func writeObject(w *bytes.Buffer, dec *json.Decoder, depth int) error {
	if !dec.More() {
		if _, err := dec.Token(); err != nil { // consume '}'
			return err
		}
		w.WriteString("{}")
		return nil
	}
	w.WriteString("{\n")
	first := true
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return err
		}
		key, ok := kt.(string)
		if !ok {
			return fmt.Errorf("non-string object key")
		}
		if !first {
			w.WriteString(",\n")
		}
		first = false
		indent(w, depth+1)
		kb, err := scalar(key)
		if err != nil {
			return err
		}
		w.Write(kb)
		w.WriteString(": ")
		if err := writeValue(w, dec, depth+1); err != nil {
			return err
		}
	}
	if _, err := dec.Token(); err != nil { // consume '}'
		return err
	}
	w.WriteString("\n")
	indent(w, depth)
	w.WriteString("}")
	return nil
}

func writeArray(w *bytes.Buffer, dec *json.Decoder, depth int) error {
	if !dec.More() {
		if _, err := dec.Token(); err != nil { // consume ']'
			return err
		}
		w.WriteString("[]")
		return nil
	}
	w.WriteString("[\n")
	first := true
	for dec.More() {
		if !first {
			w.WriteString(",\n")
		}
		first = false
		indent(w, depth+1)
		if err := writeValue(w, dec, depth+1); err != nil {
			return err
		}
	}
	if _, err := dec.Token(); err != nil { // consume ']'
		return err
	}
	w.WriteString("\n")
	indent(w, depth)
	w.WriteString("]")
	return nil
}

func scalar(s string) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// EmitRaw writes a pre-parsed JSON document in Python's shape when --json was
// asked for, and reports whether it handled the output.
func EmitRaw(w io.Writer, raw []byte, asJSON bool) (bool, error) {
	if !asJSON {
		return false, nil
	}
	pretty, err := OrderedJSON(raw)
	if err != nil {
		return true, err
	}
	if _, err := w.Write(append(pretty, '\n')); err != nil {
		return true, err
	}
	return true, nil
}

// SelectArrayField narrows one array field of a JSON object to the elements at
// the given indices, leaving every other field where and as it was.
//
// It exists so `pr-diff --file X --json` can emit the one file's diff rather
// than the whole PR's. Decoding the document into a map and re-marshalling
// would sort the keys; re-indenting the raw bytes cannot drop array elements.
// So the object is walked once at the top level and rebuilt from the original
// sub-documents, which OrderedJSON then renders in Python's shape.
func SelectArrayField(raw []byte, field string, indices []int) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return nil, fmt.Errorf("SelectArrayField: not a JSON object")
	}
	var out bytes.Buffer
	out.WriteByte('{')
	first := true
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, ok := kt.(string)
		if !ok {
			return nil, fmt.Errorf("SelectArrayField: non-string object key")
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, err
		}
		if !first {
			out.WriteByte(',')
		}
		first = false
		kb, err := scalar(key)
		if err != nil {
			return nil, err
		}
		out.Write(kb)
		out.WriteByte(':')
		if key != field {
			out.Write(value)
			continue
		}
		var elems []json.RawMessage
		if err := json.Unmarshal(value, &elems); err != nil {
			return nil, err
		}
		out.WriteByte('[')
		for n, idx := range indices {
			if idx < 0 || idx >= len(elems) {
				return nil, fmt.Errorf("SelectArrayField: index %d out of range for %q", idx, field)
			}
			if n > 0 {
				out.WriteByte(',')
			}
			out.Write(elems[idx])
		}
		out.WriteByte(']')
	}
	out.WriteByte('}')
	return out.Bytes(), nil
}
