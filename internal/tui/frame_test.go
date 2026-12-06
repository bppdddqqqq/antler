package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/bppdddqqqq/antler/internal/render"
)

// The frame harness renders under NO_COLOR, so what a golden can see of focus
// is the mono rule: the pane with focus is drawn in heavy box lines and the
// other in light rounded ones. These tests pin that rule, and the shape every
// frame keeps around it, rather than leaving it to a golden nobody reads.

// halves splits a frame row at the panes' boundary. Runes rather than bytes,
// because the box glyphs are three bytes and one cell; the demo's text is
// ASCII, so a rune is a cell here.
func halves(row string, listW int) (string, string) {
	r := []rune(row)
	if len(r) < listW {
		return row, ""
	}
	return string(r[:listW]), string(r[listW:])
}

func issueListWithDetail(t *testing.T, width, height int) *session {
	t.Helper()
	s := newSession(t, demoOptions(t), width, height)
	s.press("1", "enter")
	if len(s.m.stack) < 2 {
		t.Fatalf("setup: 1, enter left %d screens, want an issue list on top of the menu", len(s.m.stack))
	}
	return s
}

func TestTheFocusedPaneIsDrawnHeavyAndTheOtherLightInMono(t *testing.T) {
	s := issueListWithDetail(t, 100, 30)
	sc := s.screen()
	list, detail := halves(sc.row(s.m.tabRows()), 50)
	if !strings.HasPrefix(list, "┏━") {
		t.Errorf("with the list focused its top edge is %q, want it heavy (┏━)", list)
	}
	if !strings.HasPrefix(detail, "╭─") {
		t.Errorf("with the list focused the detail's top edge is %q, want it light (╭─)", detail)
	}
	sc.assertWellFormed(t, 100, 30)

	s.press("tab")
	if s.m.focus != focusText {
		t.Fatalf("setup: tab left focus %v, want the detail", s.m.focus)
	}
	sc = s.screen()
	list, detail = halves(sc.row(s.m.tabRows()), 50)
	if !strings.HasPrefix(list, "╭─") {
		t.Errorf("with the detail focused the list's top edge is %q, want it light (╭─)", list)
	}
	if !strings.HasPrefix(detail, "┏━") {
		t.Errorf("with the detail focused its top edge is %q, want it heavy (┏━)", detail)
	}
	// The bottom edge closes each pane in the same weight as its top.
	bottom := sc.row(len(sc) - 2)
	list, detail = halves(bottom, 50)
	if !strings.HasPrefix(list, "╰") || !strings.HasPrefix(detail, "┗") {
		t.Errorf("the bottom edges are %q / %q, want ╰ for the list and ┗ for the detail", list, detail)
	}
	sc.assertWellFormed(t, 100, 30)
	s.assertFrame(t)
}

func TestBelowEightyColumnsPanesKeepOnlyTheirTitleEdge(t *testing.T) {
	s := issueListWithDetail(t, 79, 20)
	sc := s.screen()
	top := sc.row(s.m.tabRows())
	if !strings.HasPrefix(top, "━ ") {
		t.Errorf("the focused list's top edge at 79 columns is %q, want it to start with \"━ \"", top)
	}
	if !strings.Contains(top, s.m.list.Title) {
		t.Errorf("the top edge %q does not carry the list's title %q", top, s.m.list.Title)
	}
	for i, row := range sc[:len(sc)-1] {
		if strings.ContainsAny(row, "│┃╭╮╰╯┏┓┗┛") {
			t.Errorf("row %d at 79 columns carries a side border or corner: %q", i, row)
		}
	}
	sc.assertWellFormed(t, 79, 20)
	s.assertFrame(t)
}

func TestFramesHoldTheirShapeAtEveryWidthFromSixtyToOneSixty(t *testing.T) {
	for _, w := range []int{60, 79, 80, 100, 160} {
		for _, h := range []int{16, 24} {
			s := issueListWithDetail(t, w, h)
			s.assertFrame(t)
			s.press("tab")
			s.assertFrame(t)
			s.press("p")
			s.assertFrame(t)
		}
	}
}

func TestAResizeWhileTheDetailHasFocusThenEscKeepsTheFrameWellFormed(t *testing.T) {
	s := issueListWithDetail(t, 100, 30)
	s.press("enter") // into the issue: a detail-bearing list two deep
	s.press("tab")
	if s.m.focus != focusText {
		t.Fatalf("setup: focus %v, want the detail", s.m.focus)
	}
	s.send(tea.WindowSizeMsg{Width: 70, Height: 18})
	s.width, s.height = 70, 18
	s.assertFrame(t)
	s.press("esc")
	if s.m.focus != focusList {
		t.Fatalf("after the resize and Esc focus is %v, want the list", s.m.focus)
	}
	s.screen().assertWellFormed(t, 70, 18)
	s.assertFrame(t)
}

func TestTheSelectedRowCarriesTheAccentBar(t *testing.T) {
	s := issueListWithDetail(t, 100, 30)
	sel := s.m.tabRows() + 1 + s.m.list.Selected - s.m.list.Top
	list, _ := halves(s.screen().row(sel), 50)
	if !strings.Contains(list, "▌") {
		t.Errorf("the selected row of the focused list is %q, want it marked with ▌", list)
	}
	if strings.Contains(list, "> ") {
		t.Errorf("the selected row %q still carries the old > marker", list)
	}
	s.press("tab")
	list, _ = halves(s.screen().row(sel), 50)
	if strings.Contains(list, "▌") || !strings.Contains(list, "▏") {
		t.Errorf("the selected row of the unfocused list is %q, want it marked with ▏ and not ▌", list)
	}
}

// In colour both frames are rounded and the accent alone says which has focus;
// the heavy glyphs are the mono substitute for a hue, not a second signal.
func TestInColourEveryFrameIsRounded(t *testing.T) {
	m := newModel(demoOptions(t))
	m.width, m.height = 100, 30
	m.pal.colour = true
	for _, focused := range []bool{true, false} {
		rows := m.framedPane("Title", nil, 50, 5, focused)
		if top := ansi.ReplaceAllString(rows[0], ""); !strings.HasPrefix(top, "╭─ Title ") {
			t.Errorf("focused=%v: the top edge in colour is %q, want it rounded", focused, top)
		}
	}
}

// A title is fitted in cells: a wide rune counts two, and one that would
// straddle the edge is cut with the rest, so every edge is exactly its width.
func TestAFramedPaneIsExactlyItsSizeWhateverItHolds(t *testing.T) {
	m := newModel(demoOptions(t))
	for _, w := range []int{60, 79, 80, 160} {
		m.width = w
		for _, pane := range []int{0, 1, 2, 3, 4, 5, 6, 9, 30, w} {
			for _, title := range []string{"", "x", "世界世界世界世界世界世界世界世界", "a\tb\r\nc"} {
				rows := m.framedPane(title, []string{"世界世界世界世界世界世界世界世界世界世界世界世界世界世界", ""}, pane, 4, true)
				if len(rows) != 4 {
					t.Fatalf("%d/%d %q: %d rows, want 4", w, pane, title, len(rows))
				}
				for i, r := range rows {
					if got := render.Width(ansi.ReplaceAllString(r, "")); got != pane {
						t.Errorf("%d/%d %q: row %d is %d cells, want %d: %q", w, pane, title, i, got, pane, r)
					}
				}
			}
		}
	}
}

// A landed list says how many rows it has in its top edge; a menu, a list
// still loading and the detail pane say nothing, since there is nothing yet
// to count or nothing a count would mean.
func TestALandedListCarriesItsCountInItsTitle(t *testing.T) {
	s := newSession(t, demoOptions(t), 100, 30)
	list, _ := halves(s.screen().row(0), 50)
	if strings.ContainsAny(list, "0123456789") {
		t.Errorf("the root menu's edge is %q; a menu has no count", list)
	}
	s.press("1", "enter")
	list, detail := halves(s.screen().row(0), 50)
	if !strings.HasPrefix(list, "┏━ My issues 2 ━") {
		t.Errorf("the landed list's edge is %q, want it to start \"┏━ My issues 2 ━\"", list)
	}
	if !strings.HasPrefix(detail, "╭─ PROJ-100 ─") {
		t.Errorf("the detail's edge is %q; the detail carries no count", detail)
	}
}

func TestAListStillLoadingHasNoCount(t *testing.T) {
	s := newSessionHolding(t, demoOptions(t), 100, 30, func(msg tea.Msg) bool {
		_, ok := msg.(loadedMsg)
		return ok
	})
	s.press("1", "enter")
	list, _ := halves(s.screen().row(0), 50)
	if !strings.HasPrefix(list, "┏━ My issues ━") {
		t.Errorf("a loading list's edge is %q, want the title and no count", list)
	}
}

// The count is cut before the title: a narrow edge keeps the name.
func TestTheCountIsCutBeforeTheTitle(t *testing.T) {
	b := lipgloss.RoundedBorder()
	if got := frameTop(b, "Title", "18", 20, true); got != "╭─ Title 18 ───────╮" {
		t.Errorf("room for both: %q", got)
	}
	if got := frameTop(b, "Title", "18", 12, true); got != "╭─ Title ──╮" {
		t.Errorf("room for the title only: %q, want the count dropped first", got)
	}
}

// A failure mark is the one suffix that outranks the end of the title: kept
// comments under "PROJ-100  2 comments" read as current at 80 columns when
// the edge dropped "· refresh failed 2m ago" (P6-E). The title gives way down
// to its first markTitleFloor cells; past that the mark goes as any suffix.
func TestAFailureMarkIsKeptByCuttingTheTitle(t *testing.T) {
	b := lipgloss.RoundedBorder()
	head, shown, tail := frameTopParts(b, "PROJ-100  2 comments", "· refresh failed 2m ago", true, 40, true)
	if got := head + shown + tail; shown == "" || !strings.HasPrefix(got, "╭─ PROJ-100 …") || render.Width(got) != 40 {
		t.Errorf("a mark at 40 cells: %q", got)
	}
	if _, shown, _ := frameTopParts(b, "PROJ-100  2 comments", "· refresh failed 2m ago", false, 40, true); shown != "" {
		t.Errorf("a suffix that is no mark was kept by cutting the title: %q", shown)
	}
	if _, shown, _ := frameTopParts(b, "PROJ-100  2 comments", "· refresh failed 2m ago", true, 30, true); shown != "" {
		t.Errorf("a mark that would cut the title below its floor was kept: %q", shown)
	}
}
