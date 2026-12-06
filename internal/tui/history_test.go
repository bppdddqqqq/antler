package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// historyIssues is fakeIssues on a tracker that keeps a history. A wrapper
// rather than a method on fakeIssues, so every other test keeps a tracker
// WITHOUT one -- which is what pins that the row is absent there.
type historyIssues struct {
	*fakeIssues
	changes []tracker.Change
	total   int
	calls   int
}

func (h *historyIssues) History(_ context.Context, _ string) ([]tracker.Change, int, error) {
	h.calls++
	return h.changes, h.total, nil
}

// feedCode is fakeCode on a host that keeps an activity feed, for
// historyIssues' reason.
type feedCode struct {
	*fakeCode
	events []forge.Activity
	calls  int
}

func (f *feedCode) Feed(_ context.Context, _ forge.RepoRef, _ string, _ time.Time) ([]forge.Activity, error) {
	f.calls++
	return f.events, nil
}

// historyOptions is demoOptions on hosts that keep both, with formatters
// standing in for internal/cli's -- which line a change becomes is the CLI's
// answer, handed in, and this package only places the lines it is given.
func historyOptions(t *testing.T) (Options, *historyIssues, *feedCode) {
	t.Helper()
	opts := demoOptions(t)
	issues := &historyIssues{
		fakeIssues: opts.Issues.(*fakeIssues),
		changes: []tracker.Change{
			{When: "2026-10-14T09:12:00.000+0200", Author: tracker.User{DisplayName: "Ann"},
				Items: []tracker.ChangeItem{{Field: "status", From: "Open", To: "In Progress"}}},
			{When: "2026-10-14T10:40:00.000+0200", Author: tracker.User{DisplayName: "Bo"},
				Items: []tracker.ChangeItem{{Field: "assignee", To: "Ann"}}},
		},
		total: 5,
	}
	code := &feedCode{
		fakeCode: opts.Code.(*fakeCode),
		events: []forge.Activity{
			{When: time.Date(2026, 10, 14, 7, 12, 0, 0, time.UTC), Actor: forge.User{DisplayName: "Pat Sample"}, Kind: "opened"},
			{When: time.Date(2026, 10, 14, 9, 3, 0, 0, time.UTC), Actor: forge.User{DisplayName: "Reviewer One"}, Kind: "approved"},
		},
	}
	opts.Issues, opts.Code = issues, code
	opts.HistoryLines = func(c tracker.Change) []string {
		out := []string{c.When[:16] + "  " + c.Author.DisplayName}
		for _, it := range c.Items {
			out = append(out, "  "+it.Field+": "+it.From+" -> "+it.To)
		}
		return out
	}
	opts.ActivityLine = func(ev forge.Activity) string {
		return ev.When.Format("01-02 15:04") + "  " + ev.Actor.DisplayName + "  " + ev.Kind
	}
	return opts, issues, code
}

func TestTheIssueScreenShowsTheHistoryWhereTheTrackerKeepsOne(t *testing.T) {
	opts, _, _ := historyOptions(t)
	s := newSession(t, opts, 100, 24)
	s.press("1", "enter", "enter", "j", "j")
	s.assertFrame(t)
	sc := s.screen()
	for _, want := range []string{"History", "status: Open -> In Progress", "assignee:  -> Ann", "2 of 5 changes"} {
		if !sc.contains(want) {
			t.Errorf("the issue's history pane lacks %q:\n%s", want, sc)
		}
	}
}

// A truncated history must not read as a complete one: when the server did
// not say how many there are, the title says so rather than printing a
// count that looks total.
func TestAHistoryWithNoServerCountSaysMoreMayExist(t *testing.T) {
	opts, issues, _ := historyOptions(t)
	issues.total = -1
	s := newSession(t, opts, 100, 24)
	s.press("1", "enter", "enter", "j", "j")
	if sc := s.screen(); !sc.contains("2 changes; more may exist") {
		t.Errorf("an uncounted history reads as complete:\n%s", sc)
	}
}

func TestThePullRequestScreenShowsTheActivityWhereTheHostKeepsAFeed(t *testing.T) {
	opts, _, _ := historyOptions(t)
	s := newSession(t, opts, 100, 24)
	s.press("2", "j", "enter", "enter", "j", "j", "j")
	s.assertFrame(t)
	sc := s.screen()
	for _, want := range []string{"Activity", "Pat Sample  opened", "Reviewer One  approved"} {
		if !sc.contains(want) {
			t.Errorf("the pull request's activity pane lacks %q:\n%s", want, sc)
		}
	}
}

// A row that could only ever say "not supported" is not offered at all.
func TestNoHistoryOrActivityRowWhereTheHostKeepsNone(t *testing.T) {
	opts := demoOptions(t) // fakeIssues and fakeCode keep neither
	s := newSession(t, opts, 100, 24)
	s.press("1", "enter", "enter")
	if sc := s.screen(); sc.contains("History") {
		t.Errorf("a tracker with no history still offers the row:\n%s", sc)
	}
	s = newSession(t, opts, 100, 24)
	s.press("2", "j", "enter", "enter")
	if sc := s.screen(); sc.contains("Activity") {
		t.Errorf("a host with no feed still offers the row:\n%s", sc)
	}
}

// The reason the history is a row of its own and not part of a list's
// preview: walking a list must cost nothing it did not cost before. The
// activity read is the whole stream, which on a busy pull request is
// several pages.
func TestWalkingAListAsksForNoHistoryAndNoActivity(t *testing.T) {
	opts, issues, code := historyOptions(t)
	s := newSession(t, opts, 100, 24)
	s.press("1", "enter", "j", "k", "j")
	s = newSession(t, opts, 100, 24)
	s.press("2", "j", "enter", "j", "k", "enter", "j")
	if issues.calls != 0 || code.calls != 0 {
		t.Fatalf("walking the lists and the first rows asked for %d histories and %d feeds; want none",
			issues.calls, code.calls)
	}
	// And opening the row asks exactly once, however often the cursor
	// comes back to it: it is cached under its own key.
	s.press("j", "j", "k", "j")
	if code.calls != 1 {
		t.Errorf("the activity row asked %d times, want 1", code.calls)
	}
}

func TestTheHistoryAndActivityPanesLookLikeThis(t *testing.T) {
	for _, walk := range []struct {
		golden string
		keys   []string
	}{
		{"issue-history", []string{"1", "enter", "enter", "j", "j"}},
		{"pr-activity", []string{"2", "j", "enter", "enter", "j", "j", "j"}},
	} {
		t.Run(walk.golden, func(t *testing.T) {
			opts, _, _ := historyOptions(t)
			s := newSession(t, opts, 80, 24)
			s.press(walk.keys...)
			sc := s.screen()
			sc.assertWellFormed(t, 80, 24)
			sc.assertMatchesGolden(t, walk.golden)
		})
	}
}

// The formatters are the CLI's; this package must not grow its own. With
// none handed in, the rows are not offered -- rather than drawing a change
// in a second format nobody specified.
func TestNoFormatterMeansNoRow(t *testing.T) {
	opts, _, _ := historyOptions(t)
	opts.HistoryLines, opts.ActivityLine = nil, nil
	s := newSession(t, opts, 100, 24)
	s.press("1", "enter", "enter")
	if sc := s.screen(); strings.Contains(sc.String(), "History") {
		t.Errorf("a history row with no formatter:\n%s", sc)
	}
}
