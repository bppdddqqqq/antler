package githubv3

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// searchHarness answers /user, /search/issues and /pulls/{n} with the bodies a
// GitHub server would, and records every request with its query, because what
// the search was ASKED is the thing under test: a qualifier the adapter
// dropped would still return whatever rows the fixture carries.
func searchHarness(t *testing.T, search string, pulls map[string]string) (*Adapter, *[]*url.URL) {
	t.Helper()
	var asked []*url.URL
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u := *r.URL
		asked = append(asked, &u)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/user":
			_, _ = w.Write([]byte(`{"login":"a-developer"}`))
		case r.URL.Path == "/search/issues":
			_, _ = w.Write([]byte(search))
		case strings.HasPrefix(r.URL.Path, "/repos/o/r/pulls/"):
			body, ok := pulls[strings.TrimPrefix(r.URL.Path, "/repos/o/r/pulls/")]
			if !ok {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write([]byte(body))
		default:
			t.Errorf("unexpected request %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	c, err := transport.New(config.Target{
		Name: "gh", Kind: "github",
		Host:          strings.TrimPrefix(srv.URL, "http://"),
		CredentialKey: "k",
	}, secret.Credentials(secret.Fake{"k": "tok"}), transport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSchemeForTest("http", srv.Client())
	return New(c, "github.com", "gh"), &asked
}

func searchQuery(t *testing.T, asked []*url.URL) string {
	t.Helper()
	for _, u := range asked {
		if u.Path == "/search/issues" {
			return u.Query().Get("q")
		}
	}
	t.Fatalf("no search was sent; asked %v", asked)
	return ""
}

// Each "who" filter is sent as the qualifier measured on api.github.com
// (tests/fixtures/prfilter/cases.json), scoped to the repository and to pull
// requests, and the "mine" ones are filled from the credential's own login.
func TestAWhoFilterIsSentAsTheMeasuredSearchQualifier(t *testing.T) {
	for _, tc := range []struct {
		name   string
		filter forge.PRFilter
		want   string
	}{
		{"mine", forge.PRFilter{State: "open", AuthorMine: true},
			"repo:o/r is:pr is:open author:a-developer"},
		{"my reviews", forge.PRFilter{State: "open", ReviewerMine: true},
			"repo:o/r is:pr is:open review-requested:a-developer"},
		{"a named reviewer", forge.PRFilter{State: "open", Reviewer: "r-viewer"},
			"repo:o/r is:pr is:open review-requested:r-viewer"},
		{"mine, reviewed by somebody", forge.PRFilter{State: "open", AuthorMine: true, Reviewer: "r-viewer"},
			"repo:o/r is:pr is:open review-requested:r-viewer author:a-developer"},
		{"merged", forge.PRFilter{State: "merged", AuthorMine: true},
			"repo:o/r is:pr is:closed author:a-developer"},
		{"all", forge.PRFilter{State: "all", AuthorMine: true},
			"repo:o/r is:pr author:a-developer"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, asked := searchHarness(t, `{"total_count":0,"items":[]}`, nil)
			if _, err := a.PRs(context.Background(), forge.ParseRepoRef("o/r"), tc.filter); err != nil {
				t.Fatal(err)
			}
			if got := searchQuery(t, *asked); got != tc.want {
				t.Errorf("q = %q, want %q", got, tc.want)
			}
		})
	}
}

// A named reviewer needs no identity lookup: only the "mine" filters spend
// the /user request.
func TestANamedReviewerCostsNoIdentityLookup(t *testing.T) {
	a, asked := searchHarness(t, `{"total_count":0,"items":[]}`, nil)
	if _, err := a.PRs(context.Background(), forge.ParseRepoRef("o/r"),
		forge.PRFilter{State: "open", Reviewer: "r-viewer"}); err != nil {
		t.Fatal(err)
	}
	for _, u := range *asked {
		if u.Path == "/user" {
			t.Fatalf("asked /user for a filter naming somebody else: %v", *asked)
		}
	}
}

// A search hit is an issue, with no branches and no requested reviewers, so
// every hit is completed with the pull-request read. A row rendered from the
// hit alone would be a pull request from nowhere that nobody reviews.
func TestEverySearchHitIsCompletedWithItsPullRequest(t *testing.T) {
	a, asked := searchHarness(t,
		`{"total_count":2,"items":[{"number":7},{"number":3}]}`,
		map[string]string{
			"7": `{"number":7,"title":"seven","state":"open","head":{"ref":"feat/seven"},"base":{"ref":"master"},"requested_reviewers":[{"login":"r-viewer"}]}`,
			"3": `{"number":3,"title":"three","state":"open","draft":true,"head":{"ref":"feat/three"},"base":{"ref":"master"}}`,
		})
	prs, err := a.PRs(context.Background(), forge.ParseRepoRef("o/r"),
		forge.PRFilter{State: "draft+open", AuthorMine: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(prs) != 2 || prs[0].ID != 7 || prs[1].ID != 3 {
		t.Fatalf("got %+v, want 7 then 3, in the search's order", prs)
	}
	if prs[0].Source.Display != "feat/seven" || len(prs[0].Reviewers) != 1 {
		t.Errorf("row 7 = %+v, want its branch and its reviewer from the pull-request read", prs[0])
	}
	// One identity lookup, one search, one read per hit.
	if len(*asked) != 4 {
		t.Errorf("made %d requests (%v), want 4", len(*asked), *asked)
	}
}

// The draft and merged/declined filters run over the completed pull requests,
// exactly as they do over the listing.
func TestTheStateFilterRunsOverTheCompletedPullRequests(t *testing.T) {
	pulls := map[string]string{
		"1": `{"number":1,"state":"open","draft":true}`,
		"2": `{"number":2,"state":"open"}`,
		"3": `{"number":3,"state":"closed","merged":true}`,
		"4": `{"number":4,"state":"closed","merged":false}`,
	}
	for _, tc := range []struct {
		state  string
		search string
		want   []int64
	}{
		{"open", `{"total_count":2,"items":[{"number":1},{"number":2}]}`, []int64{2}},
		{"draft", `{"total_count":2,"items":[{"number":1},{"number":2}]}`, []int64{1}},
		{"merged", `{"total_count":2,"items":[{"number":3},{"number":4}]}`, []int64{3}},
		{"declined", `{"total_count":2,"items":[{"number":3},{"number":4}]}`, []int64{4}},
	} {
		t.Run(tc.state, func(t *testing.T) {
			a, _ := searchHarness(t, tc.search, pulls)
			prs, err := a.PRs(context.Background(), forge.ParseRepoRef("o/r"),
				forge.PRFilter{State: tc.state, AuthorMine: true})
			if err != nil {
				t.Fatal(err)
			}
			var got []int64
			for _, pr := range prs {
				got = append(got, pr.ID)
			}
			if len(got) != len(tc.want) || (len(got) > 0 && got[0] != tc.want[0]) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// Limit bounds what is completed, and a search with more behind the limit
// says so through ListTruncated rather than reading as the whole answer.
func TestLimitBoundsTheSearchAndReportsTruncation(t *testing.T) {
	a, asked := searchHarness(t,
		`{"total_count":5,"items":[{"number":1},{"number":2}]}`,
		map[string]string{
			"1": `{"number":1,"state":"open"}`,
			"2": `{"number":2,"state":"open"}`,
		})
	prs, err := a.PRs(context.Background(), forge.ParseRepoRef("o/r"),
		forge.PRFilter{State: "open", AuthorMine: true, Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(prs) != 2 {
		t.Fatalf("got %d rows, want 2", len(prs))
	}
	if !a.ListTruncated() {
		t.Error("ListTruncated() = false with 5 matching and 2 fetched")
	}
	if len(*asked) != 4 {
		t.Errorf("made %d requests (%v), want 4: /user, one search page, two reads", len(*asked), *asked)
	}
}

// A login is interpolated into the query, so one carrying a space or a colon
// would add a qualifier nobody asked for. It is refused before any request.
func TestALoginThatIsNotOneIsRefusedBeforeAnyRequest(t *testing.T) {
	for _, login := range []string{"r viewer", "is:merged", "a.reviewer", ""} {
		if login == "" {
			continue // the empty login is "no reviewer filter", not a bad one
		}
		a, asked := searchHarness(t, `{"total_count":0,"items":[]}`, nil)
		_, err := a.PRs(context.Background(), forge.ParseRepoRef("o/r"),
			forge.PRFilter{State: "open", Reviewer: login})
		if err == nil {
			t.Errorf("%q: no error, want a refusal", login)
		}
		if len(*asked) != 0 {
			t.Errorf("%q: asked %v before refusing", login, *asked)
		}
	}
}

// Two reviewer filters naming two different people are a contradiction, and
// are refused before anything is asked -- the identity lookup included.
func TestConflictingReviewerFiltersAreRefusedBeforeAnyRequest(t *testing.T) {
	a, asked := searchHarness(t, `{"total_count":0,"items":[]}`, nil)
	_, err := a.PRs(context.Background(), forge.ParseRepoRef("o/r"),
		forge.PRFilter{State: "open", Reviewer: "r-viewer", ReviewerMine: true})
	var conflict *forge.ConflictingReviewerFiltersError
	if !errors.As(err, &conflict) {
		t.Fatalf("err = %v, want a *forge.ConflictingReviewerFiltersError", err)
	}
	if len(*asked) != 0 {
		t.Errorf("asked %v before refusing", *asked)
	}
}
