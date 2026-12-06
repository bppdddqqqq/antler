package jirav2

import (
	"context"
	"testing"
)

func TestCommentsMapAuthorAndBody(t *testing.T) {
	a, asked := harness(t, `{"comments":[
	  {"id":"1","author":{"name":"a.person","displayName":"A Person"},
	   "created":"2026-09-02T09:00:00.000+0000",
	   "updated":"2026-09-02T09:00:00.000+0000",
	   "body":"h2. Note\n\nlooks fine"}]}`)
	cs, _, err := a.Comments(context.Background(), "ABC-1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 1 || cs[0].Author.DisplayName != "A Person" || cs[0].ID != "1" {
		t.Fatalf("comments = %+v", cs)
	}
	if cs[0].Body.Rows[0].Style != "heading" {
		t.Fatalf("body rows = %+v, want the heading converted", cs[0].Body.Rows)
	}
	if want := "/rest/api/2/issue/ABC-1/comment"; (*asked)[0] != want {
		t.Fatalf("asked %v, want %s", *asked, want)
	}
}

// limit is the server's page size, not a slice bound applied afterwards --
// the same rule forge.Code.Comments states for its own limit.
func TestCommentsSendTheLimitToTheServer(t *testing.T) {
	a, asked := requestHarness(t, `{"comments":[]}`)
	if _, _, err := a.Comments(context.Background(), "ABC-1", 25); err != nil {
		t.Fatal(err)
	}
	if got := (*asked)[0].Query().Get("maxResults"); got != "25" {
		t.Fatalf("maxResults = %q, want 25", got)
	}
}

func TestCommentsOmitTheLimitWhenUnset(t *testing.T) {
	a, asked := requestHarness(t, `{"comments":[]}`)
	if _, _, err := a.Comments(context.Background(), "ABC-1", 0); err != nil {
		t.Fatal(err)
	}
	if got := (*asked)[0].Query().Get("maxResults"); got != "" {
		t.Fatalf("maxResults = %q, want it absent so the server's default applies", got)
	}
}

// Once limit bounds a page, len(comments) and the server's own total answer
// different questions -- one comment came back, but four exist. A total that
// silently fell back to len() would report "1 of 1" on an issue that
// actually has four comments, understating it exactly the way the printed
// line must not.
func TestCommentsReportTheServersOwnTotalNotLen(t *testing.T) {
	a, _ := harness(t, `{"total":4,"comments":[
	  {"id":"1","author":{"name":"a.person","displayName":"A Person"},
	   "created":"2026-09-02T09:00:00.000+0000",
	   "body":"only one page came back"}]}`)
	cs, total, err := a.Comments(context.Background(), "ABC-1", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 1 {
		t.Fatalf("comments = %+v, want exactly the one page", cs)
	}
	if total != 4 {
		t.Fatalf("total = %d, want the server's reported 4, not len(comments) = %d", total, len(cs))
	}
}

// A response with no "total" field at all -- nothing on Data Center omits
// it, but the interface makes no promise for every future implementer --
// falls back to len(comments), the same fallback the Python implementation's own
// cmd_comments uses.
func TestCommentsFallBackToLenWhenTheServerOmitsTotal(t *testing.T) {
	a, _ := harness(t, `{"comments":[
	  {"id":"1","author":{"name":"a.person","displayName":"A Person"},
	   "created":"2026-09-02T09:00:00.000+0000",
	   "body":"no total field here"}]}`)
	cs, total, err := a.Comments(context.Background(), "ABC-1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != len(cs) {
		t.Fatalf("total = %d, want it to fall back to len(comments) = %d", total, len(cs))
	}
}
