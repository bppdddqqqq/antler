package config

import (
	"strings"
	"testing"
)

// tui.theme decodes as data: which fields an entry STATED survives the decode,
// because an entry changes only what it states.
func TestATuiThemeDecodesWhatEachEntryStates(t *testing.T) {
	c, err := Load(writeTemp(t, `{"tui": {"theme": {
	  "warn":    {"colour": "1"},
	  "heading": {"bold": false, "colour": "4"},
	  "muted":   {"colour": "", "faint": true}
	}}}`))
	if err != nil {
		t.Fatal(err)
	}
	th := c.TUI.Theme
	if len(th) != 3 {
		t.Fatalf("decoded %d entries, want 3: %v", len(th), th)
	}
	if w := th["warn"]; w.Colour == nil || *w.Colour != "1" || w.Bold != nil || w.Faint != nil {
		t.Errorf("warn decoded as %+v; it states a colour and nothing else", w)
	}
	if h := th["heading"]; h.Bold == nil || *h.Bold || h.Colour == nil || *h.Colour != "4" {
		t.Errorf("heading decoded as %+v; an explicit false must survive as false, not as absent", h)
	}
	if m := th["muted"]; m.Colour == nil || *m.Colour != "" {
		t.Errorf("muted decoded as %+v; an explicit empty colour means none, not unstated", m)
	}
}

// A misspelt key inside an entry is refused naming the style, for #156's
// reason: "color" would otherwise load as an entry that changes nothing.
func TestAMisspeltKeyInAThemeEntryIsRefusedByStyleName(t *testing.T) {
	for _, body := range []string{
		`{"tui": {"theme": {"warn": {"color": "1"}}}}`,
		`{"tui": {"theme": {"warn": {"colour": "1"}, "zzz": {"italic": true}, "aaa": {"color": "1"}}}}`,
	} {
		_, err := Load(writeTemp(t, body))
		if err == nil {
			t.Errorf("%s: loaded; a misspelt key must be refused", body)
			continue
		}
		name := `"warn"`
		if strings.Contains(body, "aaa") {
			name = `"aaa"` // the first bad entry in name order, every run
		}
		for _, want := range []string{"tui.theme", name, `"color"`, `"colour"`} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: the refusal %q does not name %s", body, err, want)
			}
		}
	}
	if _, err := Load(writeTemp(t, `{"tui": {"theme": {"warn": {"bold": "yes"}}}}`)); err == nil ||
		!strings.Contains(err.Error(), `"warn"`) {
		t.Errorf("a bold that is not a boolean was not refused by style name: %v", err)
	}
}

// The tui block's own refusal names every key it takes.
func TestTheTuiBlocksRefusalNamesTheTheme(t *testing.T) {
	_, err := Load(writeTemp(t, `{"tui": {"themes": {}}}`))
	if err == nil || !strings.Contains(err.Error(), `"themes"`) || !strings.Contains(err.Error(), `"theme"`) {
		t.Errorf("a misspelt theme key was not refused naming both spellings: %v", err)
	}
}
