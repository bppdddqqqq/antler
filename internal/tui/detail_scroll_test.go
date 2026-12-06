package tui

import (
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

// The detail pane's own keys. Every movement key re-selects the row under the
// cursor, and re-selecting used to re-apply its detail from scratch -- so j, G,
// Ctrl-D, a node move, a range and a search all moved the pane and were then
// put straight back to its top, in the same Update. Each of these tests
// presses the keys rather than calling the pane's methods, because the
// methods were never wrong: what they did was undone by the caller.

// paneRow is the detail pane's half of frame row n, trimmed: the panes split
// the terminal down the middle, so the right half is the detail.
func paneRow(sc screenshot, n, width int) string {
	r := []rune(sc.row(n))
	if len(r) <= width/2 {
		return ""
	}
	// The frame's side borders are not the pane's text.
	return strings.Trim(string(r[width/2:]), " │┃")
}

// A prose pane taller than the screen scrolls under j, G, g and Ctrl-D. At
// 80x7 the pull request's overview is thirteen lines in a four-row pane: seven
// rows less the status row and the frame's top and bottom edges.
func TestTheDetailPaneScrollsUnderItsOwnKeys(t *testing.T) {
	s := newSession(t, demoOptions(t), 80, 7)
	s.press("2", "j", "enter")
	if got := paneRow(s.screen(), 1, 80); got != "#823  Fix the thing" {
		t.Fatalf("the pane should start at its first line, got %q:\n%s", got, s.screen())
	}
	s.press("tab", "j", "j")
	if got := paneRow(s.screen(), 1, 80); got != "Branch   feature/x → master" {
		t.Errorf("j j in the pane: top row is %q, want the third line:\n%s", got, s.screen())
	}
	s.press("G")
	if sc := s.screen(); !sc.contains("(none)") || paneRow(sc, 1, 80) == "#823  Fix the thing" {
		t.Errorf("G in the pane did not reach the last line:\n%s", sc)
	}
	s.press("g", "ctrl+d")
	// Half of a four-row pane is two lines.
	if got := paneRow(s.screen(), 1, 80); got != "Branch   feature/x → master" {
		t.Errorf("g then Ctrl-D: top row is %q, want the third line:\n%s", got, s.screen())
	}
	s.assertFrame(t)
}

// On the Diff, j moves the node a write key acts on, and V then j extends a
// range over two of them. The highlight is styling, which the frame strips, so
// this asserts what `c` would be handed instead -- which is the part that
// matters: a comment on the line the user picked rather than the first one.
func TestJMovesTheDiffNodeAWriteActsOn(t *testing.T) {
	s := newSession(t, demoOptions(t), 80, 8)
	s.press("2", "j", "enter", "enter", "j", "enter", "tab")
	if len(s.m.text.Nodes) < 2 {
		t.Fatalf("the demo diff should have at least two nodes, has %d", len(s.m.text.Nodes))
	}
	s.press("j")
	if got, want := s.m.actionContext().Node, s.m.text.Nodes[1].Ref; got != want {
		t.Errorf("after j the action node is %v, want the second node %v", got, want)
	}
	s.press("k", "V", "j")
	if got := len(s.m.actionContext().Range); got != 2 {
		t.Errorf("V then j covers %d nodes, want 2", got)
	}
}

// A search in the pane scrolls to its match and leaves it there, so n has a
// search to repeat.
func TestASearchInTheDetailPaneScrollsToItsMatch(t *testing.T) {
	s := newSession(t, demoOptions(t), 80, 6)
	s.press("2", "j", "enter", "tab", "/")
	s.typeIn("none")
	s.press("enter")
	if sc := s.screen(); !sc.contains("(none)") {
		t.Errorf("a search for the last line did not scroll the pane to it:\n%s", sc)
	}
	s.press("n")
	if strings.Contains(s.m.status, "no match") {
		t.Errorf("n after a search with a match says %q", s.m.status)
	}
}

// The other half of the rule: moving to another row is new content, and it
// starts at its top. Keeping the scroll there would open a pull request
// half-way down.
func TestMovingToAnotherRowStartsItsDetailAtTheTop(t *testing.T) {
	s := newSession(t, demoOptions(t), 80, 6)
	s.press("2", "j", "enter", "tab", "G", "tab", "j")
	if s.m.text.Top != 0 {
		t.Errorf("the next row's detail opened at row %d, want 0:\n%s", s.m.text.Top, s.screen())
	}
}

// j in a comment thread brings the WHOLE next comment into view, not only its
// author line. Scrolling just far enough to reach the first line left the
// highlighted comment's header on the pane's bottom row and its body below
// the fold: the highlight moved and nothing it marked could be read.
func TestJInAThreadShowsTheWholeNextComment(t *testing.T) {
	opts := demoOptions(t)
	body := func(who string) string {
		return who + " one\n" + who + " two\n" + who + " three\n" + who + " four"
	}
	opts.Code.(*fakeCode).comments = []forge.Comment{{
		ID: 501, Text: body("root"), Author: forge.User{DisplayName: "Reviewer One"},
		Replies: []forge.Comment{
			{ID: 502, Text: body("first"), Author: forge.User{DisplayName: "Pat Sample"},
				Replies: []forge.Comment{{ID: 503, Text: body("second"), Author: forge.User{DisplayName: "Reviewer One"}}}},
		},
	}}
	// 80x10 is an eight-row pane; each comment is five rows and a gap.
	s := newSession(t, opts, 80, 10)
	s.press("2", "j", "enter", "enter", "j", "j", "enter", "tab")
	for _, want := range []string{"first four", "second four"} {
		s.press("j")
		if sc := s.screen(); !sc.contains(want) {
			t.Fatalf("after j the selected comment's last line %q is off-screen:\n%s", want, sc)
		}
	}
	s.assertFrame(t)
}
