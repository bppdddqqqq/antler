package bitbucketv1

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// pagedHarness answers the activities endpoint one page per `start`, and
// records every query it was asked, because how far the feed reads is the
// thing under test.
func pagedHarness(t *testing.T, pages map[string]string) (*Adapter, *[]string) {
	t.Helper()
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.RawQuery)
		body, ok := pages[r.URL.Query().Get("start")]
		if !ok {
			t.Errorf("unexpected page: %s", r.URL.RawQuery)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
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

// The shape measured on Bitbucket Data Center: a thread posted long ago whose
// activity keeps its own old stamp, carrying a reply, an edit and a
// resolution that all happened after the cursor. The newest page holds only
// an approval, so a read that stopped at the first event at or before the
// cursor would never see the second page -- and would report one event
// where four happened.
const feedNewestPage = `{"isLastPage":false,"nextPageStart":1,"values":[
  {"id":9,"action":"APPROVED","createdDate":1757000900000,"user":{"name":"b.dev"}}
]}`

const feedOldestPage = `{"isLastPage":true,"values":[
  {"id":1,"action":"COMMENTED","commentAction":"ADDED","createdDate":1757000000000,"user":{"name":"a.dev"},
   "comment":{"id":501,"text":"why this way","createdDate":1757000000000,"updatedDate":1757000700000,
     "author":{"name":"a.dev"},
     "resolvedDate":1757000800000,"resolver":{"name":"b.dev"},"threadResolved":true,
     "comments":[
       {"id":502,"text":"because","createdDate":1757000600000,"updatedDate":1757000600000,"author":{"name":"b.dev"},"comments":[]}
     ]}}
]}`

func TestTheFeedReadsPastTheCursorBecauseARepliesStampIsItsThreads(t *testing.T) {
	a, asked := pagedHarness(t, map[string]string{"": feedNewestPage, "1": feedOldestPage})
	cursor := time.UnixMilli(1757000500000)
	evs, err := a.Feed(context.Background(), forge.ParseRepoRef("OTHER/repo-one"), "7", cursor)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range evs {
		got = append(got, e.Kind+"/"+e.CommentAction+"@"+e.Actor.Name)
	}
	want := "comment/replied@b.dev comment/edited@a.dev comment/resolved@b.dev approved/@b.dev"
	if strings.Join(got, " ") != want {
		t.Fatalf("events = %s\nwant      %s", strings.Join(got, " "), want)
	}
	if len(*asked) != 2 || (*asked)[0] != "limit=100" || (*asked)[1] != "limit=100&start=1" {
		t.Fatalf("asked %q, want the first page bare and the second at nextPageStart", *asked)
	}
	if evs[0].Comment == nil || evs[0].Comment.ID != 502 {
		t.Fatalf("the reply event carries %+v, want the reply itself", evs[0].Comment)
	}
}

func TestTheFeedWithNoCursorIsEverythingOldestFirst(t *testing.T) {
	a, _ := pagedHarness(t, map[string]string{"": feedNewestPage, "1": feedOldestPage})
	evs, err := a.Feed(context.Background(), forge.ParseRepoRef("OTHER/repo-one"), "7", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 5 {
		t.Fatalf("got %d events, want the thread's posting plus its reply, edit and resolution, and the approval", len(evs))
	}
	if evs[0].CommentAction != "added" || evs[0].Comment.ID != 501 {
		t.Fatalf("first event %+v, want the thread being posted", evs[0])
	}
	for i := 1; i < len(evs); i++ {
		if evs[i].When.Before(evs[i-1].When) {
			t.Fatalf("event %d is older than event %d", i, i-1)
		}
	}
}

// The cursor is exclusive: an event stamped exactly at it was in the last
// answer, and handing it back would repeat it to a caller feeding the cursor
// round.
func TestAnEventAtTheCursorIsNotRepeated(t *testing.T) {
	a, _ := pagedHarness(t, map[string]string{"": feedNewestPage, "1": feedOldestPage})
	evs, err := a.Feed(context.Background(), forge.ParseRepoRef("OTHER/repo-one"), "7", time.UnixMilli(1757000900000))
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 0 {
		t.Fatalf("got %d events at a cursor equal to the newest, want none", len(evs))
	}
}

// A nextPageStart that does not advance would be the same page forever.
func TestAPageThatDoesNotAdvanceEndsTheRead(t *testing.T) {
	a, asked := pagedHarness(t, map[string]string{
		"": `{"isLastPage":false,"nextPageStart":0,"values":[{"id":1,"action":"APPROVED","createdDate":1757000000000,"user":{"name":"b.dev"}}]}`,
	})
	if _, err := a.Feed(context.Background(), forge.ParseRepoRef("OTHER/repo-one"), "7", time.Time{}); err != nil {
		t.Fatal(err)
	}
	if len(*asked) != 1 {
		t.Fatalf("asked %d pages, want 1", len(*asked))
	}
}

func TestAFeedPastThePageCeilingIsRefusedNotCut(t *testing.T) {
	pages := map[string]string{"": `{"isLastPage":false,"nextPageStart":1,"values":[]}`}
	for i := 1; i <= feedMaxPages; i++ {
		pages[strconv.Itoa(i)] = `{"isLastPage":false,"nextPageStart":` + strconv.Itoa(i+1) + `,"values":[]}`
	}
	a, _ := pagedHarness(t, pages)
	_, err := a.Feed(context.Background(), forge.ParseRepoRef("OTHER/repo-one"), "7", time.Time{})
	if err == nil || !strings.Contains(err.Error(), "more than") {
		t.Fatalf("err = %v, want a refusal naming the ceiling", err)
	}
}
