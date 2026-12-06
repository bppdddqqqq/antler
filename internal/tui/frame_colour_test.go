package tui

import (
	"bytes"
	"regexp"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// Every golden is drawn under NO_COLOR, so none of them reaches a path that
// only colour takes: the pill on the tab bar, the faded pane, the accent bar.
// These force the palette to colour on a renderer that writes escapes and read
// the escapes back.

// colourOn gives the session's model a palette that draws colour, the way Run
// does on a real terminal.
func colourOn(s *session) {
	env := fakeEnv{"TERM": "xterm-256color"}
	r := lipgloss.NewRenderer(&bytes.Buffer{}, termenv.WithEnvironment(env), termenv.WithTTY(true))
	s.m.pal = terminalPalette(r, Theme{}, env.Getenv)
}

// rawRow is frame row n with its escapes left in.
func rawRow(s *session, n int) string {
	rows := strings.Split(s.m.View(), "\n")
	if n < 0 || n >= len(rows) {
		return ""
	}
	return rows[n]
}

// sgrBefore is the parameters of every SGR sequence that directly precedes
// the first occurrence of glyph in raw.
func sgrBefore(raw, glyph string) []string {
	m := regexp.MustCompile("((?:\x1b\\[[0-9;]*m)+)" + regexp.QuoteMeta(glyph)).FindStringSubmatch(raw)
	if m == nil {
		return nil
	}
	return sgrParams(m[1])
}

// In colour the active tab is a pill rather than a bracketed label, and that
// is the ONLY difference: the same cells, the same cut from the left.
func TestInColourTheActiveTabIsAPillInTheBracketsPlace(t *testing.T) {
	for _, tc := range []struct {
		name  string
		width int
		keys  []string
		lead  string
	}{
		{"all tabs fit", 100, nil, " "},
		{"cut from the left", 30, []string{"l", "l"}, "‹"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSession(t, dashOptions(t, mineSection, reviewSection, assignedSection), tc.width, 24)
			s.press(tc.keys...)
			colourOn(s)
			plain := s.m.tabBar(tc.width)
			if !strings.HasPrefix(plain, tc.lead) || !strings.Contains(plain, "[") {
				t.Fatalf("setup: the mono bar is %q, want it to start %q and bracket the active tab", plain, tc.lead)
			}
			want := strings.Replace(strings.Replace(plain, "[", " ", 1), "]", " ", 1)
			raw := s.m.tabBarRow(tc.width)
			if got := ansi.ReplaceAllString(raw, ""); got != want {
				t.Errorf("the colour bar reads\n  %q\nwant the mono bar with its brackets as spaces\n  %q", got, want)
			}
			if p := sgrParams(raw); !contains(p, "7") || !contains(p, "34") {
				t.Errorf("the colour bar's escapes are %v, want a reversed (7) accent (34) pill", p)
			}
		})
	}
}

// The pane without focus fades by adding faint to each row's OWN style: a
// High-priority row stays yellow, it is only dimmer.
func TestInColourTheUnfocusedPaneKeepsItsHuesAndGoesFaint(t *testing.T) {
	s := issueListWithDetail(t, 100, 30)
	s.press("tab") // the detail has focus; the list fades
	colourOn(s)
	// PROJ-100 is High priority, so its row draws in warn (yellow, 33).
	row := s.m.tabRows() + 1
	raw := rawRow(s, row)
	if !strings.Contains(ansi.ReplaceAllString(raw, ""), "PROJ-100") {
		t.Fatalf("setup: row %d is %q, want PROJ-100", row, ansi.ReplaceAllString(raw, ""))
	}
	p := sgrBefore(raw, " PROJ-100")
	if !contains(p, "33") {
		t.Errorf("the faded High-priority row's escapes are %v: it lost its yellow (33)", p)
	}
	if !contains(p, "2") {
		t.Errorf("the faded High-priority row's escapes are %v: it is not faint (2)", p)
	}
}

// The focused list's selected row carries the bar in accent.
func TestInColourTheFocusedSelectedRowCarriesTheAccentBar(t *testing.T) {
	s := issueListWithDetail(t, 100, 30)
	colourOn(s)
	raw := rawRow(s, s.m.tabRows()+1+s.m.list.Selected-s.m.list.Top)
	if p := sgrBefore(raw, "▌"); !contains(p, "34") || !contains(p, "1") {
		t.Errorf("the bar's escapes are %v, want accent: bold (1) and blue (34)\n%q", p, raw)
	}
}
