package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/bppdddqqqq/antler/internal/ci"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/markup"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// G-P6: the detail panes read like the Overview -- titled sections, aligned
// labels, times said as ages -- not as `author=Pat Sample  state=open`,
// `--- reviewers ---` and a raw `2026-09-14T10:00:00`.

var detailNow = time.Date(2026, 9, 16, 12, 0, 0, 0, time.UTC)

// valueColumn is where the value starts on the row labelled label, or -1.
func valueColumn(rows []markup.Row, label string) int {
	for _, r := range rows {
		if strings.HasPrefix(r.Text, label+" ") {
			rest := strings.TrimLeft(r.Text[len(label):], " ")
			return len(r.Text) - len(rest)
		}
	}
	return -1
}

func headed(rows []markup.Row, text string) bool {
	for _, r := range rows {
		if r.Text == text && r.Style == "heading" {
			return true
		}
	}
	return false
}

func TestThePullRequestDetailReadsLikeTheOverview(t *testing.T) {
	pr := &forge.PullRequest{
		ID: 823, Title: "Fix the thing", State: "open", Draft: true,
		Author: forge.User{DisplayName: "Pat Sample"},
		Source: forge.Ref{Display: "feature/x"}, Target: forge.Ref{Display: "master"},
		Updated:     detailNow.Add(-3 * time.Hour),
		Description: "why it changed",
		Reviewers: []forge.Reviewer{
			{User: forge.User{DisplayName: "Reviewer One"}, Status: "approved", Approved: true},
			{User: forge.User{DisplayName: "Reviewer Two"}, Status: "needs-work"},
		},
	}
	d := renderPR(pr, detailNow)
	text := rowsText(d.Rows)
	for _, not := range []string{"author=", "state=", "--- reviewers", "--- description"} {
		if strings.Contains(text, not) {
			t.Errorf("the detail still reads %q:\n%s", not, text)
		}
	}
	for _, want := range []string{"Pat Sample", "feature/x → master", "open, draft", "1/2 approved, 1 needs-work",
		"3h ago", "Reviewer Two", "why it changed"} {
		if !strings.Contains(text, want) {
			t.Errorf("the detail lacks %q:\n%s", want, text)
		}
	}
	if !headed(d.Rows, "Reviewers (2)") || !headed(d.Rows, "Description") {
		t.Errorf("the sections are not headed as the Overview heads them:\n%s", text)
	}
	col := valueColumn(d.Rows, "Author")
	for _, label := range []string{"Branch", "State", "Reviews", "Updated"} {
		if got := valueColumn(d.Rows, label); got != col || col < 0 {
			t.Errorf("%s's value starts at %d, Author's at %d; they must line up:\n%s", label, got, col, text)
		}
	}
}

func TestTheIssueDetailReadsLikeTheOverview(t *testing.T) {
	issue := &tracker.Issue{
		Key: "PROJ-1", Summary: "a summary", Type: "Bug", Status: "Open", Priority: "High",
		Assignee: &tracker.User{DisplayName: "Ann"}, Reporter: &tracker.User{DisplayName: "Bo"},
		Updated:     "2026-09-16T09:00:00.000+0000",
		Description: tracker.Doc{Rows: markup.WikiToLines("it broke")},
	}
	comments := []tracker.Comment{{Author: tracker.User{DisplayName: "Ann"}, Created: "2026-09-01T10:00:00.000+0200",
		Body: tracker.Doc{Rows: markup.WikiToLines("a remark")}}}
	d := renderIssue(issue, comments, nil, detailNow)
	text := rowsText(d.Rows)
	for _, not := range []string{"type=", "assignee=", "--- description", "--- comments", "2026-09-01T10:00:00"} {
		if strings.Contains(text, not) {
			t.Errorf("the detail still reads %q:\n%s", not, text)
		}
	}
	// A week ago and more is a local date; within it, an age.
	for _, want := range []string{"Ann · 2026-09-01", "3h ago"} {
		if !strings.Contains(text, want) {
			t.Errorf("the detail lacks %q:\n%s", want, text)
		}
	}
	if !headed(d.Rows, "Description") || !headed(d.Rows, "Comments (1)") {
		t.Errorf("the sections are not headed:\n%s", text)
	}
	col := valueColumn(d.Rows, "Type")
	for _, label := range []string{"Status", "Priority", "Assignee", "Reporter", "Updated"} {
		if got := valueColumn(d.Rows, label); got != col || col < 0 {
			t.Errorf("%s's value starts at %d, Type's at %d:\n%s", label, got, col, text)
		}
	}
}

func TestWhenIsAnAgeForAWeekThenALocalDate(t *testing.T) {
	for _, c := range []struct {
		ago  time.Duration
		want string
	}{
		{10 * time.Second, "just now"},
		// formatAge's own steps: one vocabulary of ages, not two.
		{50 * time.Second, "1m ago"},
		{5 * time.Minute, "5m ago"},
		{3 * time.Hour, "3h ago"},
		{6 * 24 * time.Hour, "6d ago"},
		{8 * 24 * time.Hour, "2026-09-08"},
		{-2 * time.Hour, "2026-09-16"}, // ahead of the clock: a date, not "-2h ago"
	} {
		if got := when(detailNow.Add(-c.ago), detailNow); got != c.want {
			t.Errorf("when(%v ago) = %q, want %q", c.ago, got, c.want)
		}
	}
	// Said in the clock's own location: the program's is Local.
	cet := time.FixedZone("CET", 3600)
	if got := when(detailNow.Add(-30*24*time.Hour+11*time.Hour+30*time.Minute), detailNow.In(cet)); got != "2026-08-18" {
		t.Errorf("a date in another zone reads %q", got)
	}
	if when(time.Time{}, detailNow) != "" {
		t.Error("no time is said as something")
	}
}

// One moment reads the same in every pane that says one (P4-D's G): a
// thread said "2026-11-28", an issue comment "5d ago" and Needs you "167h
// ago", each of the same kind of thing. Every pane now says a moment through
// when: an age within the week, the local date before it.
func TestEveryPaneSaysAMomentTheSameWay(t *testing.T) {
	stampOf := func(at time.Time) string { return at.UTC().Format("2006-01-02T15:04:05.000-0700") }
	for _, c := range []struct {
		ago  time.Duration
		want string
	}{
		{5 * 24 * time.Hour, "5d ago"},
		{30 * time.Hour, "1d ago"},
		{30 * 24 * time.Hour, "2026-08-17"},
	} {
		at := detailNow.Add(-c.ago)
		said := map[string]string{}

		thread := renderThread(forge.Comment{ID: 1, Text: "x", Author: forge.User{DisplayName: "Ann"}, Created: at}, 80, detailNow)
		said["a pull request's thread"] = thread.Lines[0]
		said["an issue comment's head"] = commentHead(tracker.Comment{Author: tracker.User{DisplayName: "Ann"}, Created: stampOf(at)}, detailNow).Text
		said["the issue comments list"] = issueCommentRows([]tracker.Comment{{Created: stampOf(at)}}, detailNow)[0].Cells[0]
		said["an issue list sorted by updated"] = sortColumn(tracker.Issue{Updated: stampOf(at)}, "updated", detailNow)
		said["a pull request's detail"] = rowsText(renderPR(&forge.PullRequest{ID: 1, Updated: at}, detailNow).Rows)
		said["an issue's detail"] = rowsText(renderIssue(&tracker.Issue{Key: "P-1", Updated: stampOf(at)}, nil, nil, detailNow).Rows)
		said["a build's start"] = ciWhen(ci.Build{Started: at}, detailNow)

		c2 := newCache(func() time.Time { return detailNow })
		c2.put(overviewNeedsKey(""), NotificationReport{Rows: []Notification{{Reason: "YOU", Label: "PR #1",
			Title: "t", PR: &forge.PullRequest{ID: 1}, Needs: "review", Since: at}}})
		opts := Options{Code: &fakeCode{}, Issues: &fakeIssues{},
			OverviewNeeds: func(context.Context) (NotificationReport, error) { return NotificationReport{}, nil }}
		w := overviewWidget(c2, opts, widgetNeeds, true)
		said["Needs you"] = strings.Join(w.rows[0].Cells, " ")

		for where, text := range said {
			if !strings.Contains(text, c.want) {
				t.Errorf("%v ago, %s says %q, want %q as every other pane says it", c.ago, where, text, c.want)
			}
		}
	}
}
