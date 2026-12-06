package bitbucketv1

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
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// activityHarness serves `total` COMMENTED activities, newest first as
// Bitbucket does, paged by start and limit, never more than pageMax a page
// whatever limit asks -- the server's own ceiling, so a walk has to follow
// nextPageStart to see the rest. Comment ids count down from 500+total, so
// the newest is the highest.
func activityHarness(t *testing.T, total, pageMax int) (*Adapter, *[]string) {
	t.Helper()
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.RawQuery)
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if limit <= 0 {
			limit = 25
		}
		limit = min(limit, pageMax)
		start, _ := strconv.Atoi(r.URL.Query().Get("start"))
		var values []string
		for i := start; i < start+limit && i < total; i++ {
			id := 500 + total - i
			values = append(values, fmt.Sprintf(`{"id": %d, "action": "COMMENTED", "createdDate": %d,
				"user": {"name": "a.dev"},
				"comment": {"id": %d, "text": "c%d", "author": {"name": "a.dev"}, "createdDate": %d, "comments": []}}`,
				id, 1757000000000+int64(id), id, id, 1757000000000+int64(id)))
		}
		end := start + len(values)
		page := fmt.Sprintf(`"isLastPage": %t`, end >= total)
		if end < total {
			page += fmt.Sprintf(`, "nextPageStart": %d`, end)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"start": %d, "size": %d, %s, "values": [%s]}`, start, len(values), page, strings.Join(values, ","))
	}))
	t.Cleanup(srv.Close)
	c, err := transport.New(config.Target{Name: "t", Host: strings.TrimPrefix(srv.URL, "http://"), CredentialKey: "k", Kind: "bitbucket"},
		secret.Credentials(secret.Fake{"k": "token"}), transport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSchemeForTest("http", srv.Client())
	return New(c, "code.example.invalid", "test-code"), &asked
}

var _ forge.CommentPager = (*Adapter)(nil)

// D3: the activities endpoint was read once and isLastPage ignored, so a pull
// request busier than one page lost its OLDEST threads -- Bitbucket lists
// newest first -- with nothing to say so. Forty activities on pages of
// twenty-five are two pages, and both are read.
func TestCommentsReadEveryPageOfTheActivities(t *testing.T) {
	a, asked := activityHarness(t, 40, 25)
	cs, b, err := a.PagedComments(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), "932", 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 40 || b.Truncated {
		t.Fatalf("got %d threads, truncated %v; want all 40 and not truncated (asked %v)", len(cs), b.Truncated, *asked)
	}
	if cs[39].ID != 501 {
		t.Errorf("the last thread is #%d, want #501, the oldest, from the second page", cs[39].ID)
	}
	if !b.NewestFirst {
		t.Error("NewestFirst = false; Bitbucket lists newest first, so a cut walk loses the oldest")
	}
	if len(*asked) != 2 || (*asked)[0] != "limit=100" || !strings.Contains((*asked)[1], "start=25") {
		t.Errorf("asked %v, want limit=100 first (the request it always was), then start=25", *asked)
	}
}

// A walk the limit stops while the server still lists more says so -- and
// asks the second page only for what the limit has left.
func TestALimitMidListIsTruncated(t *testing.T) {
	a, asked := activityHarness(t, 40, 25)
	cs, b, err := a.PagedComments(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), "932", 30)
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 30 || !b.Truncated {
		t.Fatalf("got %d threads, truncated %v; want 30 and truncated", len(cs), b.Truncated)
	}
	if len(*asked) != 2 || !strings.Contains((*asked)[1], "limit=5") {
		t.Errorf("asked %v, want the second page to ask for the 5 the limit had left", *asked)
	}
	// Comments is the same walk without the bound.
	plain, err := a.Comments(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), "932", 30)
	if err != nil || len(plain) != 30 {
		t.Fatalf("Comments = %d threads, %v; want the same 30", len(plain), err)
	}
}

// A limit that lands exactly on the last activity is not a cut: the server
// said that page was the last.
func TestALimitAtTheEndIsNotTruncated(t *testing.T) {
	a, _ := activityHarness(t, 40, 25)
	cs, b, err := a.PagedComments(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), "932", 40)
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 40 || b.Truncated {
		t.Fatalf("got %d threads, truncated %v; want 40 and not truncated", len(cs), b.Truncated)
	}
}
