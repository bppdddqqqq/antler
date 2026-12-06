package tui

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/markup"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// A count is never a cap drawn as the total (D8).
func TestACountNeverDrawsTheCapAsTheTotal(t *testing.T) {
	for _, c := range []struct {
		n    int
		b    *listBound
		want string
	}{
		{50, nil, "50"},
		{50, searchBound(50, 50, 312), "50 of 312"},
		{50, searchBound(50, 50, 50), "50"},
		{50, searchBound(50, 50, -1), "50+"},
		{12, searchBound(12, 50, -1), "12"},
		{3, &listBound{total: -1, more: true}, "3+"},
		{40, &listBound{total: -1}, "40"},
	} {
		if got := countText(c.n, c.b); got != c.want {
			t.Errorf("countText(%d, %+v) = %q, want %q", c.n, c.b, got, c.want)
		}
	}
}

// manyIssues is n issues, PROJ-1000 upward.
func manyIssues(n int) []tracker.Issue {
	out := make([]tracker.Issue, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, issueFor(fmt.Sprintf("PROJ-%d", 1000+i), fmt.Sprintf("Ticket %d", i), "Open", "", ""))
	}
	return out
}

// cappedIssues is a Jira source whose searches come back full -- fifty of
// the 312 the server counts -- and whose issue has 120 comments of which the
// newest fifty are read.
func cappedIssues() *fakeIssues {
	detail := issueFor("PROJ-1000", "Ticket 0", "Open", "", "")
	comments := make([]tracker.Comment, 0, jiraSearchLimit)
	for i := 71; i <= 120; i++ {
		comments = append(comments, tracker.Comment{ID: fmt.Sprint(9000 + i), Author: tracker.User{DisplayName: "Ann"},
			Created: fmt.Sprintf("2026-09-14T10:%02d:00.000+0200", i%60),
			Body:    tracker.Doc{Rows: markup.WikiToLines(fmt.Sprintf("Comment %d.", i))}})
	}
	return &fakeIssues{issues: manyIssues(jiraSearchLimit), total: 312, issue: &detail,
		comments: comments, commentTotal: 120}
}

// The issue list the brief names: fifty issues of 312 say so in the pane's
// title and on the status row, where they said "50" and "50 rows".
//
// Regenerate with: go test ./internal/tui/ -run TestACappedListSaysNOfM -update
func TestACappedListSaysNOfM(t *testing.T) {
	opts := demoOptions(t)
	opts.Issues = cappedIssues()
	s := newSession(t, opts, 80, 24)
	s.press("1", "enter")
	sc := s.screen()
	sc.assertWellFormed(t, 80, 24)
	if !strings.Contains(sc.row(0), "50 of 312") || !strings.Contains(sc.row(23), "50 of 312 rows") {
		t.Errorf("the list's title or status row draws the cap as the total:\n%s", sc)
	}
	sc.assertMatchesGolden(t, "issues-capped")
}

// The tab count the brief names: a section's tab says "(50 of 312)", and a
// code section whose listing the host says was cut says "(2+)".
func TestACappedSectionsTabSaysNOfM(t *testing.T) {
	opts := dashOptions(t, assignedSection, mineSection)
	opts.Issues = cappedIssues()
	opts.Code = &pagedCode{fakeCode: opts.Code.(*fakeCode), cut: true}
	s := newSession(t, opts, 120, 24)
	s.press("l")
	sc := s.screen()
	sc.assertWellFormed(t, 120, 24)
	if !strings.Contains(sc.row(0), "Assigned to me (50 of 312)") || !strings.Contains(sc.row(0), "Mine (2+)") {
		t.Errorf("a tab draws a cap as the total: %q", sc.row(0))
	}
}

// A capped comment thread says which comments it left out, where they would
// be: the newest fifty of 120 are shown, oldest first, under a line saying
// the 70 older ones were not loaded.
//
// Regenerate with: go test ./internal/tui/ -run TestACappedCommentThreadSaysWhatItLeftOut -update
func TestACappedCommentThreadSaysWhatItLeftOut(t *testing.T) {
	opts := demoOptions(t)
	opts.Issues = cappedIssues()
	s := newSession(t, opts, 80, 24)
	s.press("1", "enter", "enter", "j", "enter")
	sc := s.screen()
	sc.assertWellFormed(t, 80, 24)
	if !sc.contains("(70 older comments not loaded)") || !strings.Contains(sc.row(0), "50 of 120") {
		t.Errorf("the thread does not say what it left out:\n%s", sc)
	}
	sc.assertMatchesGolden(t, "issue-comments-capped")
}

// The pull request's threads say what the host's walk left unread, in the
// words `antler pr comments` uses, and the count is a floor.
//
// Regenerate with: go test ./internal/tui/ -run TestACutPullRequestThreadSaysSo -update
func TestACutPullRequestThreadSaysSo(t *testing.T) {
	opts := demoOptions(t)
	opts.Code = &pagedCode{fakeCode: opts.Code.(*fakeCode), cut: true}
	s := newSession(t, opts, 80, 24)
	s.press("2", "j", "enter", "enter", "j", "j", "enter")
	if sc := s.screen(); !sc.contains("(first 100 read; more exist") || !strings.Contains(sc.row(0), "1+") {
		t.Errorf("the threads do not say the walk was cut:\n%s", sc)
	}
	// On the note, the pane says it whole.
	s.press("j")
	sc := s.screen()
	sc.assertWellFormed(t, 80, 24)
	if !sc.contains("oldest threads are not") {
		t.Errorf("the note's detail does not say which threads are missing:\n%s", sc)
	}
	sc.assertMatchesGolden(t, "threads-capped")
}

// pagedCode is fakeCode as a forge.PRPager and forge.CommentPager whose every
// listing the host says was cut -- newest first, as Bitbucket lists -- or not.
type pagedCode struct {
	*fakeCode
	cut bool
}

func (p *pagedCode) PagedPRs(ctx context.Context, repo forge.RepoRef, f forge.PRFilter) ([]forge.PullRequest, forge.Bound, error) {
	prs, err := p.PRs(ctx, repo, f)
	return prs, forge.Bound{Truncated: p.cut, NewestFirst: true}, err
}

func (p *pagedCode) PagedComments(ctx context.Context, repo forge.RepoRef, id string, limit int) ([]forge.Comment, forge.Bound, error) {
	cs, err := p.Comments(ctx, repo, id, limit)
	return cs, forge.Bound{Truncated: p.cut, NewestFirst: true}, err
}

// A board read capped at internal/cli's two hundred cards says so on its tab
// and its status row: the server counted the board's whole query, and
// JiraBoardView.Total -- which reached the view and was never drawn -- is
// that count.
func TestACappedBoardSaysNOfM(t *testing.T) {
	opts, seam := boardDash(t)
	seam.view.Total = 312
	s := newSession(t, opts, 120, 30)
	s.press("l")
	sc := s.screen()
	sc.assertWellFormed(t, 120, 30)
	if !strings.Contains(sc.row(0), "[Board One (13 of 312)]") || !strings.Contains(sc.row(29), "13 of 312 cards") {
		t.Errorf("the board draws its cap as its total:\n%s", sc)
	}
}

// The one-request read's comments are the OLDEST page, so what a full one
// left out is the newer comments, and the line says so after the newest
// shown rather than above the oldest.
func TestTheEmbeddedPagesMissingCommentsAreTheNewer(t *testing.T) {
	cs := []tracker.Comment{{ID: "1", Body: tracker.Doc{Rows: markup.WikiToLines("first")}}}
	rows := boundedCommentRows(cs, &listBound{total: 3}, detailNow)
	if last := rows[len(rows)-1].Text; last != "(2 newer comments not loaded)" {
		t.Errorf("the last row is %q, want the newer comments named after the newest shown", last)
	}
	rows = boundedCommentRows(cs, commentsBound(1, 2), detailNow)
	if first := rows[0].Text; first != "(1 older comment not loaded)" {
		t.Errorf("the first row is %q, want the older comment named above the oldest shown", first)
	}
	if got := boundedCommentRows(cs, commentsBound(1, 1), detailNow); len(got) != len(commentRows(cs, detailNow)) {
		t.Errorf("every comment loaded, and a line was added: %+v", got)
	}
}
