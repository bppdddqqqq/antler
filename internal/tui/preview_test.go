package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// The preview toggle (#126). `p` hides the detail pane and the list takes the
// whole width; the defect it is most likely to have is a row that no longer
// sums to the terminal's width, which is what assertWellFormed checks.

// The frames on record with the preview off, at two widths. The narrow one is
// odd on purpose: an even split rounds, and the toggle must not inherit the
// rounding.
//
// Regenerate with: go test ./internal/tui/ -run TestThePreviewOffLooksLikeThis -update
func TestThePreviewOffLooksLikeThis(t *testing.T) {
	for _, tc := range []struct {
		golden        string
		width, height int
	}{
		{"issues-preview-off", 80, 24},
		{"issues-preview-off-narrow", 51, 16},
	} {
		t.Run(tc.golden, func(t *testing.T) {
			s := newSession(t, demoOptions(t), tc.width, tc.height)
			s.press("1", "enter", "p")
			sc := s.screen()
			sc.assertWellFormed(t, tc.width, tc.height)
			sc.assertMatchesGolden(t, tc.golden)
		})
	}
}

// Hidden, the list really does have the whole row: a title the split cut with
// an ellipsis is whole, and the detail pane's heading is gone.
func TestHidingThePreviewGivesTheListTheWholeWidth(t *testing.T) {
	s := newSession(t, demoOptions(t), 80, 24)
	s.press("1", "enter")
	if sc := s.screen(); sc.contains("The second ticket") {
		t.Fatalf("with the preview on, the split should cut the second title; the test is not testing anything:\n%s", sc)
	}
	s.press("p")
	sc := s.screen()
	if !sc.contains("The second ticket") {
		t.Errorf("with the preview off, the list's titles should fit:\n%s", sc)
	}
	if sc.contains("Description") {
		t.Errorf("with the preview off, the detail is still drawn:\n%s", sc)
	}
	s.press("p")
	sc = s.screen()
	if !sc.contains("Description") {
		t.Errorf("p again did not bring the detail back:\n%s", sc)
	}
	sc.assertWellFormed(t, 80, 24)
}

// The shape check, with the preview off, on every screen at every size --
// including the diff, whose lines carry a tab.
func TestThePreviewOffFrameIsTheTerminalsShapeAtEverySize(t *testing.T) {
	sizes := []struct{ w, h int }{{80, 24}, {41, 12}, {200, 60}, {61, 15}, {1, 5}}
	walks := [][]string{
		{"p"},
		{"2", "j", "enter", "p"},
		{"2", "j", "enter", "enter", "j", "enter", "p"},
		{"1", "enter", "p"},
		{"1", "enter", "enter", "p"},
		{"3", "enter", "p"},
	}
	for _, size := range sizes {
		for _, keys := range walks {
			t.Run(fmt.Sprintf("%dx%d %v", size.w, size.h, keys), func(t *testing.T) {
				s := newSession(t, demoOptions(t), size.w, size.h)
				s.press(keys...)
				s.screen().assertWellFormed(t, size.w, size.h)
			})
		}
	}
}

// A key acting on a pane nobody can see is the defect this package already
// refuses for a range left behind by a Tab. So hiding the pane while it has
// focus hands focus back to the list, and Tab will not put it on a hidden pane.
func TestAHiddenPreviewCannotHoldFocus(t *testing.T) {
	s := newSession(t, demoOptions(t), 80, 24)
	s.press("2", "j", "enter", "enter", "j", "enter", "tab")
	if s.m.focus != focusText {
		t.Fatal("Tab did not focus the diff pane; the test is not testing anything")
	}
	s.press("p")
	if s.m.focus != focusList {
		t.Fatalf("hiding the pane left focus on it")
	}
	s.press("tab")
	if s.m.focus != focusList {
		t.Fatalf("Tab focused a hidden pane")
	}
	if !strings.Contains(s.m.status, "p shows it") {
		t.Errorf("Tab on a hidden pane said %q, want it to say how to show the pane", s.m.status)
	}
	s.screen().assertWellFormed(t, 80, 24)
}

// A detail nobody can see is not worth a request against a host budget of a
// few a second. Walking a list with the pane hidden asks for nothing, and
// showing it again asks for the row the cursor is on then -- once.
func TestAHiddenPreviewAsksForNoDetail(t *testing.T) {
	opts := demoOptions(t)
	src := opts.Issues.(*fakeIssues)
	s := newSession(t, opts, 80, 24)
	s.press("1", "enter")
	issues, comments := len(src.gotPaths), src.commentCalls
	if issues == 0 {
		t.Fatal("the first row's detail was never fetched; the test is not testing anything")
	}
	s.press("p", "j", "k", "j")
	if len(src.gotPaths) != issues || src.commentCalls != comments {
		t.Fatalf("walking a list with the pane hidden fetched %d issues and %d comment pages",
			len(src.gotPaths)-issues, src.commentCalls-comments)
	}
	s.press("p")
	if got := src.gotPaths[issues:]; len(got) != 1 || got[0] != "PROJ-101" {
		t.Fatalf("showing the pane fetched %v, want the row under the cursor once", got)
	}
	if !s.screen().contains("PROJ-101") {
		t.Errorf("the shown pane is not about the row under the cursor:\n%s", s.screen())
	}
}

// A fetch still waiting out the debounce when the pane is hidden is for that
// pane, so its settle sends nothing.
func TestHidingThePreviewDropsADebouncedFetch(t *testing.T) {
	opts := demoOptions(t)
	src := opts.Issues.(*fakeIssues)
	holding := false
	s := newSessionHolding(t, opts, 80, 24, func(msg tea.Msg) bool {
		_, settle := msg.(selectSettledMsg)
		return holding && settle
	})
	s.press("1", "enter")
	before := len(src.gotPaths)
	holding = true
	s.press("j")
	if s.m.pendingSelect == nil {
		t.Fatal("j owed no detail fetch; the test is not testing anything")
	}
	s.press("p")
	s.send(selectSettledMsg{gen: s.m.selectGen})
	if got := src.gotPaths[before:]; len(got) != 0 {
		t.Fatalf("a settle landing after the pane was hidden fetched %v", got)
	}
}

// The help is drawn in the detail pane, so `?` brings a hidden one back rather
// than writing the help somewhere nobody can see it.
func TestHelpShowsAHiddenPreview(t *testing.T) {
	s := newSession(t, demoOptions(t), 80, 24)
	s.press("p", "?")
	sc := s.screen()
	if !strings.Contains(sc.row(0), "Help") || !sc.contains("Moving around:") {
		t.Fatalf("? with the pane hidden did not show the help:\n%s", sc)
	}
	if strings.Contains(sc.row(23), "hidden") {
		t.Errorf("the status line still says the pane is hidden: %q", sc.row(23))
	}
	sc.assertWellFormed(t, 80, 24)
}
