package tui

import (
	"reflect"
	"sort"
	"strings"

	"github.com/bppdddqqqq/antler/pkg/markup"
)

// A pane holds state and answers questions. Neither pane draws: drawing is
// View()'s, which is the structural form of the Python TUI's rail 2 ("only the
// main thread touches curses"). Under bubbletea a pane could not draw if it
// wanted to -- it is never handed a terminal.

// listRow is one row of a list pane.
//
// Cells are the row's columns, laid out by renderCells under the screen's own
// column spec. A row with exactly ONE cell is returned verbatim -- that is a
// row a screen formatted itself: a placeholder, an error, or a screen not
// migrated to columns. Which is what lets columns land one screen at a time.
//
// Style is optional and is per ROW, not per cell: every style in this package
// is a verdict about the whole row (a priority, a badge, dim, an error), and
// View reverses the whole row on selection. A per-cell style would need a
// per-segment reverse that the frame harness cannot see, since it strips the
// styling before it looks. Add it when a screen needs it, with its own test.
type listRow struct {
	Cells   []string
	Payload any
	Style   string
}

// text is the row's cells run together, for SEARCHING.
//
// It is deliberately not what the row looks like: the layout is renderCells'
// business and a second spelling of it here would be a second implementation
// of the thing this type exists to have only one of.
func (r listRow) text() string { return strings.Join(r.Cells, " ") }

// cellsOf is the adapter between a list of rows and the column renderer, which
// takes cells and knows nothing about this type. See columns.go's file comment
// for why the renderer is pure -- it is the same reason clampScroll takes four
// ints rather than a *listPane.
func cellsOf(rows []listRow) [][]string {
	out := make([][]string, len(rows))
	for i, r := range rows {
		out[i] = r.Cells
	}
	return out
}

type listPane struct {
	Title string
	Rows  []listRow
	// Columns is the screen's own spec, as DECLARED: the automatic widths in
	// it are resolved against the rows at render time, because they depend on
	// what actually landed.
	Columns  []column
	Selected int
	Top      int
}

// move shifts the selection and scrolls to follow it.
func (p *listPane) move(delta, height int) {
	if len(p.Rows) == 0 {
		p.Selected, p.Top = 0, 0
		return
	}
	p.Selected = clampInt(p.Selected+delta, 0, len(p.Rows)-1)
	p.Top = clampScroll(p.Selected, p.Top, height, len(p.Rows))
}

// current is the selected row's payload, or nil when there is no row.
func (p *listPane) current() any {
	if len(p.Rows) == 0 || p.Selected >= len(p.Rows) {
		return nil
	}
	return p.Rows[p.Selected].Payload
}

func (p *listPane) styleAt(i int) string {
	if i < 0 || i >= len(p.Rows) {
		return ""
	}
	return p.Rows[i].Style
}

// node is a span over a text pane's lines, plus what an action on it needs.
//
// The row numbers are why set_lines' counterpart below refuses to re-wrap:
// re-wrapping changes the line count and leaves every span pointing at rows it
// does not own, which is a reply aimed at the wrong comment. That failure is
// the whole reason this model exists.
type node struct {
	// First and End are a half-open [First, End) row range over lines.
	First, End int
	// Text is the node's own source text, not the formatted row. rangeText
	// joins these, so a copied snippet pastes cleanly instead of carrying a
	// diff's sign and number columns.
	Text string
	// Ref is what an action needs: a comment id, a diff anchor.
	Ref any
}

type textPane struct {
	Title string
	Lines []string
	Top   int
	// Nodes are the spans an action can address. Empty means the pane is
	// scroll-only, which is every screen showing prose rather than a
	// structure you can act on.
	Nodes []node
	// Styles is parallel to Lines. Assigned by the renderer BEFORE wrapping,
	// so a continuation line inherits its parent's style -- deriving it here
	// from a wrapped line's first character would mis-style every
	// continuation, which begins with the indent rather than with the diff's
	// sign.
	Styles []string
	Node   int
	// Matches are rows matching the active search, and matchAt is which of
	// them the cursor sits on. Both are cleared whenever the content changes:
	// they are row numbers into Lines, and stale ones would highlight
	// whatever now occupies them.
	Matches []int
	matchAt int
	// rangeAnchor is the node index `v` anchored a range at. The other end is
	// wherever Node currently is, so extending a range is just moving.
	rangeAnchor int
	ranging     bool
}

// toggleRange starts a range at the current node, or clears the active one,
// and reports whether a range is active afterwards.
//
// A pane with no nodes has nothing to range over -- prose has no anchorable
// units -- so it stays inactive rather than marking rows that mean nothing.
func (p *textPane) toggleRange() bool {
	if len(p.Nodes) == 0 {
		p.ranging = false
		return false
	}
	if p.ranging {
		p.ranging = false
		return false
	}
	p.rangeAnchor, p.ranging = p.Node, true
	return true
}

func (p *textPane) clearRange() { p.ranging = false }

// rangeNodeIndices is the node indices the range covers, low to high; nil when
// inactive.
func (p *textPane) rangeNodeIndices() []int {
	if !p.ranging || len(p.Nodes) == 0 {
		return nil
	}
	ends := []int{p.rangeAnchor, p.Node}
	sort.Ints(ends)
	out := make([]int, 0, ends[1]-ends[0]+1)
	for i := ends[0]; i <= ends[1]; i++ {
		out = append(out, i)
	}
	return out
}

// rangeRows is the range as a half-open row span over Lines, and ok is false
// when no range is active.
//
// Derived from the anchor and the cursor rather than stored, so extending the
// range is just moving the node and there is no second thing to keep in step.
func (p *textPane) rangeRows() (first, end int, ok bool) {
	covered := p.rangeNodeIndices()
	if len(covered) == 0 {
		return 0, 0, false
	}
	return p.Nodes[covered[0]].First, p.Nodes[covered[len(covered)-1]].End, true
}

// rangeText is the selected nodes' own text, newline-joined.
func (p *textPane) rangeText() string {
	covered := p.rangeNodeIndices()
	parts := make([]string, 0, len(covered))
	for _, i := range covered {
		parts = append(parts, p.Nodes[i].Text)
	}
	return strings.Join(parts, "\n")
}

func (p *textPane) clearSearch() {
	p.Matches, p.matchAt, p.ranging = nil, 0, false
}

// find is the rows containing query, case-insensitively, scrolling to the
// first.
//
// It searches the already-wrapped lines, so a match split across a wrap
// boundary is not found. An empty query matches nothing rather than
// everything -- "" is in every line, which would be a search that means
// nothing.
func (p *textPane) find(query string, height int) []int {
	p.clearSearch()
	if query == "" {
		return nil
	}
	needle := strings.ToLower(query)
	for i, line := range p.Lines {
		if strings.Contains(strings.ToLower(line), needle) {
			p.Matches = append(p.Matches, i)
		}
	}
	if len(p.Matches) > 0 && height > 0 {
		p.Top = clampScroll(p.Matches[0], p.Top, height, len(p.Lines))
	}
	return p.Matches
}

// nextMatch moves to the next or previous match, wrapping. ok is false when no
// search is active.
func (p *textPane) nextMatch(direction, height int) (row int, ok bool) {
	if len(p.Matches) == 0 {
		return 0, false
	}
	n := len(p.Matches)
	// Go's % keeps the sign of the dividend, so -1 % n is -1 rather than
	// n-1. Python's does not, and N (search backwards from the first match)
	// is exactly that case.
	p.matchAt = ((p.matchAt+direction)%n + n) % n
	row = p.Matches[p.matchAt]
	if height > 0 {
		p.Top = clampScroll(row, p.Top, height, len(p.Lines))
	}
	return row, true
}

// setText wraps prose into the pane. It has no nodes: prose has nothing to act
// on.
func (p *textPane) setText(text string, width int) {
	p.Lines = wrapText(text, maxInt(1, width-2))
	p.Top, p.Nodes, p.Styles, p.Node = 0, nil, nil, 0
	p.clearSearch()
}

// setMarkup is setText's counterpart for renderers that carry per-row styles.
//
// It wraps here rather than in the caller, exactly as setText does, because
// these rows have no spans -- nothing points at a row number, so there is no
// anchor for re-wrapping to invalidate. Renderers that DO produce spans must
// keep wrapping themselves and use setLines.
func (p *textPane) setMarkup(rows []markup.Row, width int) {
	wrapped := wrapMarkup(rows, maxInt(1, width-2))
	p.Lines = make([]string, len(wrapped))
	p.Styles = make([]string, len(wrapped))
	for i, r := range wrapped {
		p.Lines[i], p.Styles[i] = r.Text, r.Style
	}
	p.Top, p.Nodes, p.Node = 0, nil, 0
	p.clearSearch()
}

// setLines takes already-wrapped lines, plus optional spans and per-line
// styles.
//
// It deliberately does not wrap. The renderers that produce spans wrap the
// text themselves, at the width they were handed, precisely so the row numbers
// in a span mean something. Re-wrapping here would change the line count and
// leave every span pointing at rows it does not own.
func (p *textPane) setLines(lines []string, nodes []node, styles []string) {
	p.Lines = append([]string(nil), lines...)
	p.Nodes = append([]node(nil), nodes...)
	p.Styles = append([]string(nil), styles...)
	p.Top, p.Node = 0, 0
	p.clearSearch()
}

func (p *textPane) hasNodes() bool { return len(p.Nodes) > 0 }

// sameContent reports whether o would draw what p draws, before either is
// scrolled: the title, the lines, their styles and the nodes over them.
//
// reflect.DeepEqual rather than ==, because a node's Ref is `any` and == on
// one holding a slice panics. A Ref DeepEqual cannot match -- a func -- reads
// as different, which only costs the pane its scroll.
func (p *textPane) sameContent(o *textPane) bool {
	return p.Title == o.Title &&
		reflect.DeepEqual(p.Lines, o.Lines) &&
		reflect.DeepEqual(p.Styles, o.Styles) &&
		reflect.DeepEqual(p.Nodes, o.Nodes)
}

// inCurrentNode reports whether a row belongs to the selected node, or to the
// marked range when one is active.
//
// It is what makes the selection visible: a pane whose node selection moves
// with j/k and shows nothing is one where `c` acts on something the user has
// no way to see.
func (p *textPane) inCurrentNode(row int) bool {
	if first, end, ok := p.rangeRows(); ok {
		return row >= first && row < end
	}
	if p.Node >= len(p.Nodes) {
		return false
	}
	n := p.Nodes[p.Node]
	return row >= n.First && row < n.End
}

// currentNode is the selected node's Ref, or nil when there is none.
func (p *textPane) currentNode() any {
	if len(p.Nodes) == 0 || p.Node >= len(p.Nodes) {
		return nil
	}
	return p.Nodes[p.Node].Ref
}

// moveNode moves the node selection, scrolling to follow, and reports whether
// it moved.
func (p *textPane) moveNode(delta, height int) bool {
	if len(p.Nodes) == 0 {
		return false
	}
	before := p.Node
	p.Node = clampInt(p.Node+delta, 0, len(p.Nodes)-1)
	if p.Node == before {
		return false
	}
	if height > 0 {
		n := p.Nodes[p.Node]
		// The WHOLE span where it fits, not only its first line: scrolling
		// just far enough to reach the first line puts a comment's header on
		// the pane's bottom row with its body below the fold, so the
		// highlight moves and nothing it marks can be read.
		p.Top = clampScroll(n.End-1, p.Top, height, len(p.Lines))
		// And anchored on the FIRST line where it does not: a comment taller
		// than the pane must show its author header, or you cannot tell whose
		// comment you are about to reply to. stepNode scrolls through the rest.
		p.Top = clampScroll(n.First, p.Top, height, len(p.Lines))
		if n.End-n.First > height {
			p.Top = n.First
		}
	}
	return true
}

// stepNode is one j or k on a pane with nodes. It scrolls through the
// selected node while part of it is out of view in the direction of travel,
// and moves to the next node only once that end of it is showing.
//
// Moving straight on would leave every line of a comment taller than the
// pane past its first screen unreadable: the selection would jump to the next
// comment and scroll there. The half-page keys still go node to node through
// moveNode -- they are for getting somewhere, not for reading.
func (p *textPane) stepNode(dir, height int) bool {
	if len(p.Nodes) == 0 || p.Node >= len(p.Nodes) || height <= 0 {
		return p.moveNode(dir, height)
	}
	n := p.Nodes[p.Node]
	switch {
	case dir > 0 && n.End > p.Top+height:
		p.scroll(1, height)
		return true
	case dir < 0 && n.First < p.Top:
		p.scroll(-1, height)
		return true
	}
	return p.moveNode(dir, height)
}

func (p *textPane) scroll(delta, height int) {
	p.Top = clampInt(p.Top+delta, 0, maxInt(0, len(p.Lines)-height))
}

// styleAt is the style name for row, or "" where the renderer set none.
func (p *textPane) styleAt(row int) string {
	if row < 0 || row >= len(p.Styles) {
		return ""
	}
	return p.Styles[row]
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
