package githubv3

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// Every event kind History names a field for, plus one it does not. labeled,
// closed and referenced are shapes measured on 2026-10-12; assigned and
// renamed are GitHub's documented ones.
const eventsPage = `[
 {"event":"labeled","actor":{"login":"a"},"created_at":"2026-10-01T10:00:00Z","label":{"name":"bug"}},
 {"event":"unlabeled","actor":{"login":"a"},"created_at":"2026-10-01T10:01:00Z","label":{"name":"bug"}},
 {"event":"assigned","actor":{"login":"a"},"created_at":"2026-10-01T10:02:00Z","assignee":{"login":"b"}},
 {"event":"renamed","actor":{"login":"b"},"created_at":"2026-10-01T10:03:00Z","rename":{"from":"old","to":"new"}},
 {"event":"closed","actor":{"login":"b"},"created_at":"2026-10-01T10:04:00Z","state_reason":"completed"},
 {"event":"referenced","actor":{"login":"b"},"created_at":"2026-10-01T10:05:00Z","commit_id":"abc123"}
]`

func TestHistoryNamesTheFieldEachEventMoved(t *testing.T) {
	a, asked := harness(t, eventsPage)
	changes, total, err := a.History(context.Background(), "#5")
	if err != nil {
		t.Fatal(err)
	}
	if len(*asked) != 1 || !strings.HasPrefix((*asked)[0], "/repos/o/r/issues/5/events?") {
		t.Fatalf("asked %v", *asked)
	}
	want := []tracker.ChangeItem{
		{Field: "label", To: "bug"},
		{Field: "label", From: "bug"},
		{Field: "assignee", To: "b"},
		{Field: "title", From: "old", To: "new"},
		{Field: "state", To: "closed (completed)"},
		{Field: "referenced", To: "abc123"},
	}
	if len(changes) != len(want) || total != len(want) {
		t.Fatalf("got %d changes, total %d; want %d of %d", len(changes), total, len(want), len(want))
	}
	for i, w := range want {
		if len(changes[i].Items) != 1 || changes[i].Items[0] != w {
			t.Errorf("event %d = %+v, want %+v", i, changes[i].Items, w)
		}
	}
	if changes[0].Author.DisplayName != "a" {
		t.Errorf("author = %+v", changes[0].Author)
	}
}

// GitHub sends no count. A full page may have a next one, so it reports the
// count unknown; only a short page is known to be the whole history.
func TestAFullPageOfEventsDoesNotClaimToBeTheWholeHistory(t *testing.T) {
	var b strings.Builder
	b.WriteString("[")
	for i := 0; i < historyPage; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `{"event":"labeled","actor":{"login":"a"},"created_at":"2026-10-01T10:00:00Z","label":{"name":"l%d"}}`, i)
	}
	b.WriteString("]")
	a, _ := harness(t, b.String())
	_, total, err := a.History(context.Background(), "#5")
	if err != nil {
		t.Fatal(err)
	}
	if total != TotalUnknown {
		t.Fatalf("total = %d on a full page; want TotalUnknown", total)
	}
}
