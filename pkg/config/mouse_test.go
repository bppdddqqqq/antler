package config

import "testing"

// tui.mouse (#233) is on unless set false: absent is nil, which the TUI reads
// as on, and the key is one the tui block accepts rather than refuses.
func TestTheMouseSettingDecodes(t *testing.T) {
	for doc, want := range map[string]*bool{
		`{}`:                        nil,
		`{"tui": {"mouse": false}}`: new(bool),
	} {
		c, err := Load(writeTemp(t, doc))
		if err != nil {
			t.Fatalf("%s: %v", doc, err)
		}
		got := c.TUI.Mouse
		if (got == nil) != (want == nil) || (got != nil && *got != *want) {
			t.Errorf("%s: Mouse = %v, want %v", doc, got, want)
		}
	}
}
