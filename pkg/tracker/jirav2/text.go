package jirav2

import (
	"encoding/json"
	"fmt"
	"strings"
)

// fieldText renders a field value. Most custom fields hold wiki markup; a few hold a
// list, or an object with the human-readable part under one of three keys.
//
// An object's id is never part of it, even where one rides beside the name:
// a version or a component is written back by that name, and `2.0 (id
// 10100)` read back and written was refused (I3). The id is fieldIDs'.
func fieldText(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case []any:
		parts := make([]string, len(t))
		for i, x := range t {
			parts[i] = fieldText(x)
		}
		return strings.Join(parts, "\n")
	case map[string]any:
		for _, k := range []string{"value", "name", "displayName"} {
			if s := fieldText(t[k]); s != "" {
				return s
			}
		}
		raw, err := marshalNoEscape(t)
		if err != nil {
			return ""
		}
		return string(raw)
	case json.Number:
		return t.String()
	case float64:
		// Python prints an integral float as an int here.
		if t == float64(int64(t)) {
			return fmt.Sprintf("%d", int64(t))
		}
		return fmt.Sprintf("%v", t)
	case bool:
		if t {
			return "True"
		}
		return "False"
	default:
		return fmt.Sprintf("%v", t)
	}
}

// fieldIDs is the id of each object in v whose readable part is its name and
// which carries an id beside it, in the order fieldText reads their names:
// an Advanced Roadmaps Team ({"id": 1460, "name": ...}), a version or a
// component picker, a sprint. nil for any other value.
//
// A Team is written by its id -- its name is refused -- and the name alone
// left a reader with nothing to write it back with. Which fields are Teams
// is the field's schema, which no read here asks for, so every name-and-id
// object's id is said, beside the name rather than in it. An option
// ({"value": ..., "id": ...}) is written by its value and has none.
func fieldIDs(v any) []string {
	switch t := v.(type) {
	case []any:
		var out []string
		for _, x := range t {
			out = append(out, fieldIDs(x)...)
		}
		return out
	case map[string]any:
		if fieldText(t["value"]) != "" || fieldText(t["name"]) == "" {
			return nil
		}
		if id := fieldText(t["id"]); id != "" {
			return []string{id}
		}
	}
	return nil
}

func marshalNoEscape(v any) ([]byte, error) {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return []byte(strings.TrimSuffix(b.String(), "\n")), nil
}
