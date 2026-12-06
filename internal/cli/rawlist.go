package cli

import (
	"bytes"
	"encoding/json"
)

// rawList is a JSON array kept twice: the parsed elements, for rendering and
// filtering, and each element's original bytes, for --json.
//
// It exists because Python prints the server's key order and a decoded Go map
// sorts. Filtering or sorting a list therefore has to carry the raw form along
// rather than re-marshalling what it kept.
type rawList struct {
	Raw    []json.RawMessage
	Parsed []any
}

func decodeRawList(raw json.RawMessage) (rawList, error) {
	var out rawList
	if len(bytes.TrimSpace(raw)) == 0 {
		return out, nil
	}
	if err := json.Unmarshal(raw, &out.Raw); err != nil {
		return out, err
	}
	out.Parsed = make([]any, len(out.Raw))
	for i, item := range out.Raw {
		dec := json.NewDecoder(bytes.NewReader(item))
		dec.UseNumber()
		if err := dec.Decode(&out.Parsed[i]); err != nil {
			return out, err
		}
	}
	return out, nil
}

// field pulls one array out of a JSON object without decoding the rest.
func rawField(doc []byte, name string) (json.RawMessage, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(doc, &m); err != nil {
		return nil, err
	}
	v, ok := m[name]
	if !ok {
		return json.RawMessage("[]"), nil
	}
	return v, nil
}

func (l rawList) Len() int { return len(l.Parsed) }

// keep returns the sublist at the given indices, both halves in step.
func (l rawList) keep(idx []int) rawList {
	out := rawList{}
	for _, i := range idx {
		out.Raw = append(out.Raw, l.Raw[i])
		out.Parsed = append(out.Parsed, l.Parsed[i])
	}
	return out
}

func (l rawList) concat(other rawList) rawList {
	return rawList{
		Raw:    append(append([]json.RawMessage{}, l.Raw...), other.Raw...),
		Parsed: append(append([]any{}, l.Parsed...), other.Parsed...),
	}
}

// marshal renders the list with every element's bytes untouched.
func (l rawList) marshal() []byte {
	var b bytes.Buffer
	b.WriteByte('[')
	for i, item := range l.Raw {
		if i > 0 {
			b.WriteByte(',')
		}
		b.Write(item)
	}
	b.WriteByte(']')
	return b.Bytes()
}

func (l rawList) at(i int) map[string]any {
	m, _ := l.Parsed[i].(map[string]any)
	return m
}
