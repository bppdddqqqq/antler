package gitlabv4

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// assertNoUnexpectedNulls marshals v -- an adapter's own decoded value, not a
// bare struct literal -- and fails for any JSON key whose own struct field
// lacks `omitempty` but whose marshaled value is the literal null. A field
// that is sometimes an array and sometimes null cannot be consumed without a
// special case at every access: an agent's `.reviewers[]` errors on null but
// not on []. It walks v's own json tags via reflection rather than naming
// each field by hand, so a field added later without omitempty is caught
// automatically.
func assertNoUnexpectedNulls(t *testing.T, v any) {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]json.RawMessage
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("%s did not unmarshal as a JSON object: %v", raw, err)
	}
	rt := reflect.TypeOf(v)
	for i := 0; i < rt.NumField(); i++ {
		f := rt.Field(i)
		tag := f.Tag.Get("json")
		if tag == "" || tag == "-" {
			continue
		}
		parts := strings.Split(tag, ",")
		name := parts[0]
		omitempty := false
		for _, opt := range parts[1:] {
			if opt == "omitempty" {
				omitempty = true
			}
		}
		if omitempty {
			continue
		}
		val, ok := got[name]
		if !ok {
			t.Errorf("%s: field %s (json %q) is missing from %s entirely; it carries no omitempty, so it should still be present",
				rt.Name(), f.Name, name, raw)
			continue
		}
		if string(val) == "null" {
			t.Errorf("%s: field %s (json %q) marshaled as null in %s; it carries no omitempty, so an empty slice or map must marshal as [] or {}, not null",
				rt.Name(), f.Name, name, raw)
		}
	}
}

func harness(t *testing.T, body string) (*Adapter, *[]string) {
	t.Helper()
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.EscapedPath())
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	c, err := transport.New(config.Target{Name: "t", Host: strings.TrimPrefix(srv.URL, "http://"), CredentialKey: "k", Kind: "gitlab"},
		secret.Credentials(secret.Fake{"k": "tok"}), transport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSchemeForTest("http", srv.Client())
	return New(c, "code.example.invalid", "test-code"), &asked
}

// requestHarness is the list-oriented sibling of harness above: it records the
// full request (path AND query string) that arrived, which the draft-filter
// and fetch-limit tests below need to assert against -- counting results
// alone would pass under a wrong implementation of either.
func requestHarness(t *testing.T, body string) (*Adapter, *[]*url.URL) {
	t.Helper()
	var asked []*url.URL
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u := *r.URL
		asked = append(asked, &u)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	c, err := transport.New(config.Target{Name: "t", Host: strings.TrimPrefix(srv.URL, "http://"), CredentialKey: "k", Kind: "gitlab"},
		secret.Credentials(secret.Fake{"k": "tok"}), transport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSchemeForTest("http", srv.Client())
	return New(c, "code.example.invalid", "test-code"), &asked
}

// The shape was read from the live API on 2026-09-12: an MR carries BOTH iid
// and id, state is "opened", and draft is first-class.
const oneMR = `{
  "id": 531324858, "iid": 255213, "state": "opened", "draft": false,
  "title": "Add the endpoint", "description": "body text",
  "updated_at": "2026-09-11T10:00:00.000Z",
  "source_branch": "feature/x", "target_branch": "master",
  "web_url": "https://code.example.invalid/group/project/-/merge_requests/255213",
  "author":    {"username": "a.dev", "name": "A Dev", "state": "active"},
  "reviewers": [{"username": "b.dev", "name": "B Dev", "state": "active"}]
}`

func TestTheModelIDIsTheIIDNotTheGlobalID(t *testing.T) {
	a, _ := harness(t, oneMR)
	pr, _, err := a.PR(context.Background(), forge.ParseRepoRef("group/project"), "255213", false)
	if err != nil {
		t.Fatal(err)
	}
	if pr.ID != 255213 {
		t.Fatalf("ID = %d, want the iid 255213 -- 531324858 is the global id and appears in no URL a human uses", pr.ID)
	}
}

func TestGitLabStateIsNormalised(t *testing.T) {
	a, _ := harness(t, oneMR)
	pr, _, err := a.PR(context.Background(), forge.ParseRepoRef("group/project"), "255213", false)
	if err != nil {
		t.Fatal(err)
	}
	if pr.State != "open" {
		t.Fatalf("State = %q, want %q -- GitLab says \"opened\"", pr.State, "open")
	}
}

func TestANestedNamespaceIsURLEncodedIntoOneSegment(t *testing.T) {
	a, asked := harness(t, oneMR)
	_, _, err := a.PR(context.Background(), forge.ParseRepoRef("group/subgroup/project"), "7", false)
	if err != nil {
		t.Fatal(err)
	}
	want := "/api/v4/projects/group%2Fsubgroup%2Fproject/merge_requests/7"
	if len(*asked) != 1 || (*asked)[0] != want {
		t.Fatalf("asked for %v, want [%s]", *asked, want)
	}
}

// mrList builds a merge_requests list body out of (iid, draft) pairs, all
// otherwise identical and all "opened" -- the shape a real listing returns
// before this adapter's client-side draft filter narrows it.
func mrList(pairs ...[2]any) string {
	var parts []string
	for _, p := range pairs {
		iid, draft := p[0], p[1]
		parts = append(parts, fmt.Sprintf(`{"id": 900000000, "iid": %d, "state": "opened", "draft": %v,
		 "title": "t", "description": "", "updated_at": "2026-09-11T10:00:00.000Z",
		 "source_branch": "s", "target_branch": "m", "web_url": "https://code.example.invalid/x",
		 "author": {"username": "a", "name": "A", "state": "active"}, "reviewers": []}`, iid, draft))
	}
	return "[" + strings.Join(parts, ",") + "]"
}

// TestPRsAppliesTheDraftFilterClientSide pins that a server response mixing
// draft and non-draft "opened" merge requests is narrowed by forge.PRFilter
// client-side, in both directions -- draft-only and open-only.
func TestPRsAppliesTheDraftFilterClientSide(t *testing.T) {
	body := mrList([2]any{1, true}, [2]any{2, false}, [2]any{3, true}, [2]any{4, false})

	a, asked := requestHarness(t, body)
	drafts, err := a.PRs(context.Background(), forge.ParseRepoRef("group/project"), forge.PRFilter{State: "draft"})
	if err != nil {
		t.Fatal(err)
	}
	if len(drafts) != 2 {
		t.Fatalf("draft filter: got %d results, want 2", len(drafts))
	}
	for _, pr := range drafts {
		if !pr.Draft {
			t.Fatalf("draft filter let a non-draft PR (iid %d) through", pr.ID)
		}
	}
	// "draft" is not a GitLab wire state -- it fetches the opened set and
	// narrows client-side, so the request must carry state=opened, and no
	// per_page at all when the filter set no Limit.
	if got := (*asked)[0].Query().Get("state"); got != "opened" {
		t.Fatalf("draft filter: state = %q, want %q", got, "opened")
	}
	if _, present := (*asked)[0].Query()["per_page"]; present {
		t.Fatalf("draft filter: per_page = %q, want absent (Limit was 0)", (*asked)[0].Query().Get("per_page"))
	}

	a2, asked2 := requestHarness(t, body)
	opens, err := a2.PRs(context.Background(), forge.ParseRepoRef("group/project"), forge.PRFilter{State: "open"})
	if err != nil {
		t.Fatal(err)
	}
	if len(opens) != 2 {
		t.Fatalf("open filter: got %d results, want 2", len(opens))
	}
	for _, pr := range opens {
		if pr.Draft {
			t.Fatalf("open filter let a draft PR (iid %d) through", pr.ID)
		}
	}
	if got := (*asked2)[0].Query().Get("state"); got != "opened" {
		t.Fatalf("open filter: state = %q, want %q", got, "opened")
	}
	if _, present := (*asked2)[0].Query()["per_page"]; present {
		t.Fatalf("open filter: per_page = %q, want absent (Limit was 0)", (*asked2)[0].Query().Get("per_page"))
	}
}

// TestPRsLimitReachesTheWire pins the fetch limit at the actual HTTP request,
// not merely at the result count -- a per-page value hardcoded to something
// else, or dropped entirely, would still return the right *number* of results
// from a short fixture body, so only the query string proves it.
func TestPRsLimitReachesTheWire(t *testing.T) {
	body := mrList([2]any{1, false}, [2]any{2, false})
	a, asked := requestHarness(t, body)
	_, err := a.PRs(context.Background(), forge.ParseRepoRef("group/project"), forge.PRFilter{Limit: 7})
	if err != nil {
		t.Fatal(err)
	}
	if len(*asked) != 1 {
		t.Fatalf("got %d requests, want 1", len(*asked))
	}
	got := (*asked)[0].Query().Get("per_page")
	if got != "7" {
		t.Fatalf("per_page = %q, want %q", got, "7")
	}
}

// TestPRFilterStateMapsToGitLabVocabulary pins the two names where GitLab's
// state vocabulary differs from the model's: "declined" in the model is
// GitLab's "closed", not a "declined" GitLab has never heard of.
func TestPRFilterStateMapsToGitLabVocabulary(t *testing.T) {
	for _, tc := range []struct {
		modelState string
		wantWire   string
	}{
		{"merged", "merged"},
		{"declined", "closed"},
	} {
		t.Run(tc.modelState, func(t *testing.T) {
			a, asked := requestHarness(t, "[]")
			_, err := a.PRs(context.Background(), forge.ParseRepoRef("group/project"), forge.PRFilter{State: tc.modelState})
			if err != nil {
				t.Fatal(err)
			}
			if len(*asked) != 1 {
				t.Fatalf("got %d requests, want 1", len(*asked))
			}
			got := (*asked)[0].Query().Get("state")
			if got != tc.wantWire {
				t.Fatalf("state = %q, want %q", got, tc.wantWire)
			}
		})
	}
}

// mergeableMR and blockedMR exercise merge_status, has_conflicts and
// detailed_merge_status -- unreachable by any test that only ever passes
// withMergeCheck=false.
const mergeableMR = `{
  "id": 531324858, "iid": 255213, "state": "opened", "draft": false,
  "title": "Add the endpoint", "description": "body text",
  "updated_at": "2026-09-11T10:00:00.000Z",
  "source_branch": "feature/x", "target_branch": "master",
  "web_url": "https://code.example.invalid/group/project/-/merge_requests/255213",
  "author": {"username": "a.dev", "name": "A Dev", "state": "active"},
  "reviewers": [],
  "merge_status": "can_be_merged", "has_conflicts": false,
  "detailed_merge_status": "mergeable"
}`

const blockedMR = `{
  "id": 531324858, "iid": 255213, "state": "opened", "draft": false,
  "title": "Add the endpoint", "description": "body text",
  "updated_at": "2026-09-11T10:00:00.000Z",
  "source_branch": "feature/x", "target_branch": "master",
  "web_url": "https://code.example.invalid/group/project/-/merge_requests/255213",
  "author": {"username": "a.dev", "name": "A Dev", "state": "active"},
  "reviewers": [],
  "merge_status": "cannot_be_merged", "has_conflicts": true,
  "detailed_merge_status": "conflict"
}`

func TestPRWithMergeCheckMergeable(t *testing.T) {
	a, _ := harness(t, mergeableMR)
	pr, mc, err := a.PR(context.Background(), forge.ParseRepoRef("group/project"), "255213", true)
	if err != nil {
		t.Fatal(err)
	}
	if mc == nil {
		t.Fatal("MergeCheck is nil, want one -- withMergeCheck was true and the PR is open")
	}
	if !mc.CanMerge {
		t.Fatalf("CanMerge = false, want true for merge_status=can_be_merged")
	}
	if mc.Conflicted {
		t.Fatalf("Conflicted = true, want false for has_conflicts=false")
	}
	if len(mc.Vetoes) != 0 {
		t.Fatalf("Vetoes = %v, want none -- detailed_merge_status was \"mergeable\"", mc.Vetoes)
	}
	// mergeableMR's own vetoes are absent -- a mergeable MR has no blockers --
	// and that must decode as an empty, non-nil slice, not the nil that leaves
	// it marshaling as null instead of []. See
	// TestDecodedMRAndMergeCheckHaveNoUnexpectedNulls for why that
	// distinction is a contract break, not a cosmetic one.
	if mc.Vetoes == nil {
		t.Error("mc.Vetoes is nil, want a non-nil empty slice so it marshals as [] rather than null")
	}
	// mergeableMR's own reviewers are [] too, which decodeMR only appends
	// to inside a loop -- the same shape of bug, on the other field.
	if pr.Reviewers == nil {
		t.Error("pr.Reviewers is nil, want a non-nil empty slice so it marshals as [] rather than null")
	}
	if len(pr.Reviewers) != 0 {
		t.Fatalf("pr.Reviewers = %+v, want none", pr.Reviewers)
	}
}

// TestDecodedMRAndMergeCheckHaveNoUnexpectedNulls drives the adapter over
// mergeableMR, whose reviewers and vetoes are both empty, and asserts that
// what actually comes back marshals with no non-omitempty field as null.
// This is the path a value actually travels -- decodeMR and PR's inline
// MergeCheck construction -- rather than a bare struct literal no decode
// function ever produces, and it still fails loudly if a future change
// forgets to initialise a new slice.
func TestDecodedMRAndMergeCheckHaveNoUnexpectedNulls(t *testing.T) {
	a, _ := harness(t, mergeableMR)
	pr, mc, err := a.PR(context.Background(), forge.ParseRepoRef("group/project"), "255213", true)
	if err != nil {
		t.Fatal(err)
	}
	assertNoUnexpectedNulls(t, *pr)
	assertNoUnexpectedNulls(t, *mc)
}

func TestPRWithMergeCheckBlocked(t *testing.T) {
	a, _ := harness(t, blockedMR)
	_, mc, err := a.PR(context.Background(), forge.ParseRepoRef("group/project"), "255213", true)
	if err != nil {
		t.Fatal(err)
	}
	if mc == nil {
		t.Fatal("MergeCheck is nil, want one -- withMergeCheck was true and the PR is open")
	}
	if mc.CanMerge {
		t.Fatalf("CanMerge = true, want false for merge_status=cannot_be_merged")
	}
	if !mc.Conflicted {
		t.Fatalf("Conflicted = false, want true for has_conflicts=true")
	}
	if len(mc.Vetoes) != 1 || mc.Vetoes[0].Summary != "conflict" {
		t.Fatalf("Vetoes = %v, want one veto summarising \"conflict\" -- detailed_merge_status names the blocker", mc.Vetoes)
	}
}

// TestGitLabStateIsNormalisedInbound pins normaliseState by value in the
// decode direction for the two names not already covered by
// TestGitLabStateIsNormalised ("opened"->"open") -- "merged" and "closed" are
// otherwise only pinned OUTBOUND, via what PRFilter sends on the wire, which
// says nothing about what a decoded PullRequest.State actually holds.
func TestGitLabStateIsNormalisedInbound(t *testing.T) {
	for _, tc := range []struct {
		wire  string
		model string
	}{
		{"merged", "merged"},
		{"closed", "declined"},
	} {
		t.Run(tc.wire, func(t *testing.T) {
			body := fmt.Sprintf(`{
			  "id": 531324858, "iid": 255213, "state": %q, "draft": false,
			  "title": "t", "description": "", "updated_at": "2026-09-11T10:00:00.000Z",
			  "source_branch": "s", "target_branch": "m",
			  "web_url": "https://code.example.invalid/x",
			  "author": {"username": "a", "name": "A", "state": "active"}, "reviewers": []
			}`, tc.wire)
			a, _ := harness(t, body)
			pr, _, err := a.PR(context.Background(), forge.ParseRepoRef("group/project"), "255213", false)
			if err != nil {
				t.Fatal(err)
			}
			if pr.State != tc.model {
				t.Fatalf("State = %q, want %q for wire state %q", pr.State, tc.model, tc.wire)
			}
		})
	}
}

// TestReviewerStatusIsAlwaysUnapproved pins that a reviewer decoded off a
// merge request is never reported as approved. GitLab keeps approvals on a
// separate endpoint from the merge request itself, so a name listed under
// "reviewers" here has not thereby approved it -- the adapter must say
// "unapproved" rather than infer a verdict the payload does not carry.
func TestReviewerStatusIsAlwaysUnapproved(t *testing.T) {
	a, _ := harness(t, oneMR)
	pr, _, err := a.PR(context.Background(), forge.ParseRepoRef("group/project"), "255213", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(pr.Reviewers) != 1 {
		t.Fatalf("got %d reviewers, want 1", len(pr.Reviewers))
	}
	if pr.Reviewers[0].Status != "unapproved" {
		t.Fatalf("Status = %q, want %q", pr.Reviewers[0].Status, "unapproved")
	}
}

// Each reviewer filter sends reviewer_username, the spelling measured on
// gitlab.com (#150, tests/fixtures/prfilter/cases.json): a named login
// narrowed 29 open merge requests to exactly the 7 it reviews, and together
// with author_username the two were ANDed. reviewer_id worked too, and is not
// sent: it would cost a lookup the login spelling does not.
//
// GitLab is the adapter where a silently-dropped parameter is most plausible
// -- it answers an unknown one with 200 and the unfiltered list -- which is why
// this grades the query string and not the rows.
func TestAReviewerFilterSendsReviewerUsername(t *testing.T) {
	for _, tc := range []struct {
		name     string
		filter   forge.PRFilter
		identity bool
		want     url.Values
	}{
		{"a named login", forge.PRFilter{State: "open", Reviewer: "r.viewer"}, false,
			url.Values{"reviewer_username": {"r.viewer"}}},
		{"my own reviews", forge.PRFilter{State: "open", ReviewerMine: true}, true,
			url.Values{"reviewer_username": {"a.developer"}}},
		{"mine, reviewed by a named login", forge.PRFilter{State: "open", AuthorMine: true, Reviewer: "r.viewer"}, true,
			url.Values{"author_username": {"a.developer"}, "reviewer_username": {"r.viewer"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, asked := whoHarness(t, "a.developer")
			if _, err := a.PRs(context.Background(), forge.ParseRepoRef("group/project"), tc.filter); err != nil {
				t.Fatal(err)
			}
			want := 1
			if tc.identity {
				want = 2
			}
			if len(*asked) != want {
				t.Fatalf("asked %v, want %d request(s)", *asked, want)
			}
			q := (*asked)[len(*asked)-1].Query()
			for k, v := range tc.want {
				if got := q.Get(k); got != v[0] {
					t.Errorf("listing sent %s=%q, want %q (query %s)", k, got, v[0], q.Encode())
				}
			}
			for _, k := range []string{"reviewer_id", "author_id", "scope"} {
				if _, sent := q[k]; sent {
					t.Errorf("listing sent %s, which is not the spelling this adapter uses (query %s)", k, q.Encode())
				}
			}
		})
	}
}

// Both reviewer filters at once name two different people, and are refused
// before any request -- in particular before the identity lookup ReviewerMine
// would otherwise need.
func TestBothReviewerFiltersAreRefusedBeforeAnyRequest(t *testing.T) {
	a, asked := whoHarness(t, "a.developer")
	_, err := a.PRs(context.Background(), forge.ParseRepoRef("group/project"),
		forge.PRFilter{State: "open", Reviewer: "r.viewer", ReviewerMine: true})
	var conflict *forge.ConflictingReviewerFiltersError
	if !errors.As(err, &conflict) {
		t.Fatalf("err = %v, want a *forge.ConflictingReviewerFiltersError", err)
	}
	if len(*asked) != 0 {
		t.Errorf("asked %v, want no request at all", *asked)
	}
}

// The zero value adds nothing and costs no identity lookup -- see the Bitbucket
// sibling of this test for why the replay corpus makes both load-bearing.
func TestNoReviewerFilterAddsNothingToTheQueryAndCostsNoExtraRequest(t *testing.T) {
	a, asked := requestHarness(t, "[]")
	if _, err := a.PRs(context.Background(), forge.ParseRepoRef("group/project"),
		forge.PRFilter{State: "open"}); err != nil {
		t.Fatal(err)
	}
	if len(*asked) != 1 {
		t.Fatalf("got %d requests, want exactly 1 -- an identity lookup for an unasked-for filter is a request nobody wanted", len(*asked))
	}
	for _, key := range []string{"reviewer_username", "reviewer_id", "author_username", "author_id", "scope"} {
		if _, present := (*asked)[0].Query()[key]; present {
			t.Errorf("query %q carries %s with no reviewer filter set", (*asked)[0].RawQuery, key)
		}
	}
}
