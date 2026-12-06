package jirav2

import (
	"context"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// changelogIssue is the shape Data Center answered with on 2026-10-12, cut to
// what History reads plus the stored from/to it deliberately does not: an
// assignee's stored value is an account KEY, which identifies nobody.
const changelogIssue = `{"key": "PROJ-1", "fields": {"summary": "s"}, "changelog": {
  "startAt": 0, "maxResults": 2, "total": 7, "histories": [
    {"id": "1", "created": "2026-07-14T09:49:59.619+0200",
     "author": {"name": "a.one", "displayName": "One, A"},
     "items": [{"field": "assignee", "fieldtype": "jira",
                "from": null, "fromString": null, "to": "JIRAUSER1", "toString": "Two, B"}]},
    {"id": "2", "created": "2026-07-15T09:40:29.000+0200",
     "author": {"name": "b.two", "displayName": "Two, B"},
     "items": [{"field": "status", "fieldtype": "jira",
                "from": "1", "fromString": "To Do", "to": "3", "toString": "In Dev"},
               {"field": "Sprint", "fieldtype": "custom",
                "from": "", "fromString": "", "to": "41", "toString": "Sprint 41"}]}
  ]}}`

// Data Center has no GET .../changelog (it answers 404, measured), so the
// history is the issue's own response with the changelog expanded -- one
// request -- and the count is the server's, so a page shorter than the
// history says so.
func TestHistoryIsTheExpandedChangelogInOneRequest(t *testing.T) {
	a, asked := requestHarness(t, changelogIssue)
	var iss tracker.Issues = a
	hr, ok := iss.(tracker.HistoryReader)
	if !ok {
		t.Fatal("the Jira adapter reads no history")
	}
	changes, total, err := hr.History(context.Background(), "PROJ-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(*asked) != 1 {
		t.Fatalf("made %d requests, want 1", len(*asked))
	}
	u := (*asked)[0]
	if u.Path != "/rest/api/2/issue/PROJ-1" || u.Query().Get("expand") != "changelog" {
		t.Fatalf("asked %s; want the issue with its changelog expanded", u)
	}
	if total != 7 || len(changes) != 2 {
		t.Fatalf("got %d of %d; want 2 of the server's 7", len(changes), total)
	}
	first := changes[0]
	if first.Author.DisplayName != "One, A" || first.When != "2026-07-14T09:49:59.619+0200" {
		t.Fatalf("first = %+v", first)
	}
	if got := first.Items[0]; got != (tracker.ChangeItem{Field: "assignee", To: "Two, B"}) {
		t.Fatalf("assignee move = %+v; want the displayed name, never the stored key", got)
	}
	if len(changes[1].Items) != 2 || changes[1].Items[0].From != "To Do" || changes[1].Items[1].Field != "Sprint" {
		t.Fatalf("second = %+v; want both items of one save, in order", changes[1])
	}
}
