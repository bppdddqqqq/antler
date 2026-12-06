package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bppdddqqqq/antler/internal/render"
)

// A board's Columns view (Plan 4, Task 6): each column a framed pane of
// cards, the cursor's column accented and the rest faint, under the same
// header row as the List. It draws the SAME rows the List draws (decision
// 10): m.list.Selected is always a row of jiraBoardRows, mapped to a
// (column, card) by boardCursor and back by boardRowIndex, so `o`, `Y`, `i`,
// `/` and Enter read the card under the cursor whichever view is on show.
//
// It has no detail pane (decision 12). So it fetches no detail either: a
// card's CI is drawn only when something else already read it, and Enter is
// where a card's issue, its pull request and its CI are read.

// jiraColumnMinText is the fewest cells of text a column may have before the
// board opens in the List instead: under it a summary is a word or two, and
// a board whose cards say nothing is better read as one list.
const jiraColumnMinText = 18

// boardColumnsFit reports whether n columns fit in a terminal `width` cells
// wide: each gets width/n cells, less its side borders when the frame draws
// them, less the selection bar's one cell, and what is left must be
// jiraColumnMinText.
func boardColumnsFit(n, width int, sides bool) bool {
	if n <= 0 {
		return false
	}
	text := width/n - 1
	if sides {
		text -= 2
	}
	return text >= jiraColumnMinText
}

// boardColumnsNeed is the narrowest terminal n columns fit in, for the status
// that says why a chosen Columns view is drawn as the List. It is n*19 while
// that is under framedMinWidth; from there the panes draw side borders, so it
// is n*21 -- n*19 there would name a width the columns still do not fit at.
func boardColumnsNeed(n int) int {
	if w := n * (jiraColumnMinText + 1); w < framedMinWidth {
		return w
	}
	return n * (jiraColumnMinText + 3)
}

// boardColumnCount is how many columns the board on s has, as cached; 0
// until it lands, and on a failed read.
func (m *model) boardColumnCount(s *Screen) int {
	v, _, ok := m.cache.get(s.Key)
	if !ok {
		return 0
	}
	view, ok := v.(JiraBoardView)
	if !ok {
		return 0
	}
	return len(view.Columns)
}

// boardViewOf is the view the board on s is drawn in at the current size.
// An unchosen view follows the fit rule at every draw; a chosen List is the
// List; a chosen Columns that does not fit is drawn as the List with the
// choice kept (decision 13), and refused says so.
func (m *model) boardViewOf(s *Screen) (v boardView, refused bool) {
	if s == nil || s.jiraBoard == nil {
		return boardList, false
	}
	n := m.boardColumnCount(s)
	fits := boardColumnsFit(n, m.frameWidth(), m.sideBorders())
	ui := m.jb[jiraBoardUIKey(s.org, s.jiraBoard.Ref.ID)]
	switch {
	case ui != nil && ui.chosen && ui.view == boardList:
		return boardList, false
	case ui != nil && ui.chosen:
		// A board not landed yet (or failed, or with no columns) is not a
		// refusal: there is nothing to say the columns need, and the choice
		// takes effect when it lands.
		if fits {
			return boardColumns, false
		}
		return boardList, n > 0
	case fits:
		return boardColumns, false
	}
	return boardList, false
}

// onBoardColumns reports whether the screen on show is a board drawn as
// Columns.
func (m *model) onBoardColumns() bool {
	if m.onOverview() {
		return false
	}
	s := m.current()
	if s == nil || s.jiraBoard == nil {
		return false
	}
	v, _ := m.boardViewOf(s)
	return v == boardColumns
}

// boardUI is the board on s's entry in model.jb, made on first use.
func (m *model) boardUI(s *Screen) *jiraBoardUI {
	k := jiraBoardUIKey(s.org, s.jiraBoard.Ref.ID)
	ui := m.jb[k]
	if ui == nil {
		ui = &jiraBoardUI{}
		m.jb[k] = ui
	}
	return ui
}

// boardCursor maps a row of a board's rows to its (column, card): a card or
// a column's empty row is itself, and a heading is its column's first card.
// Rows that are no column's (a board with no columns) are (0, 0).
func boardCursor(rows []listRow, selected int) (col, idx int) {
	col, idx = 0, -1
	for i, r := range rows {
		switch p := r.Payload.(type) {
		case jiraColumnHeading:
			col, idx = p.Col, -1
		case jiraColumnEmpty:
			col, idx = p.Col, 0
		default:
			idx++
		}
		if i == selected {
			return col, maxInt(0, idx)
		}
	}
	return 0, 0
}

// boardRowIndex is the row of card idx in column col, idx clamped to the
// column's last card, or to its one empty row. A column with no rows under
// its heading (folded, in the List) is its heading; a column out of range is
// clamped to the first or the last.
func boardRowIndex(rows []listRow, col, idx int) int {
	last := -1
	for _, r := range rows {
		if h, ok := r.Payload.(jiraColumnHeading); ok && h.Col > last {
			last = h.Col
		}
	}
	col = clampInt(col, 0, maxInt(0, last))
	heading := -1
	var under []int
	in := false
	for i, r := range rows {
		if h, ok := r.Payload.(jiraColumnHeading); ok {
			in = h.Col == col
			if in {
				heading = i
			}
			continue
		}
		if in {
			under = append(under, i)
		}
	}
	if len(under) == 0 {
		return maxInt(0, heading)
	}
	return under[clampInt(idx, 0, len(under)-1)]
}

// boardRemap is where the cursor goes when a board's rows are rebuilt for
// the other view: the same card when the new rows hold it, else its column
// -- its first card in Columns, its heading in the List (where a fold may
// have hidden the card).
func boardRemap(rows []listRow, payload any, col int, v boardView) int {
	switch p := payload.(type) {
	case issuePick:
		for i, r := range rows {
			if q, ok := r.Payload.(issuePick); ok && q == p {
				return i
			}
		}
	case jiraColumnEmpty:
		for i, r := range rows {
			if q, ok := r.Payload.(jiraColumnEmpty); ok && q == p {
				return i
			}
		}
	}
	if v == boardColumns {
		return boardRowIndex(rows, col, 0)
	}
	for i, r := range rows {
		if h, ok := r.Payload.(jiraColumnHeading); ok && h.Col == col {
			return i
		}
	}
	return 0
}

// jiraCardLines is one card as the Columns view draws it, each line exactly
// width cells and starting with the selection bar's cell: `▌` on the
// selected card of the focused column, else a space. (The List's faint `▏`
// marks a selection in a pane without focus; here the cursor's column IS
// the focused one, so a selected card without focus does not exist.) Line 1
// is the key and its points, line 2 the summary, line 3 who has it and the
// linked pull request -- left out when nobody has it and nothing links it,
// since "unassigned" alone on a line of its own says less than the line
// costs.
//
// Every server value is made one line and printable before it is measured:
// render.Line folds its line breaks, oneLine turns every other control
// character into U+FFFD, and only then does render.Fit count its cells, so
// an escape in a summary can neither reach the terminal nor be measured as
// zero cells wide and push the row past its column.
func jiraCardLines(card JiraCard, ci string, width int, selected, focused bool) []string {
	if width <= 0 {
		return nil
	}
	bar := " "
	if selected && focused {
		bar = "▌"
	}
	line := func(s string) string {
		return bar + padTo(render.Fit(oneLine(render.Line(s)), width-1), width-1)
	}
	head := card.Issue.Key
	if card.Points != "" {
		head += " · " + card.Points
	}
	out := []string{line(head), line(card.Issue.Summary)}
	u := card.Issue.Assignee
	if u == nil && card.PR == nil {
		return out
	}
	who := "unassigned"
	if u != nil && u.DisplayName != "" {
		who = u.DisplayName
	} else if u != nil {
		who = u.ID
	}
	if p := card.PR; p != nil {
		link := []string{fmt.Sprintf("#%d", p.PR.ID)}
		for _, s := range []string{p.Approvals, ci} {
			if s != "" {
				link = append(link, s)
			}
		}
		who += "  " + strings.Join(link, " ")
	}
	return append(out, line(who))
}

// boardColumn is one column as drawn: its heading, and the rows under it,
// each with the card it is (nil for the column's empty row).
type boardColumn struct {
	heading jiraColumnHeading
	items   []boardItem
}

type boardItem struct {
	row  int
	card *JiraCard
}

// boardColumnsOf is the board's columns over the rows on show, each item
// paired with its card in the cached view. Reading the rows rather than the
// view is what keeps a narrowed board's columns to that person's cards.
func (m *model) boardColumnsOf() []boardColumn {
	cards := map[string]*JiraCard{}
	if v, _, ok := m.cache.get(m.listKey); ok {
		if view, ok := v.(JiraBoardView); ok {
			for c := range view.Columns {
				for i := range view.Columns[c].Cards {
					card := &view.Columns[c].Cards[i]
					cards[card.Issue.Key] = card
				}
			}
		}
	}
	var out []boardColumn
	for i, r := range m.list.Rows {
		switch p := r.Payload.(type) {
		case jiraColumnHeading:
			out = append(out, boardColumn{heading: p})
		case jiraColumnEmpty:
			if len(out) > 0 {
				out[len(out)-1].items = append(out[len(out)-1].items, boardItem{row: i})
			}
		case issuePick:
			if len(out) > 0 {
				if card, ok := cards[p.Key]; ok {
					out[len(out)-1].items = append(out[len(out)-1].items, boardItem{row: i, card: card})
				}
			}
		}
	}
	return out
}

// height is how many body rows an item takes.
func (it boardItem) height() int {
	if it.card == nil {
		return 1
	}
	return len(jiraCardLines(*it.card, "", 1, false, false))
}

func itemHeights(items []boardItem) []int {
	out := make([]int, len(items))
	for i, it := range items {
		out[i] = it.height()
	}
	return out
}

// columnWindow is which items a column draws from top in body rows: up to
// end (exclusive), and how many remain below. When they do not all fit, the
// last row is kept for `+N more`, and a card that does not fit whole is not
// drawn at all -- half a card reads as a card with no assignee.
func columnWindow(heights []int, top, body int) (end, more int) {
	fill := func(room int) int {
		used, end := 0, top
		for end < len(heights) && used+heights[end] <= room {
			used += heights[end]
			end++
		}
		return end
	}
	if end = fill(body); end == len(heights) {
		return end, 0
	}
	end = fill(body - 1)
	return end, len(heights) - end
}

// columnTop is a column's first drawn item: the stored one, moved down just
// far enough that the cursor's card is whole on screen (cursor -1 for a
// column without the cursor), and back up while everything from one item
// higher still fits, so a column that grew room does not keep a gap at its
// foot with cards hidden above.
func columnTop(heights []int, cursor, top, body int) int {
	top = clampInt(top, 0, maxInt(0, len(heights)-1))
	if cursor >= 0 && cursor < top {
		top = cursor
	}
	for cursor >= 0 && top < cursor {
		if end, _ := columnWindow(heights, top, body); cursor < end {
			break
		}
		top++
	}
	for top > 0 {
		if _, more := columnWindow(heights, top-1, body); more > 0 {
			break
		}
		top--
	}
	return top
}

// settleBoardCursor keeps the Columns view's cursor on a card (or a column's
// empty row), never a heading, and its column's window over it. It runs from
// selectCurrent, which every cursor move and every reload passes through, so
// a heading the cursor lands on by any route -- a board landing with the
// cursor on row 0, a search match, a pop -- is its column's first card
// before anything reads the row.
func (m *model) settleBoardCursor() {
	m.rememberBoardPlace()
	if !m.onBoardColumns() {
		return
	}
	col, idx := boardCursor(m.list.Rows, m.list.Selected)
	m.list.Selected = boardRowIndex(m.list.Rows, col, idx)
	_, idx = boardCursor(m.list.Rows, m.list.Selected)
	m.rememberBoardPlace()
	ui := m.boardUI(m.current())
	if ui.top == nil {
		ui.top = map[int]int{}
	}
	for _, c := range m.boardColumnsOf() {
		if c.heading.Col == col {
			ui.top[col] = columnTop(itemHeights(c.items), idx, ui.top[col], m.listHeight())
		}
	}
}

// boardSwitched rebuilds a board's rows after its effective view changed --
// `b`, or a resize across the fit -- and puts the cursor back on the card it
// was on (boardRemap). Focus goes to the list: the Columns view has no
// detail pane to hold it, and a List reached by a resize starts where a
// person would look first.
func (m *model) boardSwitched(s *Screen) tea.Cmd {
	// reload rebuilds the rows and restoreBoardPlace, inside it, puts the
	// cursor back on what it rested on.
	reload := m.reload()
	m.focus = focusList
	m.sayBoardRefusal()
	return tea.Batch(reload, m.selectCurrent())
}

// onBoardTabBottom reports whether the screen on show is a board tab's own
// screen: the bottom of its tab's stack, where Esc has nowhere to go and `?`
// carries the board's notes, as a dashboard's does.
func (m *model) onBoardTabBottom() bool {
	s := m.current()
	return s != nil && s.jiraBoard != nil && len(m.stack) == 1 && m.hasTabs() && !m.onOverview()
}

// sayBoardRefusal puts decision 13's status up when the board on show is a
// chosen Columns view drawn as the List: on `b`, on a resize, and on
// arriving at it by a pop or a tab switch, whose own status would otherwise
// say nothing of why the columns are not there.
func (m *model) sayBoardRefusal() {
	s := m.current()
	if s == nil || s.jiraBoard == nil || m.onOverview() {
		return
	}
	if _, refused := m.boardViewOf(s); refused {
		m.status = fmt.Sprintf("columns need %d cells -- showing the list", boardColumnsNeed(m.boardColumnCount(s)))
	}
}

// boardPlace is where a board screen's cursor last rested: the payload of
// that row -- a card, a heading, a column's empty row -- and its column.
//
// A row index is not enough to come back to. The two views draw different
// rows (a fold drops cards from the List only), the view is re-derived at
// every size, and the choice is shared by every screen showing the board, so
// a pop's mark or a tab's saved index can be an index into rows that are no
// longer drawn: Esc after a resize across the fit landed on another card.
// The place is what reload restores by (restoreBoardPlace), whatever moved
// the rows underneath it.
type boardPlace struct {
	set  bool
	pick any
	col  int
}

// boardPick reports whether a row payload is one of a board's own: a card,
// a heading or a column's empty row. Anything else -- the "loading" row, an
// error -- is not a place, and is neither remembered nor restored to.
func boardPick(p any) bool {
	switch p.(type) {
	case issuePick, jiraColumnHeading, jiraColumnEmpty:
		return true
	}
	return false
}

// rememberBoardPlace records the board screen on show's cursor, from
// selectCurrent, which every move passes through.
func (m *model) rememberBoardPlace() {
	s := m.current()
	if s == nil || s.boardAt == nil || m.onOverview() {
		return
	}
	if p := m.list.current(); boardPick(p) {
		col, _ := boardCursor(m.list.Rows, m.list.Selected)
		*s.boardAt = boardPlace{set: true, pick: p, col: col}
	}
}

// restoreBoardPlace is reload's half: with a board's rows rebuilt, a cursor
// not on the row it last rested on is put back on it (boardRemap), and a
// board drawn as Columns never leaves focus on a detail pane it does not
// draw. Rows that are no board's yet (a refresh's "loading") are left alone,
// so the place survives until the board lands again.
func (m *model) restoreBoardPlace(s *Screen) {
	if s == nil || s.boardAt == nil || !s.boardAt.set || m.onOverview() {
		return
	}
	loaded := false
	for _, r := range m.list.Rows {
		if _, ok := r.Payload.(jiraColumnHeading); ok {
			loaded = true
			break
		}
	}
	if !loaded {
		return
	}
	v, _ := m.boardViewOf(s)
	if !samePick(m.list.current(), s.boardAt.pick) {
		m.list.Selected = boardRemap(m.list.Rows, s.boardAt.pick, s.boardAt.col, v)
	}
	if v == boardColumns && m.focus == focusText {
		m.focus = focusList
	}
}

// samePick compares two board payloads without == on an interface whose
// dynamic type might not be comparable.
func samePick(a, b any) bool {
	switch a := a.(type) {
	case issuePick:
		b, ok := b.(issuePick)
		return ok && a == b
	case jiraColumnHeading:
		b, ok := b.(jiraColumnHeading)
		return ok && a == b
	case jiraColumnEmpty:
		b, ok := b.(jiraColumnEmpty)
		return ok && a == b
	}
	return false
}

// boardResized is the WindowSizeMsg arm's half for a board on show: the
// view re-derived at the new size from the one drawn at the old, and the
// cursor's column window kept over it either way.
func (m *model) boardResized(before boardView, wasBoard bool) (tea.Cmd, bool) {
	s := m.current()
	if !wasBoard || s == nil || s.jiraBoard == nil || m.onOverview() {
		return nil, false
	}
	if after, _ := m.boardViewOf(s); after != before {
		return m.boardSwitched(s), true
	}
	m.settleBoardCursor()
	return nil, false
}

// The status lines the Columns view's own keys leave.
const columnsNoPane = "the column view has no detail pane -- b for the list"

// jiraBoardKeyFor is a board screen's own keys, asked before handleKey's
// switch: `b` and `F` in either view, every write key refused in either, and
// in Columns the arrows, Tab, the within-column moves and `?`. Everything
// else is false, and works as everywhere -- h/l switch tabs, r/R, /, o, Y,
// i, q, 0-3, and `f`, which pickAssignee answers for a board.
//
// The arrows are matched by keystroke, not by name, because the keymap
// names → "enter" and ← "back": in the List they still drill in and go back,
// and only Columns gives them the meaning a row of columns asks for.
func (m *model) jiraBoardKeyFor(name string, msg tea.KeyMsg) (tea.Cmd, bool) {
	s := m.current()
	if s == nil || s.jiraBoard == nil || m.onOverview() {
		return nil, false
	}
	// No write on a board view, in either: a board is for looking, and a
	// card's own screen (Enter) is where it is acted on, with the writes
	// every issue screen has. Refused before anything else, so a write key
	// can neither open a modal nor fall through to the write hint.
	if name == "" && actionFor(msg) != nil {
		m.status = boardForLooking
		return nil, true
	}
	// `?` is not the board's: it is one screen on every view (toggleHelp),
	// the Columns included, which has no detail pane to put it in.
	if name == "quick-filter" {
		return m.quickFilter(s), true
	}
	if name == "board-view" {
		ui := m.boardUI(s)
		cur, _ := m.boardViewOf(s)
		if ui.chosen {
			// The choice flips, not the drawn view: a chosen Columns drawn
			// as the List because it does not fit would otherwise flip to
			// Columns again and never let the List be chosen.
			cur = ui.view
		}
		ui.chosen = true
		ui.view = boardColumns
		if cur == boardColumns {
			ui.view = boardList
		}
		return m.boardSwitched(s), true
	}
	if !m.onBoardColumns() {
		return nil, false
	}
	key := msg.String()
	col, idx := boardCursor(m.list.Rows, m.list.Selected)
	move := func(c, i int) (tea.Cmd, bool) {
		m.list.Selected = boardRowIndex(m.list.Rows, c, i)
		return m.selectCurrent(), true
	}
	switch {
	case key == "left" || name == "backtab":
		if col == 0 {
			return nil, true
		}
		return move(col-1, idx)
	case key == "right" || name == "tab":
		if col >= len(m.boardColumnsOf())-1 {
			return nil, true
		}
		return move(col+1, idx)
	}
	// Half a page is half the column's body in cards, at three rows a card,
	// so Ctrl-D moves about as far down a column as it would down a list.
	half := maxInt(1, m.listHeight()/6)
	switch name {
	case "down":
		return move(col, idx+1)
	case "up":
		return move(col, maxInt(0, idx-1))
	case "top":
		return move(col, 0)
	case "bottom":
		return move(col, 1<<30)
	case "halfdown":
		return move(col, idx+half)
	case "halfup":
		return move(col, maxInt(0, idx-half))
	case "enter":
		// A card's own screen; nothing on a column's empty row. Never a
		// fold: a heading is not a place the Columns cursor rests.
		if p, ok := m.list.current().(issuePick); ok && s.onEnter != nil {
			return s.onEnter(p), true
		}
		return nil, true
	case "preview":
		m.status = columnsNoPane
		return nil, true
	}
	return nil, false
}

// jiraBoardColumnsView is View on a board drawn as Columns: the tab row, the
// header row, one framed pane per column, the overlay and the status row --
// exactly frameHeight() rows of frameWidth() cells, as every frame is.
func (m *model) jiraBoardColumnsView() string {
	width, total := m.frameWidth(), m.frameHeight()
	overlay := m.overlayRows(width)
	rows := make([]string, 0, total)
	if m.tabRows() > 0 {
		rows = append(rows, m.tabBarRow(width))
	}
	s := m.current()
	rows = append(rows, m.style("heading").Render(padTo(render.Fit(s.header(width), width), width)))

	body := m.listHeight()
	paneH := body + m.frameRows()
	cols := m.boardColumnsOf()
	curCol, curIdx := boardCursor(m.list.Rows, m.list.Selected)
	var ui *jiraBoardUI
	if s.jiraBoard != nil {
		ui = m.jb[jiraBoardUIKey(s.org, s.jiraBoard.Ref.ID)]
	}
	area := make([]string, paneH)
	n := len(cols)
	for i, c := range cols {
		w := width / n
		if i < width%n {
			w++
		}
		focused := c.heading.Col == curCol
		cursor := -1
		if focused {
			cursor = curIdx
		}
		top := 0
		if ui != nil {
			top = ui.top[c.heading.Col]
		}
		// Clamped here as well as on each key, as the Overview's windows
		// are: View cannot keep what it works out, and a refetch that
		// shortened a column can leave the stored top past its end.
		heights := itemHeights(c.items)
		top = columnTop(heights, cursor, top, body)
		lines := m.columnBody(s, c.items, top, cursor, focused, body, m.frameInner(w))
		pane := m.framedPaneCount(render.Line(c.heading.Name), fmt.Sprintf("%d", c.heading.N), "", lines, w, paneH, focused)
		for y, l := range pane {
			if y < len(area) {
				area[y] += l
			}
		}
	}
	for _, a := range area {
		rows = append(rows, fitStyled(a, width))
	}
	rows = append(rows, overlay...)
	rows = append(rows, m.statusRow(width))
	for len(rows) < total {
		rows = append(rows, padTo("", width))
	}
	if len(rows) > total {
		rows = rows[:total]
	}
	return strings.Join(rows, "\n")
}

// columnBody is one column's body rows: its cards from top, as many as fit
// whole, then a dim `+N more` when any remain below.
func (m *model) columnBody(s *Screen, items []boardItem, top, cursor int, focused bool, body, inner int) []string {
	out := make([]string, 0, body)
	end, more := columnWindow(itemHeights(items), top, body)
	for i := top; i < end; i++ {
		it := items[i]
		selected := i == cursor
		barStyle := m.style("accent")
		if !focused {
			barStyle = m.style("frame")
		}
		if it.card == nil {
			bar := " "
			if selected {
				bar = "▌"
			}
			out = append(out, barStyle.Render(bar)+m.fade(m.style("dim"), focused).Render(padTo(render.Fit("nothing here", inner-1), maxInt(0, inner-1))))
			continue
		}
		ci := cardCI(m.cache, s.org, it.card.PR)
		for j, l := range jiraCardLines(*it.card, ci, inner, selected, focused) {
			style := m.list.styleAt(it.row)
			if j == 2 {
				style = "dim"
			}
			bar, rest := splitBar(l)
			out = append(out, barStyle.Render(bar)+m.fade(m.style(style), focused).Render(rest))
		}
	}
	if more > 0 {
		out = append(out, m.fade(m.style("dim"), focused).Render(padTo(fmt.Sprintf(" +%d more", more), inner)))
	}
	return out
}

// splitBar is a card line's bar cell and the rest, so each is styled apart.
func splitBar(l string) (bar, rest string) {
	for i := range l {
		if i > 0 {
			return l[:i], l[i:]
		}
	}
	return l, ""
}
