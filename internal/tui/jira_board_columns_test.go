package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// The board's Columns view (Plan 4, Task 6): each column a framed pane of
// cards, the arrows and Tab moving across them, `b` switching to the List and
// remembered per board, and the 18-cell rule deciding which view opens.

// columnsSession opens Board One's tab, which at these sizes opens in Columns.
func columnsSession(t *testing.T, opts Options, w, h int) *session {
	t.Helper()
	s := newSession(t, opts, w, h)
	s.press("l")
	return s
}

// arrow sends a cursor key the harness's keyMsg has no name for.
func arrow(s *session, k tea.KeyType) {
	s.t.Helper()
	s.send(tea.KeyMsg{Type: k})
}

// selectedCard is the card under the cursor, "" on anything else.
func selectedCard(s *session) string {
	p, _ := s.m.list.current().(issuePick)
	return p.Key
}

// columnAt is the cursor's (column, card) on the board.
func columnAt(s *session) (int, int) {
	return boardCursor(s.m.list.Rows, s.m.list.Selected)
}

// fourColumnFixture is the fixture with a Review column of three cards
// between In Progress and Done: 4 columns, which do not fit at 60 cells.
func fourColumnFixture() JiraBoardView {
	v := boardViewFixture()
	review := JiraColumn{Name: "Review", Cards: []JiraCard{
		boardCard("SYN-14", boardPat), boardCard("SYN-15", boardSam), boardCard("SYN-16", boardPat),
	}}
	v.Columns = []JiraColumn{v.Columns[0], v.Columns[1], review, v.Columns[2]}
	return v
}

func TestTheBoardColumnsLookLikeThis(t *testing.T) {
	for _, size := range [][2]int{{60, 16}, {100, 30}, {160, 45}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			opts, _, _ := boardListDash(t)
			s := columnsSession(t, opts, size[0], size[1])
			if !s.m.onBoardColumns() {
				t.Fatalf("Board One opened in the List at %dx%d", size[0], size[1])
			}
			sc := s.screen()
			sc.assertWellFormed(t, size[0], size[1])
			if row := sc.row(1); !strings.Contains(row, "Board One · Sprint 7") {
				t.Errorf("row 1 is %q, want the board's header row", row)
			}
			for _, title := range []string{"To Do 4", "In Progress 2", "Done 7"} {
				if !strings.Contains(sc.row(2), title) {
					t.Errorf("the columns' title row %q does not carry %q", sc.row(2), title)
				}
			}
			if size == [2]int{60, 16} && !sc.contains("+4 more") {
				t.Errorf("at 60x16 Done should end in +4 more:\n%s", sc)
			}
			sc.assertMatchesGolden(t, fmt.Sprintf("jira-board-columns-%dx%d", size[0], size[1]))
		})
	}
}

func TestTheViewOpensInColumnsOnlyWhenEveryColumnFits(t *testing.T) {
	for _, tc := range []struct {
		n, width int
		sides    bool
		want     bool
	}{
		{3, 60, false, true},
		{4, 60, false, false},
		{5, 100, true, false},
		{4, 100, true, true},
		{0, 100, true, false},
	} {
		if got := boardColumnsFit(tc.n, tc.width, tc.sides); got != tc.want {
			t.Errorf("boardColumnsFit(%d, %d, %v) = %v, want %v", tc.n, tc.width, tc.sides, got, tc.want)
		}
	}
	opts, seam, _ := boardListDash(t)
	seam.view = fourColumnFixture()
	s := columnsSession(t, opts, 60, 16)
	if s.m.onBoardColumns() {
		t.Error("four columns at 60 cells opened in Columns")
	}
	if v, refused := s.m.boardViewOf(s.m.current()); v != boardList || refused {
		t.Errorf("an unchosen view that does not fit is %v (refused %v), want the List, unrefused", v, refused)
	}
}

func TestArrowsMoveBetweenColumnsAndCardsAndHLStillSwitchTabs(t *testing.T) {
	opts, _, _ := boardListDash(t)
	opts.Sections = append(opts.Sections, mineSection)
	s := columnsSession(t, opts, 100, 30)
	if c, i := columnAt(s); c != 0 || i != 0 || selectedCard(s) != "SYN-1" {
		t.Fatalf("the board opened on column %d card %d (%q), want column 0 card 0, SYN-1", c, i, selectedCard(s))
	}
	arrow(s, tea.KeyRight)
	if c, i := columnAt(s); c != 1 || i != 0 || selectedCard(s) != "SYN-5" {
		t.Errorf("right: column %d card %d (%q), want column 1 card 0", c, i, selectedCard(s))
	}
	arrow(s, tea.KeyDown)
	if c, i := columnAt(s); c != 1 || i != 1 || selectedCard(s) != "SYN-6" {
		t.Errorf("down: column %d card %d (%q), want column 1 card 1", c, i, selectedCard(s))
	}
	arrow(s, tea.KeyLeft)
	if c, i := columnAt(s); c != 0 || i != 1 || selectedCard(s) != "SYN-2" {
		t.Errorf("left: column %d card %d (%q), want column 0 card 1", c, i, selectedCard(s))
	}
	if s.m.current().Name != "jira-board" {
		t.Fatalf("left left the board for %q", s.m.current().Name)
	}
	arrow(s, tea.KeyLeft) // the first column: no wrap
	if c, _ := columnAt(s); c != 0 {
		t.Errorf("left on the first column moved to column %d", c)
	}
	s.press("l")
	if s.m.activeTab != 2 {
		t.Fatalf("l on a Columns board went to tab %d, want the next tab", s.m.activeTab)
	}
	s.press("h")
	if c, i := columnAt(s); s.m.activeTab != 1 || c != 0 || i != 1 || selectedCard(s) != "SYN-2" {
		t.Errorf("h came back to tab %d, column %d card %d (%q); want Board One on column 0 card 1", s.m.activeTab, c, i, selectedCard(s))
	}
}

func TestTabMovesBetweenColumnsToo(t *testing.T) {
	opts, _, _ := boardListDash(t)
	s := columnsSession(t, opts, 100, 30)
	s.press("tab")
	if c, _ := columnAt(s); c != 1 {
		t.Errorf("tab: column %d, want 1", c)
	}
	s.press("tab", "tab")
	if c, _ := columnAt(s); c != 2 {
		t.Errorf("tab past the last column: column %d, want 2, no wrap", c)
	}
	s.press("shift+tab")
	if c, _ := columnAt(s); c != 1 {
		t.Errorf("shift+tab: column %d, want 1", c)
	}
	if s.m.focus != focusList {
		t.Error("tab on a Columns board moved focus to a detail pane it does not draw")
	}
}

func TestTheCursorScrollsAColumnAndPlusNMoreCounts(t *testing.T) {
	opts, _, _ := boardListDash(t)
	s := columnsSession(t, opts, 60, 16)
	if !s.screen().contains("+4 more") {
		t.Fatalf("Done's seven cards should show three and +4 more:\n%s", s.screen())
	}
	arrow(s, tea.KeyRight)
	arrow(s, tea.KeyRight)
	s.press("G")
	if selectedCard(s) != "SYN-13" {
		t.Fatalf("G in Done is on %q, want SYN-13", selectedCard(s))
	}
	sc := s.screen()
	sc.assertWellFormed(t, 60, 16)
	if !sc.contains("SYN-13") {
		t.Errorf("the last card is not on screen after G:\n%s", sc)
	}
	ui := s.m.jb[jiraBoardUIKey("", 1)]
	if ui == nil || ui.top[2] <= 0 {
		t.Errorf("Done's top did not move: %+v", ui)
	}
	if sc.contains("SYN-7 ") {
		t.Errorf("a card scrolled off the top is still drawn:\n%s", sc)
	}
	s.press("g")
	if selectedCard(s) != "SYN-7" || !s.screen().contains("SYN-7") || ui.top[2] != 0 {
		t.Errorf("g did not bring Done back to its top: on %q, top %d", selectedCard(s), ui.top[2])
	}
}

func TestBTogglesTheViewKeepsTheCardAndIsRememberedForTheBoard(t *testing.T) {
	opts, _, _ := boardListDash(t)
	two := JiraBoardSection(JiraBoardRef{ID: 2, Name: "Board Two", Type: "kanban"}, "")
	opts.Sections = append(opts.Sections, two)
	s := columnsSession(t, opts, 100, 30)
	arrow(s, tea.KeyRight)
	arrow(s, tea.KeyDown)
	if selectedCard(s) != "SYN-6" {
		t.Fatalf("setup: on %q, want SYN-6", selectedCard(s))
	}
	s.press("b")
	if s.m.onBoardColumns() {
		t.Fatal("b left the board in Columns")
	}
	if selectedCard(s) != "SYN-6" {
		t.Errorf("b moved the cursor to %#v, want SYN-6", s.m.list.current())
	}
	if !s.screen().contains("In Progress (2)") {
		t.Errorf("the List does not draw its headings:\n%s", s.screen())
	}
	s.press("h", "l")
	if s.m.onBoardColumns() || selectedCard(s) != "SYN-6" {
		t.Errorf("after a tab switch the board is in Columns %v, on %q; want the List, on SYN-6", s.m.onBoardColumns(), selectedCard(s))
	}
	s.press("l")
	if s.m.current().jiraBoard.Ref.ID != 2 || !s.m.onBoardColumns() {
		t.Errorf("Board Two took Board One's choice: columns %v", s.m.onBoardColumns())
	}
	s.press("h")
	s.press("b")
	if !s.m.onBoardColumns() || selectedCard(s) != "SYN-6" {
		t.Errorf("b back: columns %v, on %q; want Columns on SYN-6", s.m.onBoardColumns(), selectedCard(s))
	}
}

func TestBOnAHeadingLandsOnItsColumn(t *testing.T) {
	opts, _, _ := boardListDash(t)
	s := columnsSession(t, opts, 100, 30)
	s.press("b")
	s.cursorTo(func(p any) bool { h, ok := p.(jiraColumnHeading); return ok && h.Col == 2 })
	s.press("b")
	if c, i := columnAt(s); c != 2 || i != 0 || selectedCard(s) != "SYN-7" {
		t.Errorf("b on Done's heading: column %d card %d (%q), want Done's first card", c, i, selectedCard(s))
	}
}

func TestAResizeAcrossTheFitKeepsTheCard(t *testing.T) {
	opts, seam, _ := boardListDash(t)
	seam.view = fourColumnFixture()
	s := columnsSession(t, opts, 100, 30)
	arrow(s, tea.KeyRight)
	arrow(s, tea.KeyRight)
	arrow(s, tea.KeyDown)
	arrow(s, tea.KeyDown)
	if c, i := columnAt(s); c != 2 || i != 2 || selectedCard(s) != "SYN-16" {
		t.Fatalf("setup: column %d card %d (%q), want the third card of column 2", c, i, selectedCard(s))
	}
	s.screen().assertWellFormed(t, 100, 30)
	s.send(tea.WindowSizeMsg{Width: 60, Height: 16})
	if s.m.onBoardColumns() {
		t.Fatal("four columns at 60 cells are still drawn as Columns")
	}
	if selectedCard(s) != "SYN-16" || s.m.focus != focusList {
		t.Errorf("at 60x16 on %#v, focus %v; want SYN-16, the list", s.m.list.current(), s.m.focus)
	}
	s.screen().assertWellFormed(t, 60, 16)
	if strings.Contains(s.m.status, "columns need") {
		t.Errorf("an unchosen view said it was refused: %q", s.m.status)
	}
	// Fold To Do in the List, so the List's rows and the Columns' differ by
	// its four cards and only a remap by key can keep SYN-16.
	s.press("g", "enter")
	s.cursorTo(isCard("SYN-16"))
	s.send(tea.WindowSizeMsg{Width: 100, Height: 30})
	if !s.m.onBoardColumns() {
		t.Fatal("back at 100x30 the unchosen view did not return to Columns")
	}
	if c, i := columnAt(s); c != 2 || i != 2 || selectedCard(s) != "SYN-16" || s.m.focus != focusList {
		t.Errorf("back at 100x30: column %d card %d (%q), focus %v", c, i, selectedCard(s), s.m.focus)
	}
	s.screen().assertWellFormed(t, 100, 30)
}

func TestAResizeWithTheDetailFocusedPutsFocusOnTheList(t *testing.T) {
	opts, seam, _ := boardListDash(t)
	seam.view = fourColumnFixture()
	s := columnsSession(t, opts, 60, 16) // the List: four columns do not fit
	s.cursorTo(isCard("SYN-16"))
	s.press("tab")
	if s.m.focus != focusText {
		t.Fatal("setup: tab did not focus the detail")
	}
	s.send(tea.WindowSizeMsg{Width: 100, Height: 30})
	if !s.m.onBoardColumns() || s.m.focus != focusList || selectedCard(s) != "SYN-16" {
		t.Errorf("columns %v, focus %v, on %q; want Columns, the list, SYN-16", s.m.onBoardColumns(), s.m.focus, selectedCard(s))
	}
}

func TestAChosenColumnsViewThatNoLongerFitsDrawsTheList(t *testing.T) {
	opts, seam, _ := boardListDash(t)
	seam.view = fourColumnFixture()
	s := columnsSession(t, opts, 100, 30)
	s.press("b", "b") // List, then Columns again: now chosen
	ui := s.m.jb[jiraBoardUIKey("", 1)]
	if !s.m.onBoardColumns() || ui == nil || !ui.chosen || ui.view != boardColumns {
		t.Fatalf("setup: columns %v, ui %+v", s.m.onBoardColumns(), ui)
	}
	s.send(tea.WindowSizeMsg{Width: 60, Height: 16})
	if s.m.onBoardColumns() {
		t.Fatal("a chosen Columns view that does not fit is still drawn as Columns")
	}
	if v, refused := s.m.boardViewOf(s.m.current()); v != boardList || !refused {
		t.Errorf("boardViewOf = %v, refused %v; want the List, refused", v, refused)
	}
	if want := "columns need 76 cells -- showing the list"; s.m.status != want {
		t.Errorf("the status is %q, want %q", s.m.status, want)
	}
	s.screen().assertWellFormed(t, 60, 16)
	if !ui.chosen || ui.view != boardColumns {
		t.Errorf("the refusal dropped the choice: %+v", ui)
	}
	s.send(tea.WindowSizeMsg{Width: 100, Height: 30})
	if !s.m.onBoardColumns() {
		t.Error("the chosen Columns view did not come back when it fitted again")
	}
}

func TestBToAColumnsViewThatDoesNotFitSaysSo(t *testing.T) {
	opts, seam, _ := boardListDash(t)
	seam.view = fourColumnFixture()
	s := columnsSession(t, opts, 60, 16)
	s.press("b")
	if s.m.onBoardColumns() {
		t.Fatal("b drew four columns at 60 cells")
	}
	if !strings.Contains(s.m.status, "columns need 76 cells") {
		t.Errorf("the status is %q, want it to say what the columns need", s.m.status)
	}
	s.press("b")
	if ui := s.m.jb[jiraBoardUIKey("", 1)]; !ui.chosen || ui.view != boardList {
		t.Errorf("b again should choose the List: %+v", ui)
	}
}

// The need is the narrowest terminal the columns fit in: n*19 below the width
// where panes get side borders, and n*21 at and above it, since n*19 there
// would name a width the columns still do not fit at.
func TestTheColumnsNeedIsAWidthTheyFitAt(t *testing.T) {
	for n := 1; n <= 9; n++ {
		w := boardColumnsNeed(n)
		if !boardColumnsFit(n, w, w >= framedMinWidth) {
			t.Errorf("%d columns need %d cells, but do not fit there", n, w)
		}
		if boardColumnsFit(n, w-1, w-1 >= framedMinWidth) {
			t.Errorf("%d columns need %d cells, but fit at %d", n, w, w-1)
		}
	}
	if boardColumnsNeed(4) != 76 {
		t.Errorf("4 columns need %d, want 76", boardColumnsNeed(4))
	}
}

func TestServerTextCannotBendACard(t *testing.T) {
	long := strings.Repeat("x", 300)
	name := strings.Repeat("N", 80)
	for _, size := range [][2]int{{60, 16}, {100, 30}, {160, 45}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			opts, seam, _ := boardListDash(t)
			sec := JiraBoardSection(JiraBoardRef{ID: 1, Name: name, Type: "scrum"}, "")
			opts.Sections = []config.Section{OverviewSection(), sec}
			v := boardViewFixture()
			v.Board.Name = name
			v.Columns[0].Name = "To\x1b[2J Do\n"
			card := &v.Columns[0].Cards[0]
			card.Issue.Summary = "\x1b[31mred\x1b[0m" + long + "漢字"
			card.Points = "3\x1b]0;x\x07"
			card.Issue.Assignee = &tracker.User{ID: "p", DisplayName: "Pat\x1b[1m 漢字 Sample"}
			seam.view = v
			s := columnsSession(t, opts, size[0], size[1])
			if !s.m.onBoardColumns() {
				t.Fatal("setup: not on Columns")
			}
			if raw := s.m.View(); strings.Contains(raw, "\x1b") || strings.Contains(raw, "\x07") {
				t.Errorf("an escape from the server reached the frame:\n%q", raw)
			}
			s.screen().assertWellFormed(t, size[0], size[1])
			colourOn(s)
			raw := s.m.View()
			for _, bad := range []string{"\x1b[31m", "\x1b[2J", "\x1b]0;", "\x07", "\x1b[1m Pat"} {
				if strings.Contains(raw, bad) {
					t.Errorf("in colour, %q from the server reached the frame", bad)
				}
			}
			for i, row := range strings.Split(raw, "\n") {
				if n := render.Width(ansi.ReplaceAllString(row, "")); n != size[0] {
					t.Errorf("in colour row %d is %d cells wide, want %d", i, n, size[0])
				}
			}
		})
	}
}

func TestEnterOnACardDrillsAndEscReturnsToThatCard(t *testing.T) {
	opts, _, _ := boardListDash(t)
	s := columnsSession(t, opts, 100, 30)
	arrow(s, tea.KeyRight)
	s.press("enter")
	if cur := s.m.current(); cur.Name != "issue" {
		t.Fatalf("Enter on SYN-5 opened %q", cur.Name)
	}
	s.press("esc")
	if !s.m.onBoardColumns() || selectedCard(s) != "SYN-5" {
		t.Errorf("Esc came back to columns %v on %q, want Columns on SYN-5", s.m.onBoardColumns(), selectedCard(s))
	}
	if c, i := columnAt(s); c != 1 || i != 0 {
		t.Errorf("Esc came back to column %d card %d", c, i)
	}
}

func TestEnterOnAnEmptyColumnDoesNothing(t *testing.T) {
	opts, seam, _ := boardListDash(t)
	v := boardViewFixture()
	v.Columns[1].Cards = nil
	seam.view = v
	s := columnsSession(t, opts, 100, 30)
	arrow(s, tea.KeyRight)
	if _, empty := s.m.list.current().(jiraColumnEmpty); !empty {
		t.Fatalf("right onto an empty column is on %#v", s.m.list.current())
	}
	if !s.screen().contains("nothing here") {
		t.Errorf("the empty column does not say so:\n%s", s.screen())
	}
	s.press("enter")
	if s.m.current().Name != "jira-board" {
		t.Errorf("Enter on an empty column opened %q", s.m.current().Name)
	}
}

func TestPInTheColumnViewSaysThereIsNoPane(t *testing.T) {
	opts, _, _ := boardListDash(t)
	s := columnsSession(t, opts, 100, 30)
	s.press("p")
	if want := "the column view has no detail pane -- b for the list"; s.m.status != want {
		t.Errorf("p says %q, want %q", s.m.status, want)
	}
	if s.m.previewHidden {
		t.Error("p in the column view hid the List's detail pane")
	}
}

func TestTheColumnViewNeverReadsACardsCI(t *testing.T) {
	opts, _, ci := boardListDash(t)
	s := columnsSession(t, opts, 100, 30)
	arrow(s, tea.KeyRight) // SYN-5, the linked card
	arrow(s, tea.KeyDown)
	arrow(s, tea.KeyUp)
	if ci.calls != 0 {
		t.Errorf("the column view read a card's CI %d times; a card draws CI only from cache", ci.calls)
	}
	s.press("b")
	if ci.calls != 1 {
		t.Errorf("the List's detail read the CI %d times, want 1", ci.calls)
	}
}

func TestTheColumnsStatusRowNamesItsKeys(t *testing.T) {
	opts, _, _ := boardListDash(t)
	// F is offered only where a quick filter can exist: with a seam, on a
	// server that has not said it serves none.
	opts.JiraQuickFilters = (&qfSeam{filters: boardFilters}).read
	s := columnsSession(t, opts, 160, 45)
	want := "q quit  ←/→ column  j/k card  Enter open  b list  f person  F filter  h/l tab  r refresh"
	if row := s.screen().row(44); !strings.Contains(row, want) {
		t.Errorf("the status row is %q, want it to carry %q", row, want)
	}
	s.press("b")
	if row := s.screen().row(44); !strings.Contains(row, "b columns") {
		t.Errorf("the List's status row is %q, want it to offer b columns", row)
	}
}

func TestTheHelpFromTheColumnViewIsAScreen(t *testing.T) {
	opts, _, _ := boardListDash(t)
	s := columnsSession(t, opts, 100, 30)
	s.press("?")
	if s.m.current().Name != "help" || !strings.Contains(strings.Join(s.m.text.Lines, "\n"), "board: columns or list") {
		t.Errorf("? from the column view: on %q\n%s", s.m.current().Name, s.screen())
	}
	s.press("esc")
	if !s.m.onBoardColumns() {
		t.Error("Esc from the help did not come back to the columns")
	}
}

func TestBoardCursorAndRowIndexAreInverse(t *testing.T) {
	rows := jiraBoardRows(boardViewFixture(), nil)
	for i, r := range rows {
		col, idx := boardCursor(rows, i)
		j := boardRowIndex(rows, col, idx)
		if _, heading := r.Payload.(jiraColumnHeading); heading {
			if _, card := rows[j].Payload.(issuePick); !card || j != i+1 {
				t.Errorf("row %d (a heading) maps to row %d, want its first card", i, j)
			}
			continue
		}
		if j != i {
			t.Errorf("row %d maps to (%d, %d) and back to %d", i, col, idx, j)
		}
	}
	// idx clamps to the column's last card.
	if j := boardRowIndex(rows, 1, 9); rows[j].Payload != (issuePick{Key: "SYN-6"}) {
		t.Errorf("boardRowIndex(1, 9) is %#v, want In Progress's last card", rows[j].Payload)
	}
}

func TestACardIsTwoOrThreeLines(t *testing.T) {
	v := boardViewFixture()
	linked := v.Columns[1].Cards[0]
	lines := jiraCardLines(linked, "passed", 40, true, true)
	want := []string{"▌SYN-5", "▌Summary of SYN-5", "▌Pat Sample  #12 1/2 ✓ passed"}
	if len(lines) != 3 {
		t.Fatalf("a linked card is %d lines: %q", len(lines), lines)
	}
	for i, l := range lines {
		if render.Width(l) != 40 {
			t.Errorf("line %d is %d cells, want 40: %q", i, render.Width(l), l)
		}
		if got := strings.TrimRight(l, " "); got != want[i] {
			t.Errorf("line %d is %q, want %q", i, got, want[i])
		}
	}
	cut := jiraCardLines(linked, "passed", 12, true, true)
	if render.Width(cut[1]) != 12 || !strings.HasSuffix(cut[1], "…") {
		t.Errorf("a summary too long for the column is %q, want it cut to 12 cells with an ellipsis", cut[1])
	}
	pointed := jiraCardLines(v.Columns[0].Cards[0], "", 30, false, true)
	if !strings.HasPrefix(pointed[0], " SYN-1 · 3") {
		t.Errorf("a pointed card's first line is %q", pointed[0])
	}
	bare := v.Columns[0].Cards[2] // SYN-3: unassigned, unlinked
	if got := jiraCardLines(bare, "", 30, false, false); len(got) != 2 {
		t.Errorf("an unassigned, unlinked card is %d lines: %q", len(got), got)
	}
	unassignedLinked := linked
	unassignedLinked.Issue.Assignee = nil
	if got := jiraCardLines(unassignedLinked, "", 40, false, false); len(got) != 3 || !strings.HasPrefix(got[2], " unassigned  #12") {
		t.Errorf("an unassigned, linked card's last line is %q", got)
	}
	// The cursor's column is the focused one, so there is no faint bar: a
	// card is marked only where the cursor is.
	if got := jiraCardLines(linked, "", 24, true, false); !strings.HasPrefix(got[0], " ") {
		t.Errorf("a selected card in a column without focus starts %q", got[0])
	}
}

// The carried tab-row defect (Task 4): a board's name is server text, and
// the tab row drew it raw.
func TestAnEscapeInABoardNameNeverReachesTheTabRow(t *testing.T) {
	opts, seam, _ := boardListDash(t)
	evil := JiraBoardSection(JiraBoardRef{ID: 1, Name: "Bo\x1b[31mard\x07 One", Type: "scrum"}, "")
	inactive := JiraBoardSection(JiraBoardRef{ID: 2, Name: "Two\x1b]0;x\x07\nBoard", Type: "scrum"}, "")
	opts.Sections = []config.Section{OverviewSection(), evil, inactive}
	seam.view = boardViewFixture()
	for _, colour := range []bool{false, true} {
		for _, w := range []int{60, 100} {
			s := newSession(t, opts, w, 24)
			if colour {
				colourOn(s)
			}
			for _, step := range []string{"", "l", "l"} {
				if step != "" {
					s.press(step)
				}
				raw := s.m.tabBarRow(w)
				for _, bad := range []string{"\x1b[31m", "\x1b]0;", "\x07", "\n"} {
					if strings.Contains(raw, bad) {
						t.Errorf("colour %v, width %d, tab %d: %q reached the tab row %q", colour, w, s.m.activeTab, bad, raw)
					}
				}
				if n := render.Width(ansi.ReplaceAllString(raw, "")); n != w {
					t.Errorf("colour %v, tab %d: the tab row is %d cells, want %d", colour, s.m.activeTab, n, w)
				}
			}
		}
	}
}

func TestALongActiveTabNameKeepsTheRowToTheWidth(t *testing.T) {
	opts, _, _ := boardListDash(t)
	long := JiraBoardSection(JiraBoardRef{ID: 1, Name: strings.Repeat("N", 80), Type: "scrum"}, "")
	opts.Sections = []config.Section{OverviewSection(), long}
	s := newSession(t, opts, 60, 16)
	s.press("l")
	plain := s.m.tabBar(60)
	if render.Width(plain) != 60 {
		t.Errorf("the mono tab row is %d cells, want 60: %q", render.Width(plain), plain)
	}
	if !strings.Contains(plain, "(13)]") || !strings.Contains(plain, "…") {
		t.Errorf("the active tab should be cut with an ellipsis and keep its count and bracket: %q", plain)
	}
	colourOn(s)
	raw := s.m.tabBarRow(60)
	if n := render.Width(ansi.ReplaceAllString(raw, "")); n != 60 {
		t.Errorf("the colour tab row is %d cells, want 60", n)
	}
	if p := sgrParams(raw); !contains(p, "7") {
		t.Errorf("a cut active tab lost its pill: %v", p)
	}
	s.screen().assertWellFormed(t, 60, 16)
}

// An escape is measured as zero cells and drawn as several once it is made
// visible, so a tab row that measured labels before making them printable
// thought an escape-laden name was short, kept it, and cut the active tab
// off the right edge instead.
func TestAnEscapeInATabNameIsMeasuredAsItIsDrawn(t *testing.T) {
	opts, _, _ := boardListDash(t)
	evil := JiraBoardSection(JiraBoardRef{ID: 1, Name: "E" + strings.Repeat("\x1b[31m", 8), Type: "scrum"}, "")
	two := JiraBoardSection(JiraBoardRef{ID: 2, Name: "Board Two", Type: "scrum"}, "")
	opts.Sections = []config.Section{OverviewSection(), evil, two}
	s := newSession(t, opts, 60, 16)
	s.press("l", "l")
	if bar := s.m.tabBar(60); !strings.Contains(bar, "[Board Two (13)]") {
		t.Errorf("the active tab was cut by a name measured short: %q", bar)
	}
}

// Fix round 1: a pop's mark and a tab's saved cursor are row indexes, and the
// rows under them change when the view does. The board screen remembers what
// its cursor rested on, and reload puts it back there.

// foldedAt60 is the 4-column board at 60x16, in the (unchosen) List, with To
// Do folded and the cursor on SYN-16.
func foldedAt60(t *testing.T, extra ...config.Section) *session {
	t.Helper()
	opts, seam, _ := boardListDash(t)
	seam.view = fourColumnFixture()
	opts.Sections = append(opts.Sections, extra...)
	s := columnsSession(t, opts, 60, 16)
	if s.m.onBoardColumns() {
		t.Fatal("setup: four columns at 60 cells opened in Columns")
	}
	s.press("g", "enter")
	s.cursorTo(isCard("SYN-16"))
	return s
}

func TestAPopAfterAResizeAcrossTheFitComesBackToTheCard(t *testing.T) {
	s := foldedAt60(t)
	s.press("enter")
	if s.m.current().Name != "issue" {
		t.Fatalf("setup: Enter opened %q", s.m.current().Name)
	}
	s.send(tea.WindowSizeMsg{Width: 100, Height: 30})
	s.press("esc")
	if !s.m.onBoardColumns() || selectedCard(s) != "SYN-16" || s.m.focus != focusList {
		t.Errorf("Esc after the resize: columns %v, on %#v, focus %v; want Columns on SYN-16, the list",
			s.m.onBoardColumns(), s.m.list.current(), s.m.focus)
	}
	s.screen().assertWellFormed(t, 100, 30)
}

func TestATabSwitchAfterAResizeAcrossTheFitComesBackToTheCard(t *testing.T) {
	s := foldedAt60(t, mineSection)
	s.press("tab") // the detail has focus when the tab is left
	s.press("l")
	s.send(tea.WindowSizeMsg{Width: 100, Height: 30})
	s.press("h")
	if !s.m.onBoardColumns() || selectedCard(s) != "SYN-16" || s.m.focus != focusList {
		t.Errorf("back on the board: columns %v, on %#v, focus %v; want Columns on SYN-16, the list",
			s.m.onBoardColumns(), s.m.list.current(), s.m.focus)
	}
}

// The view choice is the board's, shared by every screen showing it; a `b`
// on one moves the rows under the other's saved cursor.
func TestBOnTheSameBoardElsewhereKeepsThisScreensCard(t *testing.T) {
	opts, seam, _ := boardListDash(t)
	twin := JiraBoardSection(JiraBoardRef{ID: 1, Name: "Board One", Type: "scrum"}, "")
	twin.Title = "Board One again"
	opts.Sections = append(opts.Sections, twin)
	seam.view = fourColumnFixture()
	s := columnsSession(t, opts, 100, 30) // Columns
	s.press("b", "g", "enter")            // the List, To Do folded
	s.cursorTo(isCard("SYN-16"))
	s.press("l") // the same board, on another tab: the List, chosen
	if s.m.onBoardColumns() {
		t.Fatal("setup: the twin did not share the choice")
	}
	s.press("b") // Columns, for both
	s.press("h")
	if !s.m.onBoardColumns() || selectedCard(s) != "SYN-16" {
		t.Errorf("back on the first tab: columns %v, on %#v; want Columns on SYN-16", s.m.onBoardColumns(), s.m.list.current())
	}
}

func TestArrivingAtARefusedColumnsViewSaysWhy(t *testing.T) {
	opts, seam, _ := boardListDash(t)
	seam.view = fourColumnFixture()
	opts.Sections = append(opts.Sections, mineSection)
	s := columnsSession(t, opts, 100, 30)
	s.press("b", "b") // Columns, chosen
	s.press("l")
	s.send(tea.WindowSizeMsg{Width: 60, Height: 16})
	s.press("h")
	if !strings.HasPrefix(s.m.status, "columns need 76 cells") {
		t.Errorf("a tab switch onto a refused board says %q", s.m.status)
	}
	s.cursorTo(isCard("SYN-5"))
	s.press("enter", "esc")
	if !strings.HasPrefix(s.m.status, "columns need 76 cells") {
		t.Errorf("a pop onto a refused board says %q", s.m.status)
	}
}

func TestBOnABoardNotYetLoadedIsNoRefusal(t *testing.T) {
	opts, _, _ := boardListDash(t)
	k := sectionKey(boardOneSection)
	s := newSessionHolding(t, opts, 100, 30, holdKey(k))
	s.press("l", "b", "b") // the List, then Columns: chosen, nothing landed
	if v, refused := s.m.boardViewOf(s.m.current()); v != boardList || refused {
		t.Errorf("an unloaded board is %v, refused %v; want the List, not refused", v, refused)
	}
	if strings.Contains(s.m.status, "columns need") {
		t.Errorf("an unloaded board says %q", s.m.status)
	}
}

func TestAHalfPageMovesHalfAColumnOfCards(t *testing.T) {
	opts, _, _ := boardListDash(t)
	s := columnsSession(t, opts, 100, 30)
	arrow(s, tea.KeyRight)
	arrow(s, tea.KeyRight) // Done, SYN-7
	half := maxInt(1, s.m.listHeight()/6)
	s.press("ctrl+d")
	if _, i := columnAt(s); i != half {
		t.Errorf("Ctrl-D moved to card %d, want %d", i, half)
	}
	s.press("ctrl+d", "ctrl+d", "ctrl+d")
	if selectedCard(s) != "SYN-13" {
		t.Errorf("Ctrl-D past the end is on %q, want the last card", selectedCard(s))
	}
	s.press("ctrl+u")
	if _, i := columnAt(s); i != 6-half {
		t.Errorf("Ctrl-U moved to card %d, want %d", i, 6-half)
	}
	if c, _ := columnAt(s); c != 2 {
		t.Errorf("a half page left the column: %d", c)
	}
}

func TestARefreshKeepsTheCard(t *testing.T) {
	opts, _, _ := boardListDash(t)
	s := columnsSession(t, opts, 100, 30)
	arrow(s, tea.KeyRight)
	arrow(s, tea.KeyDown) // SYN-6
	s.press("r")
	if !s.m.onBoardColumns() || selectedCard(s) != "SYN-6" {
		t.Errorf("after r: columns %v, on %#v; want SYN-6", s.m.onBoardColumns(), s.m.list.current())
	}
}

// A refetch tick re-asks a board tab in place, as it does the Overview's
// reports: the last answer stays on show until the new one lands, so a
// Columns board never flips to the List's "loading" row and a key pressed in
// that gap still acts on the card the cursor was on. A tick while the answer
// is still out asks nothing more, and the 429 budget is the timer's to leave
// alone.
func TestATickReAsksABoardTabInPlaceAndKeepsTheCard(t *testing.T) {
	opts, seam, _ := boardListDash(t)
	k := sectionKey(boardOneSection)
	holding := false
	var held []tea.Msg
	s, _ := refetchSession(t, opts, func(msg tea.Msg) bool {
		if holding && holdKey(k)(msg) {
			held = append(held, msg)
			return true
		}
		return false
	})
	s.send(tea.WindowSizeMsg{Width: 100, Height: 30})
	s.press("l")
	arrow(s, tea.KeyRight)
	arrow(s, tea.KeyDown) // SYN-6
	if !s.m.onBoardColumns() || selectedCard(s) != "SYN-6" {
		t.Fatalf("setup: columns %v, on %#v", s.m.onBoardColumns(), s.m.list.current())
	}
	s.m.throttleTries[k] = 1
	holding = true
	before := len(seam.calls)
	s.send(refetchTickMsg{})
	if got := len(seam.calls) - before; got != 1 {
		t.Fatalf("the tick read the board %d times, want 1", got)
	}
	if !s.m.inflight[k] {
		t.Fatal("the tick's read is not in flight; the test is not testing anything")
	}
	if _, _, ok := s.m.cache.get(k); !ok {
		t.Error("the tick dropped the board's answer instead of keeping it on show")
	}
	if !s.m.onBoardColumns() || selectedCard(s) != "SYN-6" {
		t.Errorf("with the tick's read out: columns %v, on %#v; want Columns on SYN-6", s.m.onBoardColumns(), s.m.list.current())
	}
	if sc := s.screen(); sc.contains("loading") {
		t.Errorf("the board blanked to loading under a tick:\n%s", sc)
	}
	if s.m.throttleTries[k] != 1 {
		t.Errorf("the tick touched the board's 429 budget: %d", s.m.throttleTries[k])
	}
	before = len(seam.calls)
	s.send(refetchTickMsg{})
	if got := len(seam.calls) - before; got != 0 {
		t.Errorf("a tick with the board's read still out read it %d more times", got)
	}
	holding = false
	if len(held) != 1 {
		t.Fatalf("%d board answers held, want 1", len(held))
	}
	s.send(held[0])
	if !s.m.onBoardColumns() || selectedCard(s) != "SYN-6" {
		t.Errorf("after the answer landed: columns %v, on %#v; want Columns on SYN-6", s.m.onBoardColumns(), s.m.list.current())
	}
	// r is a person asking: it still drops, and lands back on the card.
	s.press("r")
	if !s.m.onBoardColumns() || selectedCard(s) != "SYN-6" {
		t.Errorf("after r: columns %v, on %#v", s.m.onBoardColumns(), s.m.list.current())
	}
}
