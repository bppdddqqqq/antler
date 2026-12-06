package jirav2

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestFieldTextRendersTheShapesJiraReturns(t *testing.T) {
	for _, c := range []struct {
		in   any
		want string
	}{
		{nil, ""},
		{"plain", "plain"},
		{[]any{"a", "b"}, "a\nb"},
		{map[string]any{"value": "V", "name": "N"}, "V"},
		{map[string]any{"name": "N"}, "N"},
		{map[string]any{"displayName": "D"}, "D"},
		{map[string]any{"other": "x"}, `{"other":"x"}`},
		// An object with an id beside its name reads as its name, as it did
		// before an id was shown with it (I3): a version or a component is
		// written back by that name, and `2.0 (id 10100)` was refused. Its id
		// is fieldIDs', which --json carries beside the name.
		{map[string]any{"id": json.Number("1460"), "name": "Team A"}, "Team A"},
		{map[string]any{"id": float64(1460), "name": "Team A"}, "Team A"},
		{map[string]any{"id": "10100", "name": "2.0"}, "2.0"},
		{[]any{map[string]any{"id": "1", "name": "One"}, map[string]any{"id": "2", "name": "Two"}}, "One\nTwo"},
		{map[string]any{"value": "High", "id": "10001"}, "High"},
	} {
		if got := fieldText(c.in); got != c.want {
			t.Errorf("fieldText(%#v) = %q, want %q", c.in, got, c.want)
		}
	}
}

// The ids --json carries beside a name: one per name-and-id object, in the
// order fieldText names them, whichever way the number was decoded. An
// option is written by its value and a user by its name, so neither has one.
func TestFieldIDsAreTheIdsBesideANamesValue(t *testing.T) {
	for _, c := range []struct {
		in   any
		want []string
	}{
		{map[string]any{"id": json.Number("1460"), "name": "Team A"}, []string{"1460"}},
		{map[string]any{"id": float64(1460), "name": "Team A"}, []string{"1460"}},
		{map[string]any{"id": "10100", "name": "2.0"}, []string{"10100"}},
		{[]any{map[string]any{"id": "1", "name": "One"}, map[string]any{"id": "2", "name": "Two"}}, []string{"1", "2"}},
		{map[string]any{"value": "High", "id": "10001"}, nil},
		{map[string]any{"name": "N"}, nil},
		{map[string]any{"displayName": "D", "id": "7"}, nil},
		{"plain", nil},
		{nil, nil},
	} {
		if got := fieldIDs(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("fieldIDs(%#v) = %q, want %q", c.in, got, c.want)
		}
	}
}
