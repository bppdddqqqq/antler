package tui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// The board's pickers (Plan 4, Task 7): `f` narrows a board to one person
// with no request, `F` reads it again under one of its quick filters, the
// Issues menu reaches every board, and no write key acts on a board view.

// qfSeam counts the JiraQuickFilters seam's calls.
type qfSeam struct {
	calls   int
	filters []JiraQuickFilter
	err     error
}

func (q *qfSeam) read(context.Context, int64) ([]JiraQuickFilter, error) {
	q.calls++
	return q.filters, q.err
}

// filteredBoardSeam answers the board read with the fixture, named after the
// quick filter it was read with, and refuses the quick filters in refuse.
func filteredBoardSeam(seam *boardSeam, filters []JiraQuickFilter, refuse map[int64]error) func(context.Context, int64, int64) (JiraBoardView, error) {
	return func(ctx context.Context, board, qf int64) (JiraBoardView, error) {
		seam.calls = append(seam.calls, [2]int64{board, qf})
		if err := refuse[qf]; err != nil {
			return JiraBoardView{}, err
		}
		v := seam.view
		for _, f := range filters {
			if f.ID == qf {
				v.Filter = f.Name
			}
		}
		return v, nil
	}
}

var boardFilters = []JiraQuickFilter{{ID: 301, Name: "Only my issues"}, {ID: 302, Name: "Bugs"}}

// filterDash is boardDash with two quick filters, each read counted.
func filterDash(t *testing.T, refuse map[int64]error) (Options, *boardSeam, *qfSeam) {
	t.Helper()
	opts, seam := boardDash(t)
	opts.JiraBoard = filteredBoardSeam(seam, boardFilters, refuse)
	qf := &qfSeam{filters: boardFilters}
	opts.JiraQuickFilters = qf.read
	return opts, seam, qf
}

func TestFOnABoardNarrowsToOnePersonWithNoRequest(t *testing.T) {
	for _, view := range []string{"columns", "list"} {
		t.Run(view, func(t *testing.T) {
			opts, seam := boardDash(t)
			s := columnsSession(t, opts, 100, 30)
			if view == "list" {
				s.press("b")
			}
			before := len(seam.calls)
			s.press("f")
			if cur := s.m.current(); cur.Name != "assignees" {
				t.Fatalf("f on a board opened %q, want the assignee picker", cur.Name)
			}
			s.cursorTo(func(p any) bool { return p == assigneePick{Login: "psample"} })
			s.press("enter")
			cur := s.m.current()
			if cur.Name != "jira-board" || cur.Title != "Board One · Pat Sample" {
				t.Fatalf("picking Pat opened %q titled %q", cur.Name, cur.Title)
			}
			if cur.Key != sectionKey(boardOneSection) || cur.jiraBoard == nil || cur.jiraBoard.Narrow == nil {
				t.Errorf("the narrowed board is %+v, want the tab's key narrowed to Pat", cur.jiraBoard)
			}
			if got := len(seam.calls) - before; got != 0 {
				t.Errorf("narrowing the board read it %d times, want none: %v", got, seam.calls)
			}
			for _, r := range s.m.list.Rows {
				if p, ok := r.Payload.(issuePick); ok && p.Key == "SYN-2" {
					t.Errorf("Sam's SYN-2 is on a board narrowed to Pat")
				}
			}
			s.press("esc")
			cur = s.m.current()
			if cur.Title != "Board One" || cur.jiraBoard.Narrow != nil || len(s.m.stack) != 1 {
				t.Errorf("esc from the narrowed board came to %q (stack %v), want the whole board", cur.Title, stackNames(s.m.stack))
			}
		})
	}
}

func TestFOnABoardBeforeItLandsSaysWait(t *testing.T) {
	opts, _ := boardDash(t)
	s := newSessionHolding(t, opts, 100, 30, holdKey(sectionKey(boardOneSection)))
	s.press("l", "f")
	if s.m.status != "f: nobody to pick from yet -- wait for the board to land" {
		t.Errorf("f before the board landed says %q", s.m.status)
	}
	if cur := s.m.current(); cur.Name != "jira-board" {
		t.Errorf("f before the board landed moved to %q", cur.Name)
	}
}

func TestCapitalFPicksAQuickFilterAndEscReturnsToTheUnfilteredBoard(t *testing.T) {
	opts, seam, qf := filterDash(t, nil)
	s := columnsSession(t, opts, 100, 30)
	s.press("F")
	cur := s.m.current()
	if cur.Name != "jira-quick-filters" || cur.Title != "Quick filters · Board One" || cur.Key != jiraQuickFiltersKey("", 1) {
		t.Fatalf("F opened %q titled %q under %v", cur.Name, cur.Title, cur.Key)
	}
	if qf.calls != 1 {
		t.Fatalf("the picker read the quick filters %d times, want 1", qf.calls)
	}
	var names []string
	for _, r := range s.m.list.Rows {
		names = append(names, strings.TrimSpace(r.Cells[0]))
	}
	if got := strings.Join(names, "|"); got != "(none)|Only my issues|Bugs" {
		t.Errorf("the picker's rows are %s", got)
	}
	s.cursorTo(func(p any) bool { return p == quickFilterPick{ID: 301, Name: "Only my issues"} })
	s.press("enter")
	cur = s.m.current()
	if cur.Name != "jira-board" || cur.Key != jiraBoardKey("", 1, 301) {
		t.Fatalf("picking a filter opened %q under %v", cur.Name, cur.Key)
	}
	if last := seam.calls[len(seam.calls)-1]; last != [2]int64{1, 301} {
		t.Errorf("the filtered board was read with %v, want (1, 301)", last)
	}
	if !s.screen().contains("filter: Only my issues") {
		t.Errorf("the filtered board's header does not name its filter:\n%s", s.screen())
	}
	s.press("esc")
	cur = s.m.current()
	if cur.Key != sectionKey(boardOneSection) || len(s.m.stack) != 1 {
		t.Errorf("esc from the filtered board came to %v (stack %v), want the tab's board", cur.Key, stackNames(s.m.stack))
	}
	if s.screen().contains("filter:") {
		t.Errorf("the unfiltered board still names a filter:\n%s", s.screen())
	}
	// The picker again: its filters are cached, not read again.
	s.press("F")
	if qf.calls != 1 {
		t.Errorf("a second F read the quick filters again: %d calls", qf.calls)
	}
	// (none) is the board unfiltered.
	s.press("g", "enter")
	if cur := s.m.current(); cur.Name != "jira-board" || cur.jiraBoard.Filter != 0 {
		t.Errorf("(none) opened %q with filter %d", cur.Name, cur.jiraBoard.Filter)
	}
}

func TestAQuickFilterTheServerRefusesCostsOnlyThatScreen(t *testing.T) {
	opts, _, _ := filterDash(t, map[int64]error{301: errors.New("the filter's JQL is refused")})
	s := columnsSession(t, opts, 100, 30)
	s.press("F")
	s.cursorTo(func(p any) bool { return p == quickFilterPick{ID: 301, Name: "Only my issues"} })
	s.press("enter")
	if !s.screen().contains("the filter's JQL is refused") {
		t.Errorf("the refused filter's screen does not say why:\n%s", s.screen())
	}
	s.press("esc")
	if n := len(s.m.list.Rows); n != 16 {
		t.Errorf("the tab's board shows %d rows after a refused filter, want 16", n)
	}
	if v, _, _ := s.m.cache.get(sectionKey(boardOneSection)); v == nil {
		t.Error("the tab's board was dropped by a refused filter")
	} else if _, ok := v.(JiraBoardView); !ok {
		t.Errorf("the tab's board is now %T", v)
	}
}

// Measured: Data Center serves no quick filters, and its adapter says so
// with tracker.ErrNoQuickFilters before any request. That is no picker, not a
// failure.
func TestAServerWithNoQuickFiltersOffersNoPicker(t *testing.T) {
	opts, _, qf := filterDash(t, nil)
	qf.err = fmt.Errorf("board 1: %w", tracker.ErrNoQuickFilters)
	s := columnsSession(t, opts, 160, 45)
	if row := s.screen().row(44); !strings.Contains(row, "F filter") {
		t.Fatalf("before F the status row %q does not offer F", row)
	}
	s.press("F")
	cur := s.m.current()
	if cur.Name != "jira-board" || len(s.m.stack) != 1 {
		t.Errorf("F on a server with no quick filters left %q on show (stack %v), want the board", cur.Name, stackNames(s.m.stack))
	}
	if s.m.status != noQuickFiltersStatus {
		t.Errorf("the status says %q, want %q", s.m.status, noQuickFiltersStatus)
	}
	if s.m.err != nil {
		t.Errorf("no quick filters raised an error: %v", s.m.err)
	}
	if n := len(s.m.list.Rows); n != 16 {
		t.Errorf("the board shows %d rows, want 16", n)
	}
	if s.screen().contains("ErrNoQuickFilters") || s.screen().contains("quickfilter endpoint") {
		t.Errorf("the frame shows the adapter's error:\n%s", s.screen())
	}
	if row := s.screen().row(44); strings.Contains(row, "F filter") {
		t.Errorf("the status row %q still offers F where no quick filter can exist", row)
	}
	s.press("F")
	if qf.calls != 1 || s.m.current().Name != "jira-board" {
		t.Errorf("a second F asked again (%d calls) or pushed %q", qf.calls, s.m.current().Name)
	}
}

func TestNoQuickFilterSeamSaysSo(t *testing.T) {
	opts, _ := boardDash(t)
	s := columnsSession(t, opts, 160, 45)
	s.press("F")
	if s.m.status != "F: this organisation's boards have no quick filters here" || s.m.current().Name != "jira-board" {
		t.Errorf("F with no seam: %q on %q", s.m.status, s.m.current().Name)
	}
	if row := s.screen().row(44); strings.Contains(row, "F filter") {
		t.Errorf("the status row %q offers F with no seam to answer it", row)
	}
}

func TestFAndBOffABoardSayOnABoardTab(t *testing.T) {
	opts := demoOptions(t)
	s := newSession(t, opts, 100, 30)
	for _, k := range []string{"F", "b"} {
		s.press(k)
		if want := k + ": on a board tab"; s.m.status != want {
			t.Errorf("%s off a board says %q, want %q", k, s.m.status, want)
		}
	}
}

// boardsOptions is the demo session with two boards to pick from.
func boardsOptions(t *testing.T) (Options, *boardSeam) {
	t.Helper()
	opts := demoOptions(t)
	seam := &boardSeam{view: boardViewFixture()}
	opts.JiraBoard = seam.read
	opts.JiraBoards = func(context.Context) ([]JiraBoardRef, error) {
		return []JiraBoardRef{{ID: 1, Name: "Board One", Type: "scrum"}, {ID: 3, Name: "Board Three", Type: "kanban"}}, nil
	}
	return opts, seam
}

func TestTheIssuesMenuOffersBoardsAndOpensOne(t *testing.T) {
	opts, seam := boardsOptions(t)
	s := newSession(t, opts, 100, 30)
	s.press("1")
	var labels []string
	for _, r := range s.m.list.Rows {
		labels = append(labels, strings.TrimSpace(r.Cells[0]))
	}
	joined := strings.Join(labels, "|")
	if !strings.Contains(joined, "Boards") {
		t.Fatalf("the Issues menu offers no Boards row: %s", joined)
	}
	if strings.Contains(joined, "Current sprint") && !strings.Contains(joined, "Current sprint|Boards") {
		t.Errorf("Boards is not right after Current sprint: %s", joined)
	}
	s.cursorTo(func(p any) bool { return p == menuRow{go_: "boards"} })
	s.press("enter")
	cur := s.m.current()
	if cur.Name != "jira-boards" || cur.Title != "Boards · "+opts.JiraProject || cur.Key != jiraBoardsKey("") {
		t.Fatalf("Boards opened %q titled %q under %v", cur.Name, cur.Title, cur.Key)
	}
	if !s.screen().contains("Board Three") || !s.screen().contains("kanban") {
		t.Errorf("the picker does not list the boards:\n%s", s.screen())
	}
	s.cursorTo(func(p any) bool { r, ok := p.(JiraBoardRef); return ok && r.ID == 3 })
	s.press("enter")
	cur = s.m.current()
	if cur.Name != "jira-board" || cur.Key != jiraBoardKey("", 3, 0) || cur.Title != "Board Three" {
		t.Fatalf("enter on Board Three opened %q titled %q under %v", cur.Name, cur.Title, cur.Key)
	}
	if len(seam.calls) != 1 || seam.calls[0] != [2]int64{3, 0} {
		t.Errorf("opening Board Three made the calls %v, want (3, 0)", seam.calls)
	}
}

func TestNoBoardsRowWithoutTheSeam(t *testing.T) {
	opts := jiraOpts(&fakeIssues{})
	m := newModel(opts)
	for _, r := range screenRows(t, &m, jiraMenuScreen(m.cache, opts)) {
		if strings.Contains(r.text(), "Boards") {
			t.Errorf("the menu offers Boards with no seam to read them: %q", r.text())
		}
	}
}

func TestNoWriteKeyActsOnABoardView(t *testing.T) {
	for _, view := range []string{"columns", "list"} {
		t.Run(view, func(t *testing.T) {
			opts, _, _ := boardListDash(t)
			opts.ReadOnly = false
			writers := 0
			opts.NewWriter = func(bool) (forge.CodeWriter, *bytes.Buffer, error) { writers++; return nil, nil, errors.New("no") }
			opts.NewIssueWriter = func(bool) (IssueWriter, *bytes.Buffer, error) { writers++; return nil, nil, errors.New("no") }
			s := columnsSession(t, opts, 100, 30)
			if view == "list" {
				s.press("b")
				s.cursorTo(isCard("SYN-5"))
			}
			for _, k := range []string{"a", "I", "c", "m"} {
				s.m.status = ""
				s.press(k)
				if s.m.modal != nil {
					t.Errorf("%s on a board opened a modal", k)
				}
				if writers != 0 {
					t.Errorf("%s on a board reached a writer seam", k)
				}
				if s.m.status != boardForLooking {
					t.Errorf("%s on a board says %q, want %q", k, s.m.status, boardForLooking)
				}
				if names := stackNames(s.m.stack); len(names) != 1 {
					t.Errorf("%s on a board moved the stack to %v", k, names)
				}
			}
		})
	}
}

func TestACardsOwnScreenStillOffersAssign(t *testing.T) {
	opts, _, _ := boardListDash(t)
	opts.ReadOnly = false
	writers := 0
	opts.NewIssueWriter = func(bool) (IssueWriter, *bytes.Buffer, error) { writers++; return nil, nil, errors.New("no") }
	s := columnsSession(t, opts, 100, 30)
	s.press("enter")
	if cur := s.m.current(); cur.Name != "issue" || cur.onAction == nil {
		t.Fatalf("enter on a card opened %q (onAction=%v), want its issue with its writes", cur.Name, cur.onAction != nil)
	}
	s.press("a")
	if s.m.modal == nil || writers == 0 {
		t.Errorf("a on the card's own screen opened no write (modal=%v, writers=%d)", s.m.modal != nil, writers)
	}
}

// A write that can change a card or its pull request drops every cached
// board, so the change shows when the board is next on show. A pull request
// comment is not one -- a card shows its number, approvals and CI, and a
// comment changes none of them -- so it keeps them.
func TestAWriteDropsACachedBoard(t *testing.T) {
	repo := forge.ParseRepoRef("PROJ/repo-one")
	for _, spec := range []writeSpec{
		{Action: "approve", Repo: repo, ID: "12"},
		{Action: "merge", Repo: repo, ID: "12"},
		{Action: "create", Repo: repo},
		{Action: "assign", Key: "SYN-5"},
		{Action: "create-issue"},
		{Action: "comment", Repo: repo, ID: "12"},
	} {
		t.Run(spec.Action, func(t *testing.T) {
			keeps := spec.Action == "comment"
			m := freshModel()
			tab, pushed, filtered := sectionKey(boardOneSection), jiraBoardKey("", 1, 0), jiraBoardKey("", 1, 301)
			other := jiraBoardKey("public", 1, 0)
			for _, k := range []cacheKey{tab, pushed, filtered, other} {
				m.cache.put(k, boardViewFixture())
			}
			m.cache.put(jiraBoardsKey(""), []JiraBoardRef{{ID: 1}})
			m.cache.put(jiraQuickFiltersKey("", 1), boardFilters)
			m.invalidate(spec)
			for _, k := range []cacheKey{tab, pushed, filtered} {
				if _, _, ok := m.cache.get(k); ok != keeps {
					t.Errorf("%s: the board under %v kept %v, want %v", spec.Action, k, ok, keeps)
				}
			}
			if _, _, ok := m.cache.get(other); !ok {
				t.Errorf("%s dropped another organisation's pushed board", spec.Action)
			}
			for _, k := range []cacheKey{jiraBoardsKey(""), jiraQuickFiltersKey("", 1)} {
				if _, _, ok := m.cache.get(k); !ok {
					t.Errorf("%s dropped %v, which no write changes", spec.Action, k)
				}
			}
		})
	}
}

func TestABoardTabsBottomScreenOffersNoEsc(t *testing.T) {
	opts, _, _ := filterDash(t, nil)
	s := listSession(t, opts, 160, 45)
	if row := s.screen().row(44); strings.Contains(row, "Esc back") {
		t.Errorf("the board tab's bottom screen offers Esc, which does nothing there: %q", row)
	}
	s.press("F", "j", "enter")
	if row := s.screen().row(44); !strings.Contains(row, "Esc back") {
		t.Errorf("a pushed board does not offer Esc back: %q", row)
	}
}

func TestHelpOnABoardTabSaysTheBoardsNotes(t *testing.T) {
	note := "a note about the board as a whole"
	opts, _ := boardDash(t)
	opts.BoardNotes = []string{note}
	s := listSession(t, opts, 100, 30)
	s.press("?")
	if !strings.Contains(strings.Join(s.m.text.Lines, "\n"), note) {
		t.Errorf("? on a board tab in the List leaves out the board notes")
	}
	s = columnsSession(t, opts, 100, 30)
	s.press("?")
	if !strings.Contains(strings.Join(s.m.text.Lines, "\n"), note) {
		t.Errorf("? on a board tab in Columns leaves out the board notes")
	}
}

// The status row offers a key only where it does something: h/l only when
// there are tabs to switch, and Esc only on a board pushed onto something --
// from the Boards picker, a narrowing or a quick filter -- in either view.
func TestABoardsStatusKeysAreTheOnesThatAct(t *testing.T) {
	statusOf := func(s *session) string { return s.screen().row(44) }
	for _, view := range []string{"columns", "list"} {
		t.Run(view+" from the Boards picker, no tabs", func(t *testing.T) {
			opts, _ := boardsOptions(t)
			s := newSession(t, opts, 160, 45)
			s.press("1")
			s.cursorTo(func(p any) bool { return p == menuRow{go_: "boards"} })
			s.press("enter")
			s.cursorTo(func(p any) bool { r, ok := p.(JiraBoardRef); return ok && r.ID == 1 })
			s.press("enter")
			if view == "list" {
				s.press("b")
			}
			if (view == "columns") != s.m.onBoardColumns() {
				t.Fatalf("setup: on columns %v", s.m.onBoardColumns())
			}
			row := statusOf(s)
			if strings.Contains(row, "h/l tab") {
				t.Errorf("a session with no tabs offers h/l tab: %q", row)
			}
			if !strings.Contains(row, "Esc back") {
				t.Errorf("a board pushed from the picker does not offer Esc back: %q", row)
			}
		})
		t.Run(view+" narrowed on a tab", func(t *testing.T) {
			opts, _, _ := filterDash(t, nil)
			s := columnsSession(t, opts, 160, 45)
			if view == "list" {
				s.press("b")
			}
			if row := statusOf(s); strings.Contains(row, "Esc back") || !strings.Contains(row, "h/l tab") {
				t.Errorf("the board tab's bottom screen: %q; want h/l tab and no Esc back", row)
			}
			s.press("f", "j", "enter")
			if s.m.current().jiraBoard == nil || s.m.current().jiraBoard.Narrow == nil {
				t.Fatalf("setup: f did not narrow the board, on %q", s.m.current().Name)
			}
			if row := statusOf(s); !strings.Contains(row, "Esc back") || !strings.Contains(row, "h/l tab") {
				t.Errorf("a narrowed board: %q; want Esc back and h/l tab", row)
			}
		})
	}
}

// A board with no name, opened from the Boards picker, is titled by its id,
// as a derived tab is: a screen with no title says nothing of what it shows.
func TestANamelessBoardFromThePickerIsTitledByItsID(t *testing.T) {
	opts, seam := boardsOptions(t)
	seam.view.Board.ID, seam.view.Board.Name = 7, ""
	opts.JiraBoards = func(context.Context) ([]JiraBoardRef, error) {
		return []JiraBoardRef{{ID: 7, Name: " \n ", Type: "kanban"}}, nil
	}
	s := newSession(t, opts, 100, 30)
	s.press("1")
	s.cursorTo(func(p any) bool { return p == menuRow{go_: "boards"} })
	s.press("enter")
	s.cursorTo(func(p any) bool { r, ok := p.(JiraBoardRef); return ok && r.ID == 7 })
	s.press("enter")
	if cur := s.m.current(); cur.Name != "jira-board" || cur.Title != "Board 7" {
		t.Fatalf("a nameless board opened %q titled %q, want Board 7", cur.Name, cur.Title)
	}
	if row := s.screen().row(0); !strings.Contains(row, "Board 7") {
		t.Errorf("the header row of a nameless board is %q, want it to name Board 7", row)
	}
}
