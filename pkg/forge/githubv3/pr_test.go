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

// harness answers every request with the same body and records the paths
// asked for. The paths are asserted as well as the models: the conformance
// report reads them out of this package by AST walk, and a wrong one is
// invisible until a live run.
func harness(t *testing.T, body string) (*Adapter, *[]string) {
	t.Helper()
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.EscapedPath())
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
	return New(c, "github.com", "gh"), &asked
}

// A merged pull request is closed AND merged on GitHub, so reading `state`
// alone reports every merged one as declined. That is wrong in the direction
// that matters: it is the difference between "this shipped" and "this was
// rejected".
func TestAMergedPullRequestIsNotDeclined(t *testing.T) {
	for _, c := range []struct{ body, want string }{
		{`{"number":1,"state":"open","merged":false}`, "open"},
		{`{"number":1,"state":"closed","merged":true}`, "merged"},
		{`{"number":1,"state":"closed","merged":false}`, "declined"},
	} {
		a, _ := harness(t, c.body)
		pr, _, err := a.PR(context.Background(), forge.ParseRepoRef("o/r"), "1", false)
		if err != nil {
			t.Fatal(err)
		}
		if pr.State != c.want {
			t.Errorf("state = %q, want %q (from %s)", pr.State, c.want, c.body)
		}
	}
}

// `mergeable` is null while GitHub computes it, and null is not false.
// Reporting "cannot merge" for "not yet known" is the same class of error as
// reading a missing total as zero.
func TestAnUnknownMergeabilityIsNotAConflict(t *testing.T) {
	a, _ := harness(t, `{"number":1,"state":"open","mergeable":null}`)
	_, mc, err := a.PR(context.Background(), forge.ParseRepoRef("o/r"), "1", true)
	if err != nil {
		t.Fatal(err)
	}
	if mc.Conflicted {
		t.Error("an unknown mergeability was reported as a conflict")
	}
}

// Reviewers is a contract field: always an array, never null, because
// encoding/json marshals a nil slice as null and an agent's `.reviewers[]`
// errors on null but not on [].
func TestReviewersIsNeverNull(t *testing.T) {
	a, _ := harness(t, `{"number":1,"state":"open"}`)
	pr, _, err := a.PR(context.Background(), forge.ParseRepoRef("o/r"), "1", false)
	if err != nil {
		t.Fatal(err)
	}
	if pr.Reviewers == nil {
		t.Error("Reviewers is nil, which marshals as null")
	}
}

// The paths the conformance report reads.
func TestThePathsAreWhatTheReportExpects(t *testing.T) {
	for _, c := range []struct {
		name string
		body string
		call func(*Adapter) error
		want string
	}{
		{"PR", `{"number":7,"state":"open"}`, func(a *Adapter) error {
			_, _, err := a.PR(context.Background(), forge.ParseRepoRef("o/r"), "7", false)
			return err
		}, "/repos/o/r/pulls/7"},
		{"PRs", `[]`, func(a *Adapter) error {
			_, err := a.PRs(context.Background(), forge.ParseRepoRef("o/r"), forge.PRFilter{})
			return err
		}, "/repos/o/r/pulls"},
		{"Diff", `[]`, func(a *Adapter) error {
			_, err := a.Diff(context.Background(), forge.ParseRepoRef("o/r"), "7", "", 0, 0)
			return err
		}, "/repos/o/r/pulls/7/files"},
	} {
		a, asked := harness(t, c.body)
		if err := c.call(a); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if len(*asked) == 0 || (*asked)[0] != c.want {
			t.Errorf("%s asked %v, want %s first", c.name, *asked, c.want)
		}
	}
}

// A repo ref that is not owner/repo is refused by name rather than producing a
// path with a missing segment.
func TestARepoRefMustBeOwnerAndRepo(t *testing.T) {
	a, _ := harness(t, `{}`)
	if _, _, err := a.PR(context.Background(), forge.ParseRepoRef("just-one"), "1", false); err == nil {
		t.Error("a one-segment repo ref must be refused")
	}
	if _, _, err := a.PR(context.Background(), forge.ParseRepoRef("a/b/c"), "1", false); err == nil {
		t.Error("a three-segment repo ref must be refused")
	}
}

// The browser host is not the API host: a source configured against
// api.github.com is read at github.com.
func TestTheBrowserLinkIsNotTheApiHost(t *testing.T) {
	a := New(nil, "api.github.com", "gh")
	if got := a.webURL(forge.ParseRepoRef("o/r"), 7); got != "https://github.com/o/r/pull/7" {
		t.Errorf("webURL = %q", got)
	}
}

// statusHarness answers every request with one status code, so a refusal path
// can be graded rather than only the happy one.
func statusHarness(t *testing.T, code int, body string) *Adapter {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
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
	return New(c, "github.com", "gh")
}

// GitHub answers 404 -- not 403 -- for a private repository a token cannot
// see. That is deliberate on GitHub's part, so a token cannot probe for the
// existence of private repositories, and the consequence for a reader is that
// "no such repo" and "not yours" arrive identically.
//
// Measured the hard way: a correct repo name read as a typo for some time
// before the real cause turned up, a fine-grained token that did not list the
// repository. This is the GitLab 403 problem from the other side, and takes
// the same answer -- name both possibilities rather than guess.
func TestA404NamesBothThingsItCanMean(t *testing.T) {
	a := statusHarness(t, http.StatusNotFound, `{"message":"Not Found"}`)
	_, err := a.PRs(context.Background(), forge.ParseRepoRef("owner/repo"), forge.PRFilter{})
	if err == nil {
		t.Fatal("expected a refusal for a 404")
	}
	for _, want := range []string{"owner/repo", "does not exist", "cannot see it", "fine-grained"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal does not mention %q:\n  %v", want, err)
		}
	}
}

// pagingHarness serves `total` pull requests across pages, honouring per_page
// and page the way GitHub does -- including CAPPING per_page at 100, which is
// the behaviour the defect rested on.
func pagingHarness(t *testing.T, total int) (*Adapter, *[]string) {
	t.Helper()
	var queries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.RawQuery)
		per, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
		if per <= 0 || per > 100 {
			per = 100 // GitHub's cap, silently applied
		}
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		if page <= 0 {
			page = 1
		}
		start := (page - 1) * per
		var items []string
		for i := start; i < start+per && i < total; i++ {
			items = append(items, fmt.Sprintf(`{"number":%d,"state":"open"}`, i+1))
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, "[%s]", strings.Join(items, ","))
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
	return New(c, "github.com", "gh"), &queries
}

// GitHub caps per_page at 100 and ignores anything larger. The adapter set
// per_page to the whole limit and fetched ONE page, so `-n 300` silently
// fetched 100 -- and with state filtering done client-side over that window,
// `--state merged` reported 0 on a repository that has merged pull requests.
// Nothing said the window was the reason.
func TestAListLargerThanGitHubsPageSizeIsPaged(t *testing.T) {
	a, queries := pagingHarness(t, 250)
	got, err := a.PRs(context.Background(), forge.ParseRepoRef("owner/repo"), forge.PRFilter{Limit: 250})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 250 {
		t.Errorf("asked for 250 and got %d -- the fetch stopped at one page", len(got))
	}
	if len(*queries) < 3 {
		t.Errorf("made %d request(s); 250 at GitHub's cap of 100 needs 3", len(*queries))
	}
	for _, q := range *queries {
		if strings.Contains(q, "per_page=250") {
			t.Errorf("asked GitHub for per_page=250, which it caps to 100 and ignores: %q", q)
		}
	}
}

// A listing that stopped at the limit may have matches beyond it, and the
// state filter runs client-side over exactly that window -- so `--state
// merged` can answer 0 while merged pull requests exist further down. No
// error accompanies it, which is what makes it the dangerous shape.
//
// The adapter is the only thing that knows which way the fetch ended, so it
// records it and the caller can say so.
func TestAListingRecordsWhetherTheLimitStoppedIt(t *testing.T) {
	repo := forge.ParseRepoRef("owner/repo")

	bounded, _ := pagingHarness(t, 250)
	if _, err := bounded.PRs(context.Background(), repo, forge.PRFilter{Limit: 100}); err != nil {
		t.Fatal(err)
	}
	if !bounded.ListTruncated() {
		t.Error("stopped at the limit with 150 more to fetch, and did not record it")
	}
	if _, b, err := bounded.PagedPRs(context.Background(), repo, forge.PRFilter{Limit: 100}); err != nil || !b.Truncated {
		t.Errorf("PagedPRs bound = %+v, %v; want truncated", b, err)
	}

	complete, _ := pagingHarness(t, 40)
	if _, err := complete.PRs(context.Background(), repo, forge.PRFilter{Limit: 100}); err != nil {
		t.Fatal(err)
	}
	if complete.ListTruncated() {
		t.Error("the server ran out at 40 of a possible 100: that is the end of the list, not a bounded answer")
	}
	if _, b, err := complete.PagedPRs(context.Background(), repo, forge.PRFilter{Limit: 100}); err != nil || b.Truncated {
		t.Errorf("PagedPRs bound = %+v, %v; want not truncated", b, err)
	}
}

// GitHub's LIST endpoint does not send `merged`. It sends "merged": null and
// carries merged_at instead; only the single-PR endpoint sends the boolean.
// Reading `merged` alone therefore classified every merged pull request in a
// LISTING as declined -- the difference between "this shipped" and "this was
// rejected", which is the direction that matters.
//
// Measured against this toolchain's own repository: 61 merged and 5 declined
// were reported as 0 merged and 66 declined.
//
// TestAMergedPullRequestIsNotDeclined did not catch it, and could not: its
// fixtures are the single-PR shape and it calls PR, never PRs. A hand-written
// payload reproduced the belief instead of the server's answer.
func TestAMergedPullRequestInAListingIsNotDeclined(t *testing.T) {
	repo := forge.ParseRepoRef("o/r")
	for _, c := range []struct {
		name, body, want string
	}{
		{
			"merged: the list shape carries merged_at and a null merged",
			`[{"number":97,"state":"closed","merged":null,"merged_at":"2026-09-21T14:29:43Z"}]`,
			"merged",
		},
		{
			"declined: closed with no merged_at at all",
			`[{"number":5,"state":"closed","merged":null,"merged_at":null}]`,
			"declined",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, _ := harness(t, c.body)
			got, err := a.PRs(context.Background(), repo, forge.PRFilter{Limit: 10})
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 {
				t.Fatalf("got %d rows, want 1", len(got))
			}
			if got[0].State != c.want {
				t.Errorf("state = %q, want %q", got[0].State, c.want)
			}
		})
	}
}

// A pull request that is not open has no meaningful mergeability, and GitHub
// returns null for it. This adapter built a MergeCheck anyway, and a null
// `mergeable` left CanMerge false -- so `antler pr 97` on a MERGED pull request
// printed "mergeable=false", which reads as "this cannot be merged" about
// something that already was.
//
// Bitbucket's adapter has gated on state since it was written
// (`!withMergeCheck || pr.State != "open"`). This one only gated on the flag.
func TestNoMergeCheckForAPullRequestThatIsNotOpen(t *testing.T) {
	for _, c := range []struct {
		name, body string
		wantCheck  bool
	}{
		{"open", `{"number":1,"state":"open","mergeable":true}`, true},
		{"merged", `{"number":1,"state":"closed","merged":true,"mergeable":null}`, false},
		{"declined", `{"number":1,"state":"closed","mergeable":null}`, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, _ := harness(t, c.body)
			_, mc, err := a.PR(context.Background(), forge.ParseRepoRef("o/r"), "1", true)
			if err != nil {
				t.Fatal(err)
			}
			if got := mc != nil; got != c.wantCheck {
				t.Errorf("merge check present = %v, want %v", got, c.wantCheck)
			}
		})
	}
}

// The zero value costs no identity lookup -- the sibling of the test the
// bitbucketv1 and gitlabv4 adapters both carry, missing here until now.
//
// It matters more here than on either sibling: githubv3.Me is NOT memoised,
// where bitbucketv1.Me and gitlabv4's own Me() are. An unconditional Me()
// call guarded only by a later check would therefore add a request to EVERY
// listing rather than once per process, and nothing but this test would
// notice -- the risk WantsReviewer's zero-cost promise exists to prevent, on
// the one adapter where getting it wrong is cheapest to miss and most
// expensive to run.
func TestNoReviewerFilterAddsNothingToTheQueryAndCostsNoExtraRequest(t *testing.T) {
	a, asked := harness(t, `[]`)
	if _, err := a.PRs(context.Background(), forge.ParseRepoRef("o/r"), forge.PRFilter{State: "open"}); err != nil {
		t.Fatal(err)
	}
	if len(*asked) != 1 {
		t.Fatalf("asked %v, want exactly 1 request -- an identity lookup for an unasked-for filter is a request nobody wanted", *asked)
	}
}

// #250: the unknown is said, not only kept out of Conflicted, so a merge can
// tell "not yet" from "no".
func TestAnUnknownMergeabilityIsReportedAsPending(t *testing.T) {
	a, _ := harness(t, `{"number":1,"state":"open","mergeable":null}`)
	_, mc, err := a.PR(context.Background(), forge.ParseRepoRef("o/r"), "1", true)
	if err != nil {
		t.Fatal(err)
	}
	if !mc.Pending || mc.CanMerge {
		t.Errorf("merge check = %+v, want Pending and not CanMerge", mc)
	}
	b, _ := harness(t, `{"number":1,"state":"open","mergeable":false}`)
	_, mc, _ = b.PR(context.Background(), forge.ParseRepoRef("o/r"), "1", true)
	if mc.Pending {
		t.Error("a decided `false` was reported as pending")
	}
}
