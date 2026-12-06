package githubv3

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

// commentHarness serves a pull request's two comment listings -- the
// conversation on /issues/7/comments and the review comments on
// /pulls/7/comments -- oldest first, paged by page and per_page and capped at
// 100 a page as GitHub caps it, with a Link rel="next" while more follow.
// Conversation ids start at 1, review ids at 10001.
func commentHarness(t *testing.T, convo, review int) (*Adapter, *[]string) {
	t.Helper()
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path+"?"+r.URL.RawQuery)
		total, base := convo, 0
		if strings.Contains(r.URL.Path, "/pulls/") {
			total, base = review, 10000
		}
		per, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
		if per <= 0 {
			per = 30
		}
		per = min(per, 100)
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		if page <= 0 {
			page = 1
		}
		var items []string
		for i := (page - 1) * per; i < page*per && i < total; i++ {
			items = append(items, fmt.Sprintf(`{"id": %d, "body": "c", "user": {"login": "a"}, "created_at": "2026-09-10T10:00:00Z"}`, base+i+1))
		}
		if page*per < total {
			w.Header().Set("Link", fmt.Sprintf(`<http://x%s?page=%d>; rel="next"`, r.URL.Path, page+1))
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, "[%s]", strings.Join(items, ","))
	}))
	t.Cleanup(srv.Close)
	c, err := transport.New(config.Target{Name: "gh", Kind: "github", Host: strings.TrimPrefix(srv.URL, "http://"), CredentialKey: "k"},
		secret.Credentials(secret.Fake{"k": "tok"}), transport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSchemeForTest("http", srv.Client())
	return New(c, "github.com", "gh"), &asked
}

var _ forge.CommentPager = (*Adapter)(nil)

// D3: each listing was read once, so a conversation past one page lost its
// NEWEST comments -- GitHub lists oldest first -- with nothing to say so.
// 150 conversation comments are two pages of 100, and both are read.
func TestCommentsReadEveryPageOfBothListings(t *testing.T) {
	a, asked := commentHarness(t, 150, 30)
	cs, b, err := a.PagedComments(context.Background(), forge.ParseRepoRef("o/r"), "7", 200)
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 180 || b.Truncated {
		t.Fatalf("got %d comments, truncated %v; want 180 and not truncated (asked %v)", len(cs), b.Truncated, *asked)
	}
	if cs[149].ID != 150 || cs[150].ID != 10001 {
		t.Errorf("comments 150 and 151 are #%d and #%d, want the conversation's last (#150) then the review's first", cs[149].ID, cs[150].ID)
	}
	if b.NewestFirst {
		t.Error("NewestFirst = true; GitHub lists oldest first, so a cut walk loses the newest")
	}
	if len(*asked) != 3 {
		t.Errorf("asked %v, want two conversation pages and one review page", *asked)
	}
}

// A limit that stops either listing while it has more says so.
func TestALimitMidListIsTruncated(t *testing.T) {
	a, _ := commentHarness(t, 150, 30)
	cs, b, err := a.PagedComments(context.Background(), forge.ParseRepoRef("o/r"), "7", 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 130 || !b.Truncated {
		t.Fatalf("got %d comments, truncated %v; want 100 of the conversation, all 30 review comments, and truncated", len(cs), b.Truncated)
	}
	// The review listing alone being cut is a cut too.
	a, _ = commentHarness(t, 10, 150)
	if _, b, err = a.PagedComments(context.Background(), forge.ParseRepoRef("o/r"), "7", 100); err != nil || !b.Truncated {
		t.Fatalf("a review listing cut at 100 of 150: truncated %v, %v", b.Truncated, err)
	}
}

func TestALimitAtTheEndIsNotTruncated(t *testing.T) {
	a, _ := commentHarness(t, 100, 100)
	_, b, err := a.PagedComments(context.Background(), forge.ParseRepoRef("o/r"), "7", 100)
	if err != nil || b.Truncated {
		t.Fatalf("100 of 100 in each listing: truncated %v, %v; want not truncated", b.Truncated, err)
	}
}
