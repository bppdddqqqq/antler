package tui

import (
	"testing"

	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// On Jira Cloud a person's id is their accountId, the same value Me() answers
// with. The board narrows to "the cards that are mine" by that id, so a card
// the viewer holds is found by their own id, and two people on a Cloud board
// are two rows rather than one nameless one (ids were empty there, and a row
// with no id is dropped).
func TestACloudBoardNarrowsToTheViewersCardsByAccountID(t *testing.T) {
	const me, other = "5b10ac8d82e05b22cc7d4ef5", "712020:0a1b2c3d"
	mine := JiraCard{Issue: tracker.Issue{Key: "ABC-1", Assignee: &tracker.User{ID: me, DisplayName: "A Person"}}}
	theirs := JiraCard{Issue: tracker.Issue{Key: "ABC-2", Assignee: &tracker.User{ID: other, DisplayName: "B Person"}}}

	if !cardIsFor(mine, assigneePick{Login: me}) || cardIsFor(theirs, assigneePick{Login: me}) {
		t.Fatal("narrowing to the viewer's accountId did not pick exactly their card")
	}
	rows := assigneeRows([]tracker.Issue{mine.Issue, theirs.Issue})
	if len(rows) != 2 {
		t.Fatalf("%d assignee rows for two Cloud users, want 2", len(rows))
	}
}
