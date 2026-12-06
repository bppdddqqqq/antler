package githubv3

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

func harness(t *testing.T, body string, repos ...string) (*Adapter, *[]string) {
	t.Helper()
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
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
	if len(repos) == 0 {
		repos = []string{"o/r"}
	}
	return New(c, "gh", repos), &asked
}

// A page carrying BOTH kinds, which is the only shape that grades the filter.
// A fixture of issues alone would pass while checking none of it, which is the
// corpus blind spot this repo records twice.
const mixedPage = `[
  {"number":1,"title":"a real issue","state":"open","user":{"login":"a"}},
  {"number":2,"title":"a pull request","state":"open","user":{"login":"a"},
   "pull_request":{"url":"https://api.github.com/repos/o/r/pulls/2"}},
  {"number":3,"title":"another issue","state":"closed","user":{"login":"b"}},
  {"number":4,"title":"another pull request","state":"closed","user":{"login":"b"},
   "pull_request":{"url":"https://api.github.com/repos/o/r/pulls/4"}}
]`

// TestPullRequestsAreNotIssues is the sharpest thing in this package.
//
// GET /repos/{owner}/{repo}/issues returns pull requests as well as issues --
// measured at 54 of 68 against this toolchain's own repository. An unfiltered
// listing is not subtly wrong, it is 79% wrong, and every wrong row looks
// exactly like a right one: a real number, a real title, a real author.
func TestPullRequestsAreNotIssues(t *testing.T) {
	a, _ := harness(t, mixedPage)
	got, _, err := a.Search(context.Background(), tracker.Query{Project: "o/r"}, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d rows, want 2 -- a pull request came back as an issue", len(got))
	}
	for _, i := range got {
		if strings.Contains(i.Summary, "pull request") {
			t.Errorf("row %q is a pull request", i.Summary)
		}
	}
}

// The limit bounds ISSUES, not items. Asking for 1 from a page whose first two
// entries are an issue and a pull request must return the one issue, not stop
// after counting two rows.
func TestTheLimitCountsIssuesNotItems(t *testing.T) {
	a, _ := harness(t, mixedPage)
	got, _, err := a.Search(context.Background(), tracker.Query{Project: "o/r"}, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d issues, want 2", len(got))
	}
	if got[0].Key != "o/r#1" || got[1].Key != "o/r#3" {
		t.Errorf("keys %q, %q -- want o/r#1 and o/r#3, the two that are issues", got[0].Key, got[1].Key)
	}
}

// Issue() refuses a pull request by name. /issues/{n} answers for both, since
// the numbering is shared, so asking for a pull request's number succeeds at
// the server and would hand back something the caller did not ask for.
func TestIssueRefusesAPullRequestByName(t *testing.T) {
	a, _ := harness(t, `{"number":2,"title":"a pull request","state":"open",
	  "pull_request":{"url":"https://api.github.com/repos/o/r/pulls/2"}}`)
	_, err := a.Issue(context.Background(), "o/r#2", nil)
	if err == nil {
		t.Fatal("a pull request must not come back as an issue")
	}
	if !strings.Contains(err.Error(), "pull request") || !strings.Contains(err.Error(), "antler pr") {
		t.Errorf("refusal %q should say what it is and where to read it", err)
	}
}

// A bare number is ambiguous with more than one repository configured, and is
// refused rather than guessed at -- guessing is how somebody comments on the
// wrong issue.
func TestABareNumberIsRefusedWhenAmbiguous(t *testing.T) {
	a, _ := harness(t, `{}`, "o/one", "o/two")
	if _, err := a.Issue(context.Background(), "42", nil); err == nil {
		t.Fatal("a bare number with two repositories configured must be refused")
	}
	single, _ := harness(t, `{"number":42,"title":"t","state":"open"}`, "o/one")
	if _, err := single.Issue(context.Background(), "42", nil); err != nil {
		t.Errorf("a bare number with one repository configured must resolve: %v", err)
	}
}

// No total, rather than the page size. GitHub paginates with a Link header and
// sends no count, so reporting len() would print "2 matching; showing 2" on a
// repository with hundreds.
func TestTheTotalIsUnknownRatherThanThePageSize(t *testing.T) {
	a, _ := harness(t, mixedPage)
	_, total, err := a.Search(context.Background(), tracker.Query{Project: "o/r"}, 50)
	if err != nil {
		t.Fatal(err)
	}
	if total != TotalUnknown {
		t.Errorf("total = %d, want TotalUnknown (%d)", total, TotalUnknown)
	}
}

// #145: --sprint used to be read by nothing here, so the request sent with it
// was byte-identical to the one sent without it and `antler issues --sprint`
// printed the whole issue list under a flag saying it narrowed to the open
// sprint. GitHub has milestones, not sprints, and mapping one onto the other
// would be a false equivalence -- so it is refused by name, before any
// request, in GitLab's shape.
func TestASprintFilterIsRefusedByNameBeforeAnyRequest(t *testing.T) {
	a, asked := harness(t, mixedPage)
	got, _, err := a.Search(context.Background(), tracker.Query{Project: "o/r", Sprint: true}, 10)
	if err == nil {
		t.Fatalf("a sprint filter was answered with %d issues; GitHub has no sprint, so this is the "+
			"whole list under a title claiming it was narrowed", len(got))
	}
	if !strings.Contains(err.Error(), "sprint") {
		t.Errorf("refusal %q does not name the sprint", err)
	}
	if len(*asked) != 0 {
		t.Errorf("asked %v before refusing", *asked)
	}
}

// pagedHarness answers /issues by its page parameter, so a test can put the
// first issue behind a page that is nothing but pull requests.
func pagedHarness(t *testing.T, pages map[string]string) (*Adapter, *[]string) {
	t.Helper()
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		body, ok := pages[r.URL.Query().Get("page")]
		if !ok {
			body = `[]`
		}
		_, _ = w.Write([]byte(body))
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
	return New(c, "gh", []string{"o/r"}), &asked
}

func pullRequestsPage(from, n int) string {
	var b strings.Builder
	b.WriteString("[")
	for i := 0; i < n; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `{"number":%d,"title":"pr","state":"open","pull_request":{"url":"u"}}`, from+i)
	}
	b.WriteString("]")
	return b.String()
}

// #267: `antler issues -n 1` printed "showing 0" on a repository with open
// issues, because the newest item was a pull request and one page of `limit`
// items was all that was read. The limit is a count of ISSUES, so the listing
// walks pages until it has that many or the server runs out.
func TestAListingWalksPastPagesOfPullRequests(t *testing.T) {
	a, asked := pagedHarness(t, map[string]string{
		"1": pullRequestsPage(100, 100),
		"2": `[{"number":7,"title":"the issue","state":"open"}]`,
	})
	got, _, err := a.Search(context.Background(), tracker.Query{Project: "o/r"}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Key != "o/r#7" {
		t.Fatalf("got %v, want the one issue behind a page of pull requests", got)
	}
	if len(*asked) != 2 {
		t.Errorf("asked %d pages, want 2: %v", len(*asked), *asked)
	}
	for _, q := range *asked {
		if !strings.Contains(q, "per_page=100") {
			t.Errorf("request %q should ask for GitHub's largest page", q)
		}
	}
}

// A short page is the last one: the walk stops there rather than asking for a
// page the server has already said does not exist.
func TestAListingStopsAtAShortPage(t *testing.T) {
	a, asked := pagedHarness(t, map[string]string{"1": mixedPage})
	got, _, err := a.Search(context.Background(), tracker.Query{Project: "o/r"}, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || len(*asked) != 1 {
		t.Errorf("got %d issues from %d requests, want 2 from 1", len(got), len(*asked))
	}
}

// A sort is sent as the server's own `sort` or refused by name. It used to be
// sent for "updated" alone and silently dropped for every other name, so
// `--sort priority` printed a listing under a title claiming an order GitHub
// was never asked for.
func TestASortGitHubCannotDoIsRefusedAndOneItCanIsSent(t *testing.T) {
	for _, name := range []string{"priority", "key", "summary", "assignee", "status"} {
		t.Run(name, func(t *testing.T) {
			a, asked := harness(t, `[]`)
			_, _, err := a.Search(context.Background(), tracker.Query{Project: "o/r", OrderBy: name}, 20)
			if err == nil || !strings.Contains(err.Error(), "Available: created, updated") {
				t.Fatalf("want a refusal listing what GitHub can order by, got %v", err)
			}
			if len(*asked) != 0 {
				t.Errorf("the refusal made %d request(s)", len(*asked))
			}
		})
	}
	for _, name := range []string{"updated", "created"} {
		a, asked := harness(t, `[]`)
		if _, _, err := a.Search(context.Background(), tracker.Query{Project: "o/r", OrderBy: name}, 20); err != nil {
			t.Fatal(err)
		}
		if len(*asked) != 1 || !strings.Contains((*asked)[0], "sort="+name) || !strings.Contains((*asked)[0], "direction=desc") {
			t.Errorf("%s: asked %v", name, *asked)
		}
	}
}
