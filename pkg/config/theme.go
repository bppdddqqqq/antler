package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Theme is tui.theme: the terminal browser's symbolic style names, each mapped
// to what the person wants it drawn as (#128).
//
// It is DATA, decoded here because this is where the document's shape lives,
// and nothing more. Which names exist and which colours can be drawn are
// internal/tui's questions -- the vocabulary is that package's own palette --
// so an unknown style name or an undrawable colour is refused there, when
// `antler tui` starts, the way a section naming a feature its source lacks is
// refused by planSections rather than by Load. What is refused HERE is only
// what would otherwise vanish silently at decode: a misspelt key inside an
// entry ("color" for "colour") would load as an entry that changes nothing.
type Theme map[string]ThemeStyle

// ThemeStyle is one entry. Every field is a pointer because an entry states
// only what it changes: {"colour": "1"} recolours a style and keeps its
// emphasis, and {"bold": false} is the only way to say "not bold" rather than
// "I did not mention bold". That is the scoped-layer rule the rest of config
// follows -- only the keys a layer DECLARES are overridden -- applied to one
// style instead of one section.
type ThemeStyle struct {
	// Colour is an ANSI colour number as a string, or "" for no colour at all.
	// A string rather than an int so "" can say "emphasis only", which is what
	// heading and match already are.
	Colour *string `json:"colour"`
	Bold   *bool   `json:"bold"`
	Faint  *bool   `json:"faint"`
}

// themeKeys is what one entry takes, for the refusal's own sentence.
var themeKeys = []string{"colour", "bold", "faint"}

// UnmarshalJSON refuses a key an entry does not have, naming the style it sits
// under. The entries are decoded in name order so that a theme with two bad
// entries names the same one every run -- a map would pick at random.
func (t *Theme) UnmarshalJSON(raw []byte) error {
	var entries map[string]json.RawMessage
	if err := json.Unmarshal(raw, &entries); err != nil {
		return fmt.Errorf("tui.theme: %s. It is an object keyed by style name",
			strings.TrimPrefix(err.Error(), "json: "))
	}
	if entries == nil {
		*t = nil
		return nil
	}
	names := make([]string, 0, len(entries))
	for name := range entries {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make(Theme, len(entries))
	for _, name := range names {
		var s ThemeStyle
		dec := json.NewDecoder(bytes.NewReader(entries[name]))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&s); err != nil {
			return fmt.Errorf("tui.theme %q: %s. A style takes %s",
				name, strings.TrimPrefix(err.Error(), "json: "), quotedList(themeKeys))
		}
		out[name] = s
	}
	*t = out
	return nil
}

// quotedList spells keys the way the other refusals in this package do.
func quotedList(keys []string) string {
	q := make([]string, len(keys))
	for i, k := range keys {
		q[i] = fmt.Sprintf("%q", k)
	}
	if len(q) == 1 {
		return q[0]
	}
	return strings.Join(q[:len(q)-1], ", ") + " and " + q[len(q)-1]
}
