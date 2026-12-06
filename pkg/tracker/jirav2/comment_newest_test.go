package jirav2

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// commentServer serves an issue's `total` comments, ids 1001 upward and
// created a minute apart, by startAt and maxResults. ordered says whether it
// honours orderBy=-created; a server that does not answers oldest first
// whatever was asked, as Jira does without the parameter.
func commentServer(t *testing.T, total int, ordered bool) (*Adapter, *[]string) {
	t.Helper()
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		asked = append(asked, r.URL.RawQuery)
		start, _ := strconv.Atoi(q.Get("startAt"))
		max, _ := strconv.Atoi(q.Get("maxResults"))
		if max <= 0 {
			max = 50
		}
		ids := make([]int, 0, total)
		for i := 1; i <= total; i++ {
			ids = append(ids, i)
		}
		if ordered && q.Get("orderBy") == "-created" {
			for i, j := 0, len(ids)-1; i < j; i, j = i+1, j-1 {
				ids[i], ids[j] = ids[j], ids[i]
			}
		}
		var page []string
		for i := start; i < start+max && i < len(ids); i++ {
			n := ids[i]
			page = append(page, fmt.Sprintf(`{"id": "%d", "author": {"name": "a", "displayName": "A"},
				"created": "2026-09-02T%02d:%02d:00.000+0000", "body": "comment %d"}`, 1000+n, n/60, n%60, n))
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"startAt": %d, "maxResults": %d, "total": %d, "comments": [%s]}`, start, max, total, strings.Join(page, ","))
	}))
	t.Cleanup(srv.Close)
	c, err := transport.New(config.Target{Name: "t", Kind: "jira", Host: strings.TrimPrefix(srv.URL, "http://"), CredentialKey: "k"},
		secret.Credentials(secret.Fake{"k": "tok"}), transport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSchemeForTest("http", srv.Client())
	return New(c, ""), &asked
}

// D8: Comments asked with no order, Jira answered oldest first, and a cap of
// fifty kept the OLDEST fifty -- the newest comments, the ones being read for,
// were the ones missing. It asks newest first and hands them back oldest
// first, the order tracker.Issues promises.
func TestCommentsKeepTheNewestAndReturnThemOldestFirst(t *testing.T) {
	a, asked := commentServer(t, 120, true)
	cs, total, err := a.Comments(context.Background(), "ABC-1", 50)
	if err != nil {
		t.Fatal(err)
	}
	if total != 120 || len(cs) != 50 || cs[0].ID != "1071" || cs[49].ID != "1120" {
		t.Fatalf("got %d of %d, %s to %s; want the newest 50, 1071 to 1120", len(cs), total, cs[0].ID, cs[len(cs)-1].ID)
	}
	if len(*asked) != 1 || !strings.Contains((*asked)[0], "orderBy=-created") {
		t.Fatalf("asked %v, want one request with orderBy=-created", *asked)
	}
}

// orderBy has not been measured on every server this reads. One that ignores
// it answers with the oldest page, which the page's own order shows, and then
// the newest are asked for by where they start.
func TestCommentsFromAServerThatIgnoresTheOrderAreStillTheNewest(t *testing.T) {
	a, asked := commentServer(t, 120, false)
	cs, total, err := a.Comments(context.Background(), "ABC-1", 50)
	if err != nil {
		t.Fatal(err)
	}
	if total != 120 || len(cs) != 50 || cs[0].ID != "1071" || cs[49].ID != "1120" {
		t.Fatalf("got %d of %d, %s to %s; want the newest 50, 1071 to 1120 (asked %v)", len(cs), total, cs[0].ID, cs[len(cs)-1].ID, *asked)
	}
	if len(*asked) != 2 || !strings.Contains((*asked)[1], "startAt=70") {
		t.Fatalf("asked %v, want the newest page asked for by its start", *asked)
	}
}

// Every comment on one page is oldest first whichever way the server read the
// order, and costs one request.
func TestCommentsThatFitOnePageAreOldestFirst(t *testing.T) {
	for _, ordered := range []bool{true, false} {
		a, asked := commentServer(t, 3, ordered)
		cs, total, err := a.Comments(context.Background(), "ABC-1", 50)
		if err != nil {
			t.Fatal(err)
		}
		if total != 3 || len(cs) != 3 || cs[0].ID != "1001" || cs[2].ID != "1003" || len(*asked) != 1 {
			t.Fatalf("ordered %v: got %+v of %d, asked %v", ordered, cs, total, *asked)
		}
	}
}
