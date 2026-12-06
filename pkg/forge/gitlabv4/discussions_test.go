package gitlabv4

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

// discussionsHarness serves `total` discussions on one merge request, each
// holding one note whose id is 1000 + its position, and answers every other
// path the way writeHarness does. It pages the way GitLab does -- page and
// per_page, X-Next-Page empty on the last page, X-Total beside it -- except
// that it never serves more than `pageMax` a page, so a walk that asks for
// 100 still has to follow X-Next-Page to reach the 21st. GitLab's own
// default page is 20, which is what one unpaged read used to get.
func discussionsHarness(t *testing.T, total, pageMax int) (*Adapter, *recorder, *[]string) {
	t.Helper()
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if !strings.HasSuffix(r.URL.Path, "/discussions") {
			_, _ = w.Write([]byte(`{"iid": 7}`))
			return
		}
		asked = append(asked, r.URL.RawQuery)
		per, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
		if per <= 0 {
			per = 20
		}
		per = min(per, pageMax)
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		if page <= 0 {
			page = 1
		}
		var items []string
		start := (page - 1) * per
		for i := start; i < start+per && i < total; i++ {
			items = append(items, fmt.Sprintf(`{"id": "disc-%d", "notes": [{"id": %d, "body": "note %d", "system": false,
				"author": {"username": "a.dev", "name": "A Dev"}, "created_at": "2026-09-10T10:00:00.000Z"}]}`, i, 1000+i, i))
		}
		w.Header().Set("X-Total", strconv.Itoa(total))
		if start+per < total {
			w.Header().Set("X-Next-Page", strconv.Itoa(page+1))
		} else {
			w.Header().Set("X-Next-Page", "")
		}
		fmt.Fprintf(w, "[%s]", strings.Join(items, ","))
	}))
	t.Cleanup(srv.Close)
	c, err := transport.New(config.Target{
		Name: "t", Host: strings.TrimPrefix(srv.URL, "http://"), CredentialKey: "k", Kind: "gitlab",
	}, secret.Credentials(secret.Fake{"k": "token"}), transport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSchemeForTest("http", srv.Client())
	rec := &recorder{}
	return NewWriter(c, "code.example.invalid", "test-code", rec), rec, &asked
}

// D1: a reply to, or a resolution of, a note in any discussion past GitLab's
// first page failed with "no comment #N", because the walk that finds a
// note's discussion read one page with no per_page -- twenty discussions. The
// note here is the 43rd of 45, on the third page of twenty.
func TestAReplyFindsItsDiscussionOnTheThirdPage(t *testing.T) {
	a, rec, asked := discussionsHarness(t, 45, 20)
	if _, err := a.CommentPR(context.Background(), forge.ParseRepoRef("g/p"), "7",
		forge.CommentIntent{Body: "agreed", ReplyTo: 1042}); err != nil {
		t.Fatalf("a reply to a note on page 3 failed: %v", err)
	}
	if got := rec.last(t).path; !strings.HasSuffix(got, "/merge_requests/7/discussions/disc-42/notes") {
		t.Fatalf("the reply went to %s, want discussion disc-42", got)
	}
	if len(*asked) != 3 {
		t.Fatalf("asked %d pages %v, want 3 -- one each until the note turns up", len(*asked), *asked)
	}
	if !strings.Contains((*asked)[0], "per_page=100") {
		t.Errorf("the first page asked %q, want GitLab's largest page, per_page=100", (*asked)[0])
	}
}

func TestAResolutionFindsItsDiscussionOnTheThirdPage(t *testing.T) {
	a, rec, _ := discussionsHarness(t, 45, 20)
	if _, err := a.ResolveComment(context.Background(), forge.ParseRepoRef("g/p"), "7", 1044, true); err != nil {
		t.Fatalf("resolving a note on page 3 failed: %v", err)
	}
	if got := rec.last(t).path; !strings.HasSuffix(got, "/merge_requests/7/discussions/disc-44") {
		t.Fatalf("the resolution went to %s, want discussion disc-44", got)
	}
}

// A note on no page is still "no comment", after every page was read -- not
// after the first.
func TestANoteOnNoPageIsNamedAfterEveryPageIsRead(t *testing.T) {
	a, rec, asked := discussionsHarness(t, 45, 20)
	_, err := a.CommentPR(context.Background(), forge.ParseRepoRef("g/p"), "7",
		forge.CommentIntent{Body: "agreed", ReplyTo: 99})
	if err == nil || !strings.Contains(err.Error(), "no comment #99") {
		t.Fatalf("err = %v, want no comment #99", err)
	}
	if len(*asked) != 3 || len(rec.calls) != 0 {
		t.Fatalf("asked %v and sent %d, want all 3 pages read and nothing sent", *asked, len(rec.calls))
	}
}

var _ forge.CommentPager = (*Adapter)(nil)

// D3: Comments read one page of discussions, so a merge request busier than
// the limit lost its NEWEST threads -- GitLab lists discussions oldest first
// -- with nothing to say so. Thirty discussions on pages of twenty are two
// pages, and both are read.
func TestCommentsReadEveryPageOfTheDiscussions(t *testing.T) {
	a, _, asked := discussionsHarness(t, 30, 20)
	cs, b, err := a.PagedComments(context.Background(), forge.ParseRepoRef("g/p"), "7", 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 30 || b.Truncated {
		t.Fatalf("got %d threads, truncated %v; want all 30 and not truncated (asked %v)", len(cs), b.Truncated, *asked)
	}
	if cs[29].ID != 1029 {
		t.Errorf("the last thread is #%d, want #1029, the newest, from the second page", cs[29].ID)
	}
	if b.NewestFirst {
		t.Error("NewestFirst = true; GitLab lists discussions oldest first, so a cut walk loses the newest")
	}
}

// A walk the limit stops while the server still lists more says so.
func TestALimitMidListIsTruncated(t *testing.T) {
	a, _, _ := discussionsHarness(t, 45, 20)
	cs, b, err := a.PagedComments(context.Background(), forge.ParseRepoRef("g/p"), "7", 30)
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 30 || !b.Truncated {
		t.Fatalf("got %d threads, truncated %v; want 30 and truncated", len(cs), b.Truncated)
	}
}

// A limit that lands exactly on the last discussion is not a cut.
func TestALimitAtTheEndIsNotTruncated(t *testing.T) {
	a, _, _ := discussionsHarness(t, 40, 20)
	cs, b, err := a.PagedComments(context.Background(), forge.ParseRepoRef("g/p"), "7", 40)
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 40 || b.Truncated {
		t.Fatalf("got %d threads, truncated %v; want 40 and not truncated", len(cs), b.Truncated)
	}
}

// mrListHarness answers the merge-request listing with `total` merge requests
// per state, newest first, paged by page and per_page, X-Next-Page set while
// a page follows.
func mrListHarness(t *testing.T, total map[string]int) *Adapter {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		state := r.URL.Query().Get("state")
		per, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
		if per <= 0 {
			per = 20
		}
		var items []string
		for i := 0; i < per && i < total[state]; i++ {
			items = append(items, fmt.Sprintf(`{"iid": %d, "state": %q, "title": "t", "updated_at": "2026-09-%02dT10:00:00Z"}`,
				len(state)*100+i, state, 28-i%28))
		}
		if per < total[state] {
			w.Header().Set("X-Next-Page", "2")
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, "[%s]", strings.Join(items, ","))
	}))
	t.Cleanup(srv.Close)
	c, err := transport.New(config.Target{Name: "t", Host: strings.TrimPrefix(srv.URL, "http://"), CredentialKey: "k", Kind: "gitlab"},
		secret.Credentials(secret.Fake{"k": "token"}), transport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSchemeForTest("http", srv.Client())
	return New(c, "code.example.invalid", "test-code")
}

var _ forge.PRPager = (*Adapter)(nil)

// D8: a merge-request list said nothing when -n stopped it, so antler tui
// counted a full page as the whole. X-Next-Page is GitLab's word that more
// follow; the closed pseudo-state's two fetches cut back to the limit are a
// cut too.
func TestPagedPRsSaysWhenTheLimitStoppedIt(t *testing.T) {
	for _, c := range []struct {
		name  string
		total map[string]int
		state string
		want  bool
	}{
		{"more past the page", map[string]int{"opened": 8}, "open", true},
		{"the whole list", map[string]int{"opened": 3}, "open", false},
		{"closed, both short but cut to the limit", map[string]int{"merged": 3, "closed": 3}, "closed", true},
		{"closed, both short and under the limit", map[string]int{"merged": 1, "closed": 1}, "closed", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := mrListHarness(t, c.total)
			prs, b, err := a.PagedPRs(context.Background(), forge.ParseRepoRef("g/p"), forge.PRFilter{State: c.state, Limit: 5})
			if err != nil || b.Truncated != c.want || !b.NewestFirst || len(prs) > 5 {
				t.Fatalf("%d merge requests, bound %+v, %v; want truncated %v", len(prs), b, err, c.want)
			}
		})
	}
}
