package tui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/markup"
)

func paneWith(lines []string, nodes []node) *textPane {
	p := &textPane{Title: "t"}
	p.setLines(lines, nodes, nil)
	return p
}

// The renderers already wrapped to the pane width. Wrapping again here would
// change the line count and every span would then point at the wrong rows --
// silently highlighting the wrong comment.
func TestSetLinesTakesLinesVerbatimAndDoesNotReWrap(t *testing.T) {
	long := strings.Repeat("x", 200)
	p := paneWith([]string{long}, []node{{First: 0, End: 1, Ref: 1}})
	if len(p.Lines) != 1 || p.Lines[0] != long {
		t.Fatalf("lines = %q", p.Lines)
	}
}

// Screens that show plain prose must not inherit the previous screen's
// selectable spans.
func TestSetTextClearsAnyNodes(t *testing.T) {
	p := paneWith([]string{"a", "b"}, []node{{First: 0, End: 2, Ref: 1}})
	p.setText("plain prose", 40)
	if p.hasNodes() {
		t.Fatal("setText left the previous screen's nodes in place")
	}
	if p.currentNode() != nil {
		t.Fatalf("currentNode = %v, want nil", p.currentNode())
	}
}

func TestAPaneWithNoNodesReportsNone(t *testing.T) {
	p := &textPane{Title: "t"}
	p.setLines([]string{"a", "b"}, nil, nil)
	if p.hasNodes() || p.currentNode() != nil {
		t.Fatal("a pane with no nodes must report none")
	}
}

func movePane() *textPane {
	return paneWith(
		[]string{"a0", "a1", "b0", "c0", "c1", "c2"},
		[]node{
			{First: 0, End: 2, Ref: "a"},
			{First: 2, End: 3, Ref: "b"},
			{First: 3, End: 6, Ref: "c"},
		})
}

func TestMoveNode(t *testing.T) {
	t.Run("selection starts on the first node", func(t *testing.T) {
		if got := movePane().currentNode(); got != "a" {
			t.Fatalf("got %v", got)
		}
	})
	t.Run("moving down walks node to node not line to line", func(t *testing.T) {
		p := movePane()
		p.moveNode(1, 0)
		if got := p.currentNode(); got != "b" {
			t.Fatalf("got %v", got)
		}
		p.moveNode(1, 0)
		if got := p.currentNode(); got != "c" {
			t.Fatalf("got %v", got)
		}
	})
	t.Run("moving up walks back", func(t *testing.T) {
		p := movePane()
		p.moveNode(2, 0)
		p.moveNode(-1, 0)
		if got := p.currentNode(); got != "b" {
			t.Fatalf("got %v", got)
		}
	})
	// Wrapping would make a long thread feel like it lost your place.
	t.Run("it clamps at the bottom rather than wrapping", func(t *testing.T) {
		p := movePane()
		if !p.moveNode(2, 0) {
			t.Fatal("moving to the last node must report that it moved")
		}
		if p.moveNode(1, 0) {
			t.Fatal("moving past the last node must report that it did not move")
		}
		if got := p.currentNode(); got != "c" {
			t.Fatalf("got %v", got)
		}
	})
	t.Run("it clamps at the top", func(t *testing.T) {
		p := movePane()
		if p.moveNode(-1, 0) {
			t.Fatal("moving above the first node must report that it did not move")
		}
		if got := p.currentNode(); got != "a" {
			t.Fatalf("got %v", got)
		}
	})
	t.Run("moving in a pane with no nodes is a no-op", func(t *testing.T) {
		p := &textPane{}
		p.setLines([]string{"a"}, nil, nil)
		if p.moveNode(1, 0) {
			t.Fatal("a pane with no nodes must not report a move")
		}
	})
}

func TestSelectingANodeBelowTheFoldScrollsItIntoView(t *testing.T) {
	var lines []string
	var nodes []node
	for i := 0; i < 40; i++ {
		lines = append(lines, fmt.Sprintf("l%d", i))
		nodes = append(nodes, node{First: i, End: i + 1, Ref: i})
	}
	p := paneWith(lines, nodes)
	p.moveNode(30, 10)
	if p.Top > 30 || p.Top+10 <= 30 {
		t.Fatalf("top = %d, want node 30 visible in a 10-row pane", p.Top)
	}
}

// Showing its LAST line would put the author header off-screen and leave the
// reader with no idea whose comment they are about to reply to.
func TestANodeTallerThanThePaneScrollsToItsFirstLine(t *testing.T) {
	var lines []string
	for i := 0; i < 40; i++ {
		lines = append(lines, fmt.Sprintf("l%d", i))
	}
	p := paneWith(lines, []node{{First: 0, End: 1, Ref: 0}, {First: 1, End: 40, Ref: 1}})
	p.moveNode(1, 5)
	if p.Top != 1 {
		t.Fatalf("top = %d, want 1 -- the tall node's first line", p.Top)
	}
}

// A range is derived from the anchor and the cursor rather than stored, so
// extending it is just moving the node. A stored second end is a thing that
// can fall out of step.
func TestARangeExtendsByMovingTheCursor(t *testing.T) {
	p := movePane()
	if !p.toggleRange() {
		t.Fatal("v on a pane with nodes must start a range")
	}
	p.moveNode(2, 0)
	first, end, ok := p.rangeRows()
	if !ok {
		t.Fatal("a range must be active")
	}
	if first != 0 || end != 6 {
		t.Fatalf("range rows = [%d,%d), want [0,6)", first, end)
	}
	if got := p.rangeNodeIndices(); len(got) != 3 {
		t.Fatalf("covered %v, want all three nodes", got)
	}
}

// Anchoring below the cursor and moving up must give the same span. sorted()
// in the Python does this; a Go port that subtracted would give a negative
// count and select nothing.
func TestARangeWorksInEitherDirection(t *testing.T) {
	p := movePane()
	p.moveNode(2, 0)
	p.toggleRange()
	p.moveNode(-2, 0)
	first, end, ok := p.rangeRows()
	if !ok || first != 0 || end != 6 {
		t.Fatalf("range rows = [%d,%d) ok=%v, want [0,6)", first, end, ok)
	}
}

// Prose has no anchorable units, so v must not mark rows that mean nothing.
func TestARangeOnAPaneWithNoNodesStaysInactive(t *testing.T) {
	p := &textPane{}
	p.setLines([]string{"just prose"}, nil, nil)
	if p.toggleRange() {
		t.Fatal("v on a pane with no nodes must not start a range")
	}
	if _, _, ok := p.rangeRows(); ok {
		t.Fatal("no range may be active")
	}
}

// The copied snippet is each node's own text, never the formatted row, so it
// pastes without a diff's sign and number columns.
func TestRangeTextIsTheNodesOwnTextNotTheFormattedRow(t *testing.T) {
	p := paneWith(
		[]string{"+     40  alpha", "+     41  beta"},
		[]node{{First: 0, End: 1, Text: "alpha"}, {First: 1, End: 2, Text: "beta"}})
	p.toggleRange()
	p.moveNode(1, 0)
	if got := p.rangeText(); got != "alpha\nbeta" {
		t.Fatalf("rangeText = %q", got)
	}
}

// An empty query matches nothing rather than everything: "" is in every line,
// which would be a search that means nothing.
func TestAnEmptyQueryMatchesNothing(t *testing.T) {
	p := paneWith([]string{"alpha", "beta"}, nil)
	if got := p.find("", 0); len(got) != 0 {
		t.Fatalf("found %v for an empty query", got)
	}
}

func TestFindIsCaseInsensitiveOverTheWrappedLines(t *testing.T) {
	p := paneWith([]string{"Alpha", "beta", "ALPHAbet"}, nil)
	got := p.find("alpha", 0)
	if len(got) != 2 || got[0] != 0 || got[1] != 2 {
		t.Fatalf("matches = %v, want rows 0 and 2", got)
	}
}

// N from the first match wraps to the last. Go's % keeps the sign of the
// dividend where Python's does not, so a direct port of (i-1) % n lands on -1
// and panics on the index.
func TestSearchingBackwardsFromTheFirstMatchWrapsToTheLast(t *testing.T) {
	p := paneWith([]string{"hit", "miss", "hit", "miss", "hit"}, nil)
	p.find("hit", 0)
	row, ok := p.nextMatch(-1, 0)
	if !ok {
		t.Fatal("a search is active; nextMatch must report one")
	}
	if row != 4 {
		t.Fatalf("N from the first match landed on row %d, want the last match at 4", row)
	}
}

// Changing the content clears the search: matches are row numbers, and stale
// ones would highlight whatever now occupies those rows.
func TestChangingTheContentClearsTheSearchAndTheRange(t *testing.T) {
	p := movePane()
	p.find("a", 0)
	p.toggleRange()
	p.setText("something else", 40)
	if len(p.Matches) != 0 {
		t.Fatalf("matches survived a content change: %v", p.Matches)
	}
	if _, _, ok := p.rangeRows(); ok {
		t.Fatal("a range survived a content change")
	}
}

// setMarkup wraps, because rows carrying styles carry no spans -- nothing
// points at a row number, so there is no anchor for re-wrapping to invalidate.
func TestSetMarkupWrapsAndKeepsAStylePerDrawnRow(t *testing.T) {
	p := &textPane{}
	p.setMarkup([]markup.Row{{Text: strings.Repeat("word ", 20), Style: "heading"}}, 22)
	if len(p.Lines) <= 1 {
		t.Fatalf("expected the row to wrap, got %d", len(p.Lines))
	}
	if len(p.Styles) != len(p.Lines) {
		t.Fatalf("%d styles for %d lines", len(p.Styles), len(p.Lines))
	}
	for i := range p.Lines {
		if p.styleAt(i) != "heading" {
			t.Fatalf("row %d style = %q", i, p.styleAt(i))
		}
	}
}

func TestListPaneMovesAndClampsAndReportsItsPayload(t *testing.T) {
	p := &listPane{Rows: []listRow{
		{Cells: []string{"one"}, Payload: 1},
		{Cells: []string{"two"}, Payload: 2, Style: "dim"},
	}}
	if p.current() != 1 {
		t.Fatalf("current = %v, want the first row's payload", p.current())
	}
	p.move(1, 10)
	if p.current() != 2 {
		t.Fatalf("current = %v", p.current())
	}
	p.move(5, 10)
	if p.current() != 2 {
		t.Fatal("move past the end must clamp rather than wrap")
	}
	p.move(-99, 10)
	if p.current() != 1 {
		t.Fatal("move above the top must clamp to the first row")
	}
	if p.styleAt(1) != "dim" || p.styleAt(0) != "" || p.styleAt(9) != "" {
		t.Fatal("styleAt must answer for a styled row, an unstyled one and one out of range")
	}
}

func TestAnEmptyListPaneHasNoCurrentRow(t *testing.T) {
	p := &listPane{}
	p.move(1, 10)
	if p.current() != nil {
		t.Fatalf("current = %v, want nil", p.current())
	}
}

// Moving to a node whose first line is already on screen still scrolls, so
// that its last line is too.
func TestMovingToANodeShowsAllOfItWhereItFits(t *testing.T) {
	var lines []string
	for i := 0; i < 20; i++ {
		lines = append(lines, fmt.Sprintf("l%d", i))
	}
	p := paneWith(lines, []node{{First: 0, End: 5, Ref: 0}, {First: 6, End: 11, Ref: 1}, {First: 12, End: 17, Ref: 2}})
	for i, wantTop := range []int{3, 9} {
		p.moveNode(1, 8)
		if p.Top != wantTop {
			t.Fatalf("move %d: top = %d, want %d -- the node's last line on the bottom row", i+1, p.Top, wantTop)
		}
	}
}

// j and k read THROUGH a node taller than the pane, a line at a time, and
// move on only once its far end is showing. Otherwise everything past a long
// comment's first screen is unreachable.
func TestStepNodeScrollsThroughATallNodeBeforeMovingOn(t *testing.T) {
	var lines []string
	for i := 0; i < 20; i++ {
		lines = append(lines, fmt.Sprintf("l%d", i))
	}
	p := paneWith(lines, []node{{First: 0, End: 1, Ref: "a"}, {First: 1, End: 15, Ref: "tall"}, {First: 15, End: 20, Ref: "c"}})
	const height = 5
	p.stepNode(1, height)
	if p.currentNode() != "tall" || p.Top != 1 {
		t.Fatalf("onto the tall node: node %v top %d, want tall at its first line", p.currentNode(), p.Top)
	}
	// Lines 1..14 in a five-row pane: nine more steps bring line 14 in.
	for i := 0; i < 9; i++ {
		p.stepNode(1, height)
		if p.currentNode() != "tall" {
			t.Fatalf("step %d left the tall node before its end was showing (top %d)", i+1, p.Top)
		}
	}
	if p.Top != 10 {
		t.Fatalf("top = %d, want 10 -- the tall node's last line on the bottom row", p.Top)
	}
	// k scrolls back up through it, rather than leaving for the node above
	// while the tall one's header is still out of view.
	p.stepNode(-1, height)
	if p.currentNode() != "tall" || p.Top != 9 {
		t.Fatalf("k inside the tall node: node %v top %d, want tall at 9", p.currentNode(), p.Top)
	}
	p.stepNode(1, height)
	p.stepNode(1, height)
	if p.currentNode() != "c" {
		t.Fatalf("with its end showing, j stayed on %v", p.currentNode())
	}
	// Moving UP onto a tall node lands on its header, as moveNode always has:
	// whose comment it is has to be on screen before anything replies to it.
	p.stepNode(-1, height)
	if p.currentNode() != "tall" || p.Top != 1 {
		t.Fatalf("k from c: node %v top %d, want tall at its first line", p.currentNode(), p.Top)
	}
}

// A node that fits steps straight to its neighbour: scrolling line by line
// only happens where a node does not fit.
func TestStepNodeMovesStraightOnWhenTheNodeFits(t *testing.T) {
	p := movePane()
	p.stepNode(1, 10)
	if p.currentNode() != "b" {
		t.Fatalf("got %v", p.currentNode())
	}
}
