package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// The board tab kind (Plan 4, Task 4): a Jira board is a tab whose one key
// is its section key, read through Options.JiraBoard when first shown and
// refetched like any shown tab. Nothing here draws the board's own views;
// Tasks 5 and 6 do.

var (
	boardPat = &tracker.User{ID: "psample", DisplayName: "Pat Sample"}
	boardSam = &tracker.User{ID: "sother", DisplayName: "Sam Other"}
)

// boardCard is one card of the fixture, assigned to who (nil for nobody).
func boardCard(key string, who *tracker.User) JiraCard {
	return JiraCard{Issue: tracker.Issue{Key: key, Summary: "Summary of " + key, Status: "Open", Assignee: who}}
}

// boardViewFixture is the board every test here reads: three columns, To Do
// with 4 cards, In Progress with 2 and Done with 7; SYN-1 carries 3 points
// and SYN-5 links pull request #12.
func boardViewFixture() JiraBoardView {
	todo := []JiraCard{boardCard("SYN-1", boardPat), boardCard("SYN-2", boardSam), boardCard("SYN-3", nil), boardCard("SYN-4", boardPat)}
	todo[0].Points = "3"
	progress := []JiraCard{boardCard("SYN-5", boardPat), boardCard("SYN-6", boardSam)}
	progress[0].PR = &JiraCardPR{
		Repo:      forge.ParseRepoRef("PROJ/repo-one"),
		PR:        forge.PullRequest{ID: 12, Title: "Do the card", State: "open"},
		Approvals: "1/2 ✓",
	}
	var done []JiraCard
	for _, k := range []string{"SYN-7", "SYN-8", "SYN-9", "SYN-10", "SYN-11", "SYN-12", "SYN-13"} {
		done = append(done, boardCard(k, boardSam))
	}
	return JiraBoardView{
		Board:      JiraBoardRef{ID: 1, Name: "Board One", Type: "scrum"},
		Sprint:     "Sprint 7",
		SprintEnds: time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC),
		Columns:    []JiraColumn{{Name: "To Do", Cards: todo}, {Name: "In Progress", Cards: progress}, {Name: "Done", Cards: done}},
		Total:      13,
	}
}

// boardSeam counts the JiraBoard seam's calls and answers each with view.
type boardSeam struct {
	calls [][2]int64
	view  JiraBoardView
}

func (b *boardSeam) read(_ context.Context, board, qf int64) (JiraBoardView, error) {
	b.calls = append(b.calls, [2]int64{board, qf})
	return b.view, nil
}

var boardOneSection = JiraBoardSection(JiraBoardRef{ID: 1, Name: "Board One", Type: "scrum"}, "")

// boardDash is the Overview, then Board One's tab, with the seam counted.
func boardDash(t *testing.T) (Options, *boardSeam) {
	t.Helper()
	opts := dashOptions(t, OverviewSection(), boardOneSection)
	seam := &boardSeam{view: boardViewFixture()}
	opts.JiraBoard = seam.read
	return opts, seam
}

func TestABoardTabIsNotReadUntilShown(t *testing.T) {
	opts, seam := boardDash(t)
	s := newSession(t, opts, 100, 30)
	if len(seam.calls) != 0 {
		t.Fatalf("launch read the board tab never shown %d times", len(seam.calls))
	}
	s.press("l")
	if len(seam.calls) != 1 || seam.calls[0] != [2]int64{1, 0} {
		t.Fatalf("showing the board made the calls %v, want one, (1, 0)", seam.calls)
	}
	s.press("h", "l")
	if len(seam.calls) != 1 {
		t.Errorf("coming back to the board read it again: %v", seam.calls)
	}
}

func TestABoardTabsCountIsItsCards(t *testing.T) {
	opts, _ := boardDash(t)
	s := newSession(t, opts, 100, 30)
	if row := s.screen().row(0); !strings.Contains(row, "Board One …") {
		t.Errorf("the tab row before the board landed is %q, want Board One …", row)
	}
	s.press("l")
	if row := s.screen().row(0); !strings.Contains(row, "[Board One (13)]") {
		t.Errorf("the tab row after the board landed is %q, want [Board One (13)]", row)
	}
}

func TestTheCountLeavesOutCardsNoColumnHolds(t *testing.T) {
	v := boardViewFixture()
	v.Unplaced, v.Total = 3, 16
	if n, known := entityCount(v); !known || n != 13 {
		t.Errorf("entityCount = %d, %v; want 13, the cards on columns", n, known)
	}
}

func TestTwoBoardsWithOneNameDoNotShareAnEntry(t *testing.T) {
	one := JiraBoardSection(JiraBoardRef{ID: 1, Name: "Board"}, "")
	two := JiraBoardSection(JiraBoardRef{ID: 2, Name: "Board"}, "")
	if sectionKey(one) == sectionKey(two) {
		t.Fatal("two boards named alike share a cache entry")
	}
	if one.Role != RoleJiraBoard || one.JiraBoard != 1 || one.Title != "Board" {
		t.Errorf("JiraBoardSection = %+v", one)
	}
}

func TestATickRefetchesAShownBoardTab(t *testing.T) {
	opts, seam := boardDash(t)
	s, _ := refetchSession(t, opts, nil)
	s.send(refetchTickMsg{})
	if len(seam.calls) != 0 {
		t.Fatalf("a tick read a board tab never shown: %v", seam.calls)
	}
	s.press("l")
	before := len(seam.calls)
	s.send(refetchTickMsg{})
	if got := len(seam.calls) - before; got != 1 {
		t.Errorf("a tick read the shown board %d times, want 1", got)
	}
	// Off the board and on the Overview, it is still a shown tab.
	s.press("h")
	before = len(seam.calls)
	s.send(refetchTickMsg{})
	if got := len(seam.calls) - before; got != 1 {
		t.Errorf("a tick read the shown board %d times from another tab, want 1", got)
	}
	if k := sectionKey(boardOneSection); s.m.inflight[k] {
		t.Error("the board's key is still in flight after the tick's read landed")
	}
}

func TestABoardWithNoSeamSaysSo(t *testing.T) {
	opts, _ := boardDash(t)
	opts.JiraBoard = nil
	s := newSession(t, opts, 100, 30)
	s.press("l")
	if !s.screen().contains(errNoBoards.Error()) {
		t.Errorf("a board on an organisation with no board seam does not say so:\n%s", s.screen())
	}
}

func TestABoardLandingDropsAStalerCardDetail(t *testing.T) {
	m := freshModel()
	repo := forge.ParseRepoRef("PROJ/repo-one")
	putIssueDetail(m, "", "SYN-5")
	putIssueDetail(m, "", "SYN-1")
	m.cache.put(commentsKey("", repo, "12"), []forge.Comment{})
	v := boardViewFixture()
	v.Columns[1].Cards[0].Issue.Updated = jiraTime(freshT0.Add(time.Minute))
	v.Columns[1].Cards[0].PR.PR.Updated = freshT0.Add(time.Minute)
	v.Columns[0].Cards[0].Issue.Updated = jiraTime(freshT0.Add(-time.Hour))
	m.putLoaded(loadedMsg{key: sectionKey(boardOneSection), value: v, org: ""})
	if i, c := hasIssueDetail(m, "", "SYN-5"); i || c {
		t.Errorf("SYN-5's detail kept (issue=%v comments=%v) though the board says it changed since", i, c)
	}
	if i, c := hasIssueDetail(m, "", "SYN-1"); !i || !c {
		t.Errorf("SYN-1's detail dropped (issue=%v comments=%v) though it is newer than the board's word", i, c)
	}
	if _, _, ok := m.cache.get(commentsKey("", repo, "12")); ok {
		t.Error("the linked PR's comments were kept though the board says the PR changed since")
	}
}

func TestABoardOfAnotherOrganisationDropsOnlyItsOwnDetails(t *testing.T) {
	m := freshModel()
	putIssueDetail(m, "", "SYN-5")
	putIssueDetail(m, "public", "SYN-5")
	v := boardViewFixture()
	v.Columns[1].Cards[0].Issue.Updated = jiraTime(freshT0.Add(time.Minute))
	m.putLoaded(loadedMsg{key: sectionKey(JiraBoardSection(v.Board, "public")), value: v, org: "public"})
	if i, _ := hasIssueDetail(m, "", "SYN-5"); !i {
		t.Error("another organisation's board dropped the acting organisation's SYN-5")
	}
	if i, _ := hasIssueDetail(m, "public", "SYN-5"); i {
		t.Error("public's board kept public's stale SYN-5")
	}
}

func TestTheBoardRowsAreHeadingsThenCards(t *testing.T) {
	rows := jiraBoardRows(boardViewFixture(), nil)
	if len(rows) != 16 {
		t.Fatalf("%d rows, want 16: three headings and 13 cards", len(rows))
	}
	want := []any{jiraColumnHeading{Col: 0, Name: "To Do", N: 4}}
	for _, k := range []string{"SYN-1", "SYN-2", "SYN-3", "SYN-4"} {
		want = append(want, issuePick{Key: k})
	}
	want = append(want, jiraColumnHeading{Col: 1, Name: "In Progress", N: 2}, issuePick{Key: "SYN-5"}, issuePick{Key: "SYN-6"},
		jiraColumnHeading{Col: 2, Name: "Done", N: 7})
	for i, w := range want {
		if rows[i].Payload != w {
			t.Errorf("row %d payload = %#v, want %#v", i, rows[i].Payload, w)
		}
	}
	if rows[0].Style != "heading" || rows[0].Cells[0] != "To Do (4)" {
		t.Errorf("heading row = %+v", rows[0])
	}
	if c := rows[1].Cells; len(c) != 5 || c[0] != "SYN-1" || c[1] != "3" || c[2] != "Pat Sample" || c[4] != "Summary of SYN-1" {
		t.Errorf("SYN-1's cells = %q", c)
	}
	if c := rows[3].Cells; c[2] != "unassigned" {
		t.Errorf("an unassigned card's assignee cell = %q", c[2])
	}
	if c := rows[6].Cells; !strings.Contains(c[3], "#12") {
		t.Errorf("SYN-5's pr cell = %q, want it to name #12", c[3])
	}

	v := boardViewFixture()
	v.Columns[1].Cards = nil
	rows = jiraBoardRows(v, nil)
	if rows[5].Payload != (jiraColumnHeading{Col: 1, Name: "In Progress", N: 0}) {
		t.Fatalf("row 5 = %#v", rows[5].Payload)
	}
	if rows[6].Payload != (jiraColumnEmpty{Col: 1}) || rows[6].Style != "dim" || !strings.Contains(rows[6].Cells[0], "nothing here") {
		t.Errorf("an empty column's row = %+v, want one dim nothing here", rows[6])
	}
}

func TestABoardWithNoColumnsSaysSo(t *testing.T) {
	v := boardViewFixture()
	v.Columns, v.Unplaced = nil, 3
	rows := jiraBoardRows(v, nil)
	if len(rows) != 1 || rows[0].Style != "dim" || !strings.Contains(rows[0].Cells[0], "this board has no columns") {
		t.Fatalf("a board with no columns drew %+v", rows)
	}
	if n, _ := entityCount(v); n != 0 {
		t.Errorf("a board with no columns counts %d, want 0", n)
	}
}

func TestNarrowingKeepsOnlyThatPersonsCards(t *testing.T) {
	keys := func(rows []listRow) []string {
		var out []string
		for _, r := range rows {
			if p, ok := r.Payload.(issuePick); ok {
				out = append(out, p.Key)
			}
		}
		return out
	}
	rows := jiraBoardRows(boardViewFixture(), &assigneePick{Login: "psample"})
	if got := strings.Join(keys(rows), " "); got != "SYN-1 SYN-4 SYN-5" {
		t.Errorf("narrowed to psample: %s", got)
	}
	if rows[0].Cells[0] != "To Do (2)" {
		t.Errorf("a narrowed heading says %q, want the cards it holds now", rows[0].Cells[0])
	}
	// Done holds none of Pat's, and says so rather than vanishing.
	if last := rows[len(rows)-1]; last.Payload != (jiraColumnEmpty{Col: 2}) {
		t.Errorf("the last row = %+v, want Done's nothing here", last)
	}
	rows = jiraBoardRows(boardViewFixture(), &assigneePick{Unassigned: true})
	if got := strings.Join(keys(rows), " "); got != "SYN-3" {
		t.Errorf("narrowed to the unassigned: %s", got)
	}
}

func TestAFoldedHeadingDropsItsCardsFromTheList(t *testing.T) {
	opts, _ := boardDash(t)
	s := newSession(t, opts, 100, 30)
	s.press("l")
	if n := len(s.m.list.Rows); n != 16 {
		t.Fatalf("the board shows %d rows, want 16", n)
	}
	// In Columns, where it opens at this size, a fold drops nothing: the
	// fold is the List's.
	ui := &jiraBoardUI{folded: map[int]bool{0: true}}
	s.m.jb[jiraBoardUIKey("", 1)] = ui
	s.m.reload()
	if n := len(s.m.list.Rows); n != 16 {
		t.Fatalf("in Columns a fold dropped rows: %d, want 16", n)
	}
	ui.chosen, ui.view = true, boardList
	s.m.reload()
	rows := s.m.list.Rows
	if len(rows) != 12 {
		t.Fatalf("with To Do folded the board shows %d rows, want 12", len(rows))
	}
	if rows[0].Payload != (jiraColumnHeading{Col: 0, Name: "To Do", N: 4}) || rows[1].Payload != (jiraColumnHeading{Col: 1, Name: "In Progress", N: 2}) {
		t.Errorf("a folded heading did not keep itself and drop only its cards: %#v, %#v", rows[0].Payload, rows[1].Payload)
	}
	// Folding is the board's: another screen's rows pass through untouched.
	plain := []listRow{{Cells: []string{"x"}, Payload: jiraColumnHeading{Col: 0}}, {Cells: []string{"y"}}}
	if got := s.m.boardRows(&Screen{}, plain); len(got) != 2 {
		t.Errorf("boardRows changed a screen that is not a board: %+v", got)
	}
}

func TestTheBoardScreenSaysWhoseItIs(t *testing.T) {
	c := newCache(nil)
	opts := Options{Org: "public"}
	b := boardSpec{Ref: JiraBoardRef{ID: 9, Name: "Nine"}, Key: jiraBoardKey("public", 9, 0)}
	scr := jiraBoardScreen(c, opts, b)
	if scr.Name != "jira-board" || scr.Title != "Nine" || scr.org != "public" || scr.Key != b.Key || scr.jiraBoard == nil || scr.onAction != nil {
		t.Errorf("jiraBoardScreen = %+v", scr)
	}
	narrowed := b
	narrowed.Narrow = &assigneePick{Login: "psample"}
	c.put(b.Key, boardViewFixture())
	if got := jiraBoardScreen(c, opts, narrowed).Title; got != "Nine · Pat Sample" {
		t.Errorf("a narrowed board's title = %q", got)
	}
}

func TestTheBoardKeysAreScopedAndDistinct(t *testing.T) {
	repo := forge.ParseRepoRef("PROJ/repo-one")
	pairs := [][2]cacheKey{
		{jiraBoardKey("", 1, 0), jiraBoardKey("public", 1, 0)},
		{jiraBoardKey("", 1, 0), jiraBoardKey("", 1, 5)},
		{jiraBoardKey("", 1, 0), jiraBoardKey("", 2, 0)},
		{jiraBoardsKey(""), jiraBoardsKey("public")},
		{jiraQuickFiltersKey("", 1), jiraQuickFiltersKey("public", 1)},
		{prCIKey("", repo, 12, "abc"), prCIKey("", repo, 12, "def")},
		{prCIKey("", repo, 12, "abc"), prCIKey("public", repo, 12, "abc")},
	}
	for _, p := range pairs {
		if p[0] == p[1] {
			t.Errorf("%v and its counterpart share a key", p[0])
		}
	}
	if jiraBoardKey("", 1, 0) != scopedKey("", "jira-board", "1", "0") {
		t.Errorf("jiraBoardKey = %v", jiraBoardKey("", 1, 0))
	}
	if jiraBoardUIKey("", 1) == jiraBoardUIKey("public", 1) {
		t.Error("two organisations' board 1 share their fold and view memory")
	}
}

func TestTheBoardSeamsSayWhoseTheyAre(t *testing.T) {
	for _, f := range []string{"JiraBoard", "JiraBoards", "JiraQuickFilters", "PRCI"} {
		if optionFieldScopes[f] != "org" {
			t.Errorf("Options.%s is %q in optionFieldScopes, want org: a board is one organisation's", f, optionFieldScopes[f])
		}
	}
}

// The 429 self-heal refills a section's key through sectionLoadFor, which
// asks sectionLoad: a throttled board behind another tab must be asked for
// again, not left at "…" until visited.
func TestAThrottledBoardBehindAnotherTabCanBeAskedForAgain(t *testing.T) {
	opts, seam := boardDash(t)
	s := newSession(t, opts, 100, 30)
	cmd := s.m.sectionLoadFor(sectionKey(boardOneSection))
	if cmd == nil {
		t.Fatal("sectionLoadFor has no read for a board tab")
	}
	msg, ok := cmd().(loadedMsg)
	if !ok || msg.err != nil || len(seam.calls) != 1 {
		t.Fatalf("the board's heal read answered %#v after %d calls", msg, len(seam.calls))
	}
	if _, isView := msg.value.(JiraBoardView); !isView || msg.key != sectionKey(boardOneSection) {
		t.Errorf("the heal read filed %T under %v", msg.value, msg.key)
	}
}
