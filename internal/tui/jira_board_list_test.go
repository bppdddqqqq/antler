package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/markup"
	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// The board's List view (Plan 4, Task 5): one list grouped by column, whose
// headings fold, a header row naming the board and its sprint, and a card's
// detail carrying its linked pull request, whose CI is fetched only there.

// ciSeam counts the PRCI seam's calls and answers each with word.
type ciSeam struct {
	calls int
	word  string
	err   error
}

func (c *ciSeam) read(context.Context, forge.RepoRef, forge.PullRequest) (string, error) {
	c.calls++
	return c.word, c.err
}

// boardListDash is boardDash forced into the List view, with an issue
// detail that is a card's and a counted CI seam.
func boardListDash(t *testing.T) (Options, *boardSeam, *ciSeam) {
	t.Helper()
	opts, seam := boardDash(t)
	detail := tracker.Issue{
		Key: "SYN-5", Summary: "Summary of SYN-5", Status: "In Progress", Type: "Story",
		Assignee:    boardPat,
		Description: tracker.Doc{Rows: markup.WikiToLines("The card's description.")},
	}
	opts.Issues = &fakeIssues{issue: &detail}
	ci := &ciSeam{word: "passed"}
	opts.PRCI = ci.read
	return opts, seam, ci
}

// listSession opens Board One's tab and switches it to the List view with
// b, as a person would: at every size here the board opens in Columns. g
// then puts the cursor on To Do's heading, where a board's list starts.
func listSession(t *testing.T, opts Options, w, h int) *session {
	t.Helper()
	s := newSession(t, opts, w, h)
	s.press("l", "b", "g")
	return s
}

func isCard(key string) func(any) bool {
	return func(p any) bool { return p == issuePick{Key: key} }
}

func TestTheBoardListLooksLikeThis(t *testing.T) {
	for _, size := range [][2]int{{60, 16}, {100, 30}, {160, 45}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			opts, _, _ := boardListDash(t)
			s := listSession(t, opts, size[0], size[1])
			s.cursorTo(isCard("SYN-5"))
			sc := s.screen()
			sc.assertWellFormed(t, size[0], size[1])
			if row := sc.row(1); !strings.Contains(row, "Board One") {
				t.Errorf("row 1 is %q, want the board's header row", row)
			}
			heading, card := -1, -1
			for i, row := range sc {
				if heading < 0 && strings.Contains(row, "To Do (4)") {
					heading = i
				}
				if card < 0 && strings.Contains(row, "SYN-1") {
					card = i
				}
			}
			if heading < 0 || card != heading+1 {
				t.Errorf("To Do (4) is on row %d and SYN-1 on row %d; want the heading right above its first card:\n%s", heading, card, sc)
			}
			sc.assertMatchesGolden(t, fmt.Sprintf("jira-board-list-%dx%d", size[0], size[1]))
		})
	}
}

func TestEnterOnAHeadingFoldsAndUnfoldsIt(t *testing.T) {
	opts, _, _ := boardListDash(t)
	s := listSession(t, opts, 100, 30)
	done := jiraColumnHeading{Col: 2, Name: "Done", N: 7}
	s.cursorTo(func(p any) bool { return p == done })
	at := s.m.list.Selected
	s.press("enter")
	if n := len(s.m.list.Rows); n != 9 {
		t.Errorf("with Done folded the board shows %d rows, want 9", n)
	}
	if s.m.list.Selected != at || s.m.list.current() != done {
		t.Errorf("the cursor left the heading it folded: on %#v", s.m.list.current())
	}
	if s.screen().contains("SYN-13") {
		t.Error("a folded Done still draws its cards")
	}
	s.press("enter")
	if n := len(s.m.list.Rows); n != 16 {
		t.Errorf("unfolded again the board shows %d rows, want 16", n)
	}
	if !s.screen().contains("SYN-7") {
		t.Error("an unfolded Done does not draw its cards")
	}
}

func TestAFoldSurvivesATabSwitchAndAPop(t *testing.T) {
	opts, _, _ := boardListDash(t)
	s := listSession(t, opts, 100, 30)
	s.press("enter") // the cursor opens on To Do's heading
	if n := len(s.m.list.Rows); n != 12 {
		t.Fatalf("with To Do folded the board shows %d rows, want 12", n)
	}
	s.press("h", "l")
	if n := len(s.m.list.Rows); n != 12 {
		t.Errorf("after a tab switch the board shows %d rows, want To Do still folded (12)", n)
	}
	s.cursorTo(isCard("SYN-5"))
	s.press("enter")
	if s.m.current().Name != "issue" {
		t.Fatalf("Enter on a card opened %q", s.m.current().Name)
	}
	s.press("esc")
	if n := len(s.m.list.Rows); n != 12 {
		t.Errorf("after a pop the board shows %d rows, want To Do still folded (12)", n)
	}
	if s.m.list.current() != (issuePick{Key: "SYN-5"}) {
		t.Errorf("the pop put the cursor on %#v, want SYN-5", s.m.list.current())
	}
}

func TestTheDetailCarriesTheLinkedPRAndFetchesItsCIOnce(t *testing.T) {
	opts, _, ci := boardListDash(t)
	s := listSession(t, opts, 160, 45)
	s.cursorTo(isCard("SYN-5"))
	if ci.calls != 1 {
		t.Fatalf("resting on the linked card read its CI %d times, want 1", ci.calls)
	}
	sc := s.screen()
	for _, want := range []string{"pull request: PROJ/repo-one #12 Do the card", "1/2 ✓ · CI passed", "The card's description."} {
		if !sc.contains(want) {
			t.Errorf("the detail does not say %q:\n%s", want, sc)
		}
	}
	s.press("j", "k")
	if ci.calls != 1 {
		t.Errorf("moving off and back read the CI %d times, want 1: it is cached", ci.calls)
	}
	// A card with no pull request asks for no CI and draws no block.
	s.cursorTo(isCard("SYN-6"))
	if ci.calls != 1 || s.screen().contains("pull request:") {
		t.Errorf("a card with no pull request: %d CI reads, block drawn %v", ci.calls, s.screen().contains("pull request:"))
	}
}

func TestTheDetailSaysHowManyMorePullRequestsNameTheCard(t *testing.T) {
	opts, seam, _ := boardListDash(t)
	seam.view.Columns[1].Cards[0].PRMore = 2
	s := listSession(t, opts, 160, 45)
	s.cursorTo(isCard("SYN-5"))
	if !s.screen().contains("+2 more pull requests name it") {
		t.Errorf("the detail does not count the other pull requests:\n%s", s.screen())
	}
}

func TestWithNoCISeamTheDetailLeavesCIOut(t *testing.T) {
	opts, _, _ := boardListDash(t)
	opts.PRCI = nil
	s := listSession(t, opts, 160, 45)
	s.cursorTo(isCard("SYN-5"))
	sc := s.screen()
	if !sc.contains("1/2 ✓") || sc.contains("CI ") {
		t.Errorf("with no CI seam the detail should say the approvals and nothing of CI:\n%s", sc)
	}
}

func TestACardsCIIsDrawnOnlyFromCache(t *testing.T) {
	opts, _, ci := boardListDash(t)
	s := listSession(t, opts, 160, 45)
	// Listing, and resting on every card without a pull request, reads no CI.
	for _, k := range []string{"SYN-1", "SYN-2", "SYN-3", "SYN-4"} {
		s.cursorTo(isCard(k))
	}
	if ci.calls != 0 {
		t.Errorf("listing the board read CI %d times, want 0", ci.calls)
	}

	// cardCI never fetches: it is the detail's word, else the Overview's.
	c := newCache(nil)
	p := boardViewFixture().Columns[1].Cards[0].PR
	if got := cardCI(c, "", p); got != "" {
		t.Errorf("cardCI on an empty cache = %q, want nothing", got)
	}
	c.put(overviewWorkKey(""), OverviewWork{PRs: []OverviewPR{
		{Repo: forge.ParseRepoRef("PROJ/repo-two"), PR: forge.PullRequest{ID: 12}, CI: "failed"},
		{Repo: p.Repo, PR: forge.PullRequest{ID: 12}, CI: "running"},
	}})
	if got := cardCI(c, "", p); got != "running" {
		t.Errorf("cardCI with the Overview's word = %q, want running", got)
	}
	if got := cardCI(c, "public", p); got != "" {
		t.Errorf("cardCI read another organisation's Overview: %q", got)
	}
	c.put(prCIKey("", p.Repo, p.PR.ID, p.PR.Source.Commit), "passed")
	if got := cardCI(c, "", p); got != "passed" {
		t.Errorf("cardCI with the detail's word = %q, want passed, which is the newer read", got)
	}
	if got := cardCI(c, "", nil); got != "" {
		t.Errorf("cardCI with no pull request = %q", got)
	}

	// In the detail, the Overview's word is drawn while the card's own read
	// is still out.
	opts2, _, _ := boardListDash(t)
	k := prCIKey("", p.Repo, p.PR.ID, p.PR.Source.Commit)
	s2 := newSessionHolding(t, opts2, 160, 45, holdKey(k))
	s2.m.cache.put(overviewWorkKey(""), OverviewWork{PRs: []OverviewPR{{Repo: p.Repo, PR: forge.PullRequest{ID: 12}, CI: "running"}}})
	s2.press("l", "b")
	s2.cursorTo(isCard("SYN-5"))
	if !s2.screen().contains("CI running") {
		t.Errorf("the detail did not draw the Overview's CI word while its own read was out:\n%s", s2.screen())
	}
}

func TestNoActiveSprintIsSaidInTheHeader(t *testing.T) {
	v := boardViewFixture()
	v.Sprint, v.NoSprint = "", true
	for i := range v.Columns {
		v.Columns[i].Cards = nil
	}
	got := jiraBoardHeader(v, nil)
	if got != " Board One · no active sprint -- the backlog is not shown" {
		t.Errorf("header = %q", got)
	}
	opts, seam, _ := boardListDash(t)
	seam.view = v
	s := listSession(t, opts, 100, 30)
	sc := s.screen()
	if !strings.Contains(sc.row(1), "no active sprint -- the backlog is not shown") {
		t.Errorf("row 1 = %q, want the header saying there is no active sprint", sc.row(1))
	}
	if s.m.err != nil {
		t.Errorf("a board with no sprint raised an error: %v", s.m.err)
	}
	sc.assertWellFormed(t, 100, 30)
}

func TestTheBoardHeaderSaysEverythingItShould(t *testing.T) {
	v := boardViewFixture()
	if got := jiraBoardHeader(v, nil); got != " Board One · Sprint 7 ends 2026-11-20" {
		t.Errorf("plain header = %q", got)
	}
	v.SprintsMore, v.Filter, v.Unplaced, v.PRsErr = 2, "Only bugs", 3, "boom"
	want := " Board One · Sprint 7 ends 2026-11-20 (+2 more active) · filter: Only bugs · Pat Sample · +3 not on a column · PRs could not be read"
	if got := jiraBoardHeader(v, &assigneePick{Login: "psample"}); got != want {
		t.Errorf("full header =\n %q\nwant\n %q", got, want)
	}
	if got := jiraBoardHeader(v, &assigneePick{Unassigned: true}); !strings.Contains(got, " · unassigned · ") {
		t.Errorf("narrowed to the unassigned = %q", got)
	}
	kanban := boardViewFixture()
	kanban.Sprint = ""
	if got := jiraBoardHeader(kanban, nil); got != " Board One" {
		t.Errorf("a board with no sprint to speak of = %q", got)
	}
	// Server text cannot drive the terminal.
	evil := boardViewFixture()
	evil.Board.Name, evil.Sprint, evil.Filter = "Bo\x1b[31mard", "Spr\nint", "f\x1b]0;x\x07"
	if got := jiraBoardHeader(evil, nil); strings.Contains(got, "\n") {
		t.Errorf("a server value broke the header's line: %q", got)
	}
	opts, seam, _ := boardListDash(t)
	seam.view = evil
	s := listSession(t, opts, 100, 30)
	if raw := s.m.View(); strings.Contains(raw, "\x1b[31m") || strings.Contains(raw, "\x07") {
		t.Errorf("server text reached the frame raw: %q", strings.SplitN(raw, "\n", 3)[1])
	}
	s.screen().assertWellFormed(t, 100, 30)
}

func TestTheHeaderRowIsFittedAndStyled(t *testing.T) {
	opts, seam, _ := boardListDash(t)
	seam.view.Board.Name = strings.Repeat("Long board name ", 10)
	s := listSession(t, opts, 60, 16)
	s.screen().assertWellFormed(t, 60, 16)
	if !strings.HasSuffix(s.screen().row(1), "…") {
		t.Errorf("an overlong header is not cut with an ellipsis: %q", s.screen().row(1))
	}
}

func TestEnterOnACardOpensItsIssueWithThePRBlockAndEscComesBack(t *testing.T) {
	opts, _, ci := boardListDash(t)
	s := listSession(t, opts, 160, 45)
	s.cursorTo(isCard("SYN-5"))
	s.press("enter")
	if s.m.current().Name != "issue" || s.m.current().Title != "SYN-5" {
		t.Fatalf("Enter on SYN-5 opened %q %q", s.m.current().Name, s.m.current().Title)
	}
	sc := s.screen()
	for _, want := range []string{"pull request: PROJ/repo-one #12 Do the card", "CI passed", "The card's description."} {
		if !sc.contains(want) {
			t.Errorf("the issue's Description does not say %q:\n%s", want, sc)
		}
	}
	if ci.calls != 1 {
		t.Errorf("the issue screen read CI again (%d reads): the detail already has it", ci.calls)
	}
	if s.m.headerRows() != 0 {
		t.Error("the issue screen drew the board's header row")
	}
	s.press("esc")
	if s.m.current().Name != "jira-board" || s.m.list.current() != (issuePick{Key: "SYN-5"}) {
		t.Errorf("Esc came back to %q on %#v", s.m.current().Name, s.m.list.current())
	}
	// An issue reached any other way draws no block.
	plain := issueScreen(newCache(nil), opts, "SYN-5")
	d, fetch := plain.onSelect(issuePick{Key: "SYN-5"}, 80)
	for _, r := range d.Rows {
		if strings.Contains(r.Text, "pull request:") {
			t.Error("a plain issue screen drew a pull request block")
		}
	}
	for _, l := range fetch {
		if strings.Contains(l.key.joined, "pr-ci") {
			t.Error("a plain issue screen asked for CI")
		}
	}
}

func TestAHeadingOrAnEmptyRowHasNoDetail(t *testing.T) {
	c := newCache(nil)
	k := sectionKey(boardOneSection)
	c.put(k, boardViewFixture())
	sel := jiraCardDetail(c, Options{PRCI: (&ciSeam{}).read}, k)
	for _, p := range []any{jiraColumnHeading{Col: 0, Name: "To Do", N: 4}, jiraColumnEmpty{Col: 1}, nil} {
		d, fetch := sel(p, 80)
		if d.Title != "" || d.Text != "" || len(d.Rows) != 0 || len(fetch) != 0 {
			t.Errorf("payload %#v gave detail %+v and %d loads", p, d, len(fetch))
		}
	}
	if pr, more := cardPR(c, k, "SYN-5"); pr == nil || pr.PR.ID != 12 || more != 0 {
		t.Errorf("cardPR(SYN-5) = %+v, %d", pr, more)
	}
	if pr, _ := cardPR(c, k, "SYN-1"); pr != nil {
		t.Errorf("cardPR(SYN-1) = %+v, want none", pr)
	}
	if pr, _ := cardPR(newCache(nil), k, "SYN-5"); pr != nil {
		t.Error("cardPR read a board that is not cached")
	}
}

func TestEveryOtherScreensFrameIsUnchanged(t *testing.T) {
	// The goldens of every other screen are the real check, and they run in
	// this package unchanged; this pins the rule they rely on.
	opts, _, _ := boardListDash(t)
	s := newSession(t, opts, 100, 30)
	if s.m.headerRows() != 0 {
		t.Error("the Overview has a header row")
	}
	h := s.m.listHeight()
	plain := newSession(t, demoOptions(t), 100, 30)
	if plain.m.headerRows() != 0 {
		t.Error("the landing menu has a header row")
	}
	plain.press("2")
	if plain.m.headerRows() != 0 {
		t.Error("a pull-request list has a header row")
	}
	s.press("l", "b")
	if s.m.headerRows() != 1 {
		t.Error("a board has no header row")
	}
	if got := s.m.listHeight(); got != h-1 {
		t.Errorf("a board's list is %d rows, want %d: the header row costs one", got, h-1)
	}
}

// A fold is a message the model applies, never a closure reaching the model.
func TestAFoldIsAMessage(t *testing.T) {
	c := newCache(nil)
	scr := jiraBoardScreen(c, Options{}, boardSpecOf(boardOneSection))
	msg := scr.onEnter(jiraColumnHeading{Col: 1, Name: "In Progress", N: 2})()
	if fm, ok := msg.(boardFoldMsg); !ok || fm.ui != jiraBoardUIKey("", 1) || fm.col != 1 {
		t.Errorf("Enter on a heading sent %#v", msg)
	}
	if cmd := scr.onEnter(jiraColumnEmpty{Col: 1}); cmd != nil {
		t.Errorf("Enter on an empty column's row did something: %#v", cmd())
	}
	var _ tea.Msg = boardFoldMsg{}
}

// linkedCIKey is SYN-5's pull request's CI key in the fixture.
func linkedCIKey() cacheKey {
	p := boardViewFixture().Columns[1].Cards[0].PR
	return prCIKey("", p.Repo, p.PR.ID, p.PR.Source.Commit)
}

func TestAFailedCIReadCostsOnlyTheWord(t *testing.T) {
	opts, _, ci := boardListDash(t)
	ci.err = errors.New("the build server said no")
	s := listSession(t, opts, 160, 45)
	s.cursorTo(isCard("SYN-5"))
	sc := s.screen()
	if s.m.err != nil || sc.contains("the build server said no") {
		t.Errorf("a failed CI read raised a banner (err=%v):\n%s", s.m.err, sc)
	}
	if !sc.contains("CI could not be read") || !sc.contains("The card's description.") {
		t.Errorf("the detail should keep the issue and say the CI could not be read:\n%s", sc)
	}
	if strings.Contains(s.m.status, "failed") {
		t.Errorf("the status line reports the CI failure: %q", s.m.status)
	}
	s.press("j", "k")
	if ci.calls != 1 {
		t.Errorf("a failed CI read was asked %d times, want 1: the failure is cached until r", ci.calls)
	}
}

func TestACIReadThatLandsEmptySaysNone(t *testing.T) {
	opts, _, ci := boardListDash(t)
	ci.word = ""
	s := listSession(t, opts, 160, 45)
	s.cursorTo(isCard("SYN-5"))
	if !s.screen().contains("1/2 ✓ · CI none") || ci.calls != 1 {
		t.Errorf("an empty CI word after %d reads:\n%s", ci.calls, s.screen())
	}
}

func TestACancelledCIReadIsNotCached(t *testing.T) {
	opts, _, _ := boardListDash(t)
	k := linkedCIKey()
	s := newSessionHolding(t, opts, 160, 45, holdKey(k))
	s.press("l", "b")
	s.cursorTo(isCard("SYN-5"))
	// The hold stays: the re-ask the cancellation's re-select sends is
	// held too, so the cache shows only what the cancellation itself filed.
	s.send(loadedMsg{key: k, err: context.Canceled, quiet: true})
	if _, _, ok := s.m.cache.get(k); ok {
		t.Error("a cancelled CI read was cached, pinning a failure on a card that never failed")
	}
	if s.m.err != nil {
		t.Errorf("a cancelled CI read raised %v", s.m.err)
	}
}

func TestAThrottledCIReadHealsOnTheBudgetAndStops(t *testing.T) {
	opts, _, ci := boardListDash(t)
	ci.err = &transport.StatusError{Code: 429, RetryAfter: time.Nanosecond}
	s := listSession(t, opts, 160, 45)
	s.cursorTo(isCard("SYN-5"))
	if want := 1 + maxSelfHeals; ci.calls != want {
		t.Errorf("a throttled CI read was asked %d times, want %d: once, then the self-heal budget", ci.calls, want)
	}
	k := linkedCIKey()
	if s.m.throttleTries[k] != maxSelfHeals {
		t.Errorf("throttleTries = %d, want the budget spent (%d)", s.m.throttleTries[k], maxSelfHeals)
	}
	if s.m.err != nil || !s.screen().contains("CI could not be read") {
		t.Errorf("a throttled CI read: err=%v\n%s", s.m.err, s.screen())
	}
	s.press("j", "k")
	if want := 1 + maxSelfHeals; ci.calls != want {
		t.Errorf("moving off and back re-sent a spent key: %d reads", ci.calls)
	}
	// A read that lands clears the budget.
	s.send(loadedMsg{key: k, value: "passed", quiet: true})
	if _, spent := s.m.throttleTries[k]; spent {
		t.Error("a landed CI read left its self-heal budget spent")
	}
}

func TestTheBoardsStatusCountsItsCards(t *testing.T) {
	opts, _, _ := boardListDash(t)
	s := listSession(t, opts, 160, 45)
	if !strings.HasPrefix(s.m.status, "13 cards, ") {
		t.Errorf("the board's status = %q, want 13 cards, as its pane title counts", s.m.status)
	}
	// Folded cards still count: the board holds them.
	s.press("enter")
	s.m.status = s.m.describe()
	if !strings.HasPrefix(s.m.status, "13 cards, ") {
		t.Errorf("with To Do folded the status = %q, want still 13 cards", s.m.status)
	}
	if !s.screen().contains("Board One 13") {
		t.Errorf("the pane title no longer agrees:\n%s", s.screen())
	}
}

func TestTheWheelOnABoardKnowsTheHeaderRow(t *testing.T) {
	opts, _, _ := boardListDash(t)
	s := listSession(t, opts, 100, 30)
	top := 2 // the tab row, then the header row
	bottom := top + s.m.listHeight()
	for _, tc := range []struct {
		y    int
		move bool
	}{{1, false}, {top, true}, {bottom, true}, {bottom + 1, false}} {
		s.m.list.Selected = 0
		s.send(wheelAt(5, tc.y, true))
		if moved := s.m.list.Selected != 0; moved != tc.move {
			t.Errorf("the wheel at row %d moved the list: %v, want %v", tc.y, moved, tc.move)
		}
	}
}

// The header row is server text, and is measured to be cut: an escape is
// zero cells to the measure and several once made visible, so a header made
// printable only AFTER it was fitted thought an escape-laden name was short
// and lost its ellipsis to padTo's plain cut.
func TestAnEscapeInTheHeaderIsMeasuredAsItIsDrawn(t *testing.T) {
	opts, seam, _ := boardListDash(t)
	seam.view.Board.Name = "E" + strings.Repeat("\x1b[31m", 20)
	s := listSession(t, opts, 60, 16)
	s.screen().assertWellFormed(t, 60, 16)
	if row := s.screen().row(1); !strings.HasSuffix(row, "…") {
		t.Errorf("an escape-laden header was cut without its ellipsis: %q", row)
	}
	if got := jiraBoardHeader(seam.view, nil); strings.Contains(got, "\x1b") {
		t.Errorf("the header kept an escape: %q", got)
	}
}
