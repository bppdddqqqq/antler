package tui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// G-S6: `?` is one thing everywhere. It used to fill the detail pane on most
// screens -- where Esc then went back a screen, taking the list with it --
// and to open a screen of its own on the Overview, which Esc closed. It is
// the Overview's everywhere now: a screen, which `?` and Esc both close,
// back onto the row and pane it was opened from.

func TestQuestionMarkAndEscToggleTheHelpOnAList(t *testing.T) {
	for _, closer := range []string{"?", "esc"} {
		t.Run(closer, func(t *testing.T) {
			s := newSession(t, demoOptions(t), 80, 24)
			s.press("2", "j", "enter", "j")
			was, row := s.m.current().Name, s.m.list.Selected
			s.press("?")
			if got := s.m.current().Name; got != "help" {
				t.Fatalf("? opened %q, want the help screen", got)
			}
			if !strings.Contains(strings.Join(s.m.text.Lines, "\n"), "drill in") {
				t.Fatalf("the help is not in its pane: %q", s.m.text.Lines)
			}
			if s.m.focus != focusText {
				t.Fatal("the help opens with the list focused, so j/k do not scroll it")
			}
			s.press(closer)
			if got := s.m.current().Name; got != was || s.m.list.Selected != row {
				t.Fatalf("%s left the help onto %q row %d, want %q row %d", closer, got, s.m.list.Selected, was, row)
			}
		})
	}
}

func TestQuestionMarkAndEscToggleTheHelpOnTheOverview(t *testing.T) {
	for _, closer := range []string{"?", "esc"} {
		t.Run(closer, func(t *testing.T) {
			s := ovSession(t, overviewOptions(t), 100, 30)
			s.press("?")
			if got := s.m.current().Name; got != "help" {
				t.Fatalf("? on the Overview opened %q", got)
			}
			s.press(closer)
			if !s.m.onOverview() {
				t.Fatalf("%s left the help onto %q, want the Overview", closer, s.m.current().Name)
			}
		})
	}
}

// The help says plainly what h and l do, and that the arrows are back and in
// (ruling R-O6) -- the pairing a vim hand reads the other way.
func TestTheHelpSaysWhatHAndLAndTheArrowsDo(t *testing.T) {
	help := helpText()
	for _, want := range []string{"h and l switch sections", "← and → go back and in", "? or Esc closes this help", "… not fetched yet"} {
		if !strings.Contains(help, want) {
			t.Errorf("the help does not say %q:\n%s", want, help)
		}
	}
}

// The help is read in a 38-cell pane at 80 columns, and a 27-cell one at 60
// (P4-B's follow-up). A key row too long for it re-flowed whole: "y copy the
// row's antler command" with its description out of the column every other
// row keeps, and "t the command listing an issue's" / "moves" sent its last
// word under the keys. A description now continues under its own column, and
// every word of the help reaches the pane whole, none cut across two lines.
func TestTheHelpReadsInANarrowPaneWithItsColumnsKept(t *testing.T) {
	// descColumn is where a key row's description starts: after the first
	// gap of two spaces, since keys within a row are one space apart.
	descColumn := func(l string) int {
		rest := strings.TrimPrefix(l, helpIndent)
		gap := strings.Index(rest, "  ")
		if gap < 0 {
			return -1
		}
		return len(l) - len(strings.TrimLeft(rest[gap:], " "))
	}
	for _, width := range []int{80, 60} {
		s := newSession(t, demoOptions(t), width, 24)
		s.press("?")
		d, _ := s.m.current().onSelect(nil, 0)
		want := strings.Fields(d.Text)
		for _, r := range d.Rows {
			want = append(want, strings.Fields(r.Text)...)
		}
		lines := s.m.text.Lines
		var got []string
		for _, l := range lines {
			got = append(got, strings.Fields(l)...)
		}
		if len(want) == 0 || strings.Join(got, " ") != strings.Join(want, " ") {
			t.Errorf("at %d columns a word of the help is cut or lost:\n%s", width, strings.Join(lines, "\n"))
		}
		// Every key row's description starts at one column, and a
		// description that wraps continues there.
		col := -1
		for i, l := range lines {
			if !strings.HasPrefix(l, helpIndent) || strings.HasPrefix(l, helpIndent+" ") {
				continue
			}
			c := descColumn(l)
			if col < 0 {
				col = c
			}
			if c != col {
				t.Errorf("at %d columns key row %q's description starts at %d, the others' at %d", width, l, c, col)
			}
			for _, next := range lines[i+1:] {
				if !strings.HasPrefix(next, helpIndent+" ") {
					break
				}
				if ind := len(next) - len(strings.TrimLeft(next, " ")); ind != col {
					t.Errorf("at %d columns %q continues as %q at %d, not under its description at %d", width, l, next, ind, col)
				}
			}
		}
		// The frame, scrolled to "This screen:", whose rows wrap most.
		at := slices.IndexFunc(lines, func(l string) bool { return l == "This screen:" })
		for range at {
			s.press("j")
		}
		s.assertFrame(t)
		s.screen().assertMatchesGolden(t, fmt.Sprintf("help-narrow-%d", width))
	}
}
