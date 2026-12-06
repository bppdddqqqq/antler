package bitbucketv1

import (
	"context"
	"encoding/json"
	"errors"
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

// harness points an adapter at a local server and records the paths it asked
// for, because the request is the thing under test.
// secret.Fake is the existing test double (internal/secret/secret.go) -- a
// map keyed by credential key. Do not add another.
func harness(t *testing.T, body string) (*Adapter, *[]string) {
	t.Helper()
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path)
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

const onePR = `{
  "id": 932, "version": 4, "state": "OPEN", "draft": true,
  "title": "Wire the grid to the paging API",
  "description": "body text",
  "updatedDate": 1757000000000,
  "fromRef": {"displayId": "feature/x", "id": "refs/heads/feature/x"},
  "toRef":   {"displayId": "master",    "id": "refs/heads/master"},
  "author":  {"user": {"name": "a.dev", "displayName": "A Dev", "emailAddress": "a@example.invalid", "active": true}},
  "reviewers": [
    {"user": {"name": "b.dev", "displayName": "B Dev", "emailAddress": "b@example.invalid", "active": true}, "status": "APPROVED"},
    {"user": {"name": "c.dev", "displayName": "C Dev", "emailAddress": "c@example.invalid", "active": true}, "status": "NEEDS_WORK"}
  ]
}`

func TestPRDecodesIntoTheModel(t *testing.T) {
	a, asked := harness(t, onePR)
	pr, _, err := a.PR(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), "932", false)
	if err != nil {
		t.Fatal(err)
	}
	if pr.ID != 932 {
		t.Errorf("ID = %d, want 932", pr.ID)
	}
	if pr.State != "open" {
		t.Errorf("State = %q, want the normalised %q", pr.State, "open")
	}
	if !pr.Draft {
		t.Error("Draft should be true: a Bitbucket draft is an OPEN PR carrying the flag")
	}
	if pr.Source.Display != "feature/x" || pr.Target.Display != "master" {
		t.Errorf("refs = %q -> %q", pr.Source.Display, pr.Target.Display)
	}
	if pr.Author.Name != "a.dev" {
		t.Errorf("Author.Name = %q", pr.Author.Name)
	}
	if len(pr.Reviewers) != 2 || !pr.Reviewers[0].Approved || pr.Reviewers[1].Status != "needs-work" {
		t.Errorf("reviewers = %+v", pr.Reviewers)
	}
	want := "/rest/api/1.0/projects/PROJ/repos/repo-one/pull-requests/932"
	if len(*asked) != 1 || (*asked)[0] != want {
		t.Errorf("asked for %v, want [%s]", *asked, want)
	}
}

func TestPRSkipsTheMergeCheckWhenNotAsked(t *testing.T) {
	a, asked := harness(t, onePR)
	_, mc, err := a.PR(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), "932", false)
	if err != nil {
		t.Fatal(err)
	}
	if mc != nil {
		t.Error("no merge check was asked for, so none should come back")
	}
	if len(*asked) != 1 {
		t.Errorf("made %d calls, want 1 -- the merge check is a second round trip", len(*asked))
	}
}

func TestARepoRefThatIsNotProjectSlashRepoIsRefused(t *testing.T) {
	a, _ := harness(t, onePR)
	_, _, err := a.PR(context.Background(), forge.ParseRepoRef("group/sub/project"), "1", false)
	if err == nil {
		t.Fatal("Bitbucket addressing is exactly two levels; three should be refused, not guessed at")
	}
	if !strings.Contains(err.Error(), "group/sub/project") {
		t.Errorf("refusal %q should quote what was configured", err)
	}
}

// multiHarness answers a different body per path suffix, and can be told to
// fail specific paths outright -- unlike harness, which hands back the same
// body for every request. PRs asks two different endpoints in different
// tests (the list, and the per-PR merge check), and the merge-check tests
// need one endpoint to succeed while the other fails, so one fixed body is
// not enough.
func multiHarness(t *testing.T, bodies map[string]string, fail map[string]bool) (*Adapter, *[]string) {
	t.Helper()
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.String())
		for suffix := range fail {
			if strings.HasSuffix(r.URL.Path, suffix) {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
		}
		for suffix, body := range bodies {
			if strings.HasSuffix(r.URL.Path, suffix) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(body))
				return
			}
		}
		t.Fatalf("unexpected request for %s", r.URL.Path)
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

const fourOpenTwoDrafts = `{"values": [
  {"id": 1, "state": "OPEN", "draft": true,  "title": "d1"},
  {"id": 2, "state": "OPEN", "draft": false, "title": "o1"},
  {"id": 3, "state": "OPEN", "draft": true,  "title": "d2"},
  {"id": 4, "state": "OPEN", "draft": false, "title": "o2"}
]}`

func TestPRsAppliesTheDraftFilterClientSide(t *testing.T) {
	a, _ := multiHarness(t, map[string]string{"/pull-requests": fourOpenTwoDrafts}, nil)
	repo := forge.ParseRepoRef("PROJ/repo-one")

	drafts, err := a.PRs(context.Background(), repo, forge.PRFilter{State: "draft", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(drafts) != 2 {
		t.Fatalf("drafts = %d PRs, want 2: %+v", len(drafts), drafts)
	}
	for _, pr := range drafts {
		if !pr.Draft {
			t.Errorf("PR %d came back under state=draft but Draft is false", pr.ID)
		}
	}

	open, err := a.PRs(context.Background(), repo, forge.PRFilter{State: "open", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(open) != 2 {
		t.Fatalf("open = %d PRs, want 2: %+v", len(open), open)
	}
	for _, pr := range open {
		if pr.Draft {
			t.Errorf("PR %d came back under state=open but Draft is true", pr.ID)
		}
	}
}

const fourOpenOneDraft = `{"values": [
  {"id": 21, "state": "OPEN", "draft": false, "title": "o1"},
  {"id": 22, "state": "OPEN", "draft": false, "title": "o2"},
  {"id": 23, "state": "OPEN", "draft": true,  "title": "d1"},
  {"id": 24, "state": "OPEN", "draft": false, "title": "o3"}
]}`

func TestTheFetchLimitAppliesBeforeTheDraftFilter(t *testing.T) {
	a, asked := multiHarness(t, map[string]string{"/pull-requests": fourOpenOneDraft}, nil)
	out, err := a.PRs(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), forge.PRFilter{State: "draft", Limit: 3})
	if err != nil {
		t.Fatal(err)
	}
	if len(*asked) != 1 || !strings.Contains((*asked)[0], "limit=3") {
		t.Errorf("asked %v, want a request carrying limit=3 -- the limit bounds the FETCH, not the filtered result", *asked)
	}
	if len(out) != 1 {
		t.Fatalf("out = %d PRs, want 1: the fetch returned four OPEN PRs of which only one is a draft: %+v", len(out), out)
	}
}

// stateHarness answers a different body per `state` QUERY VALUE rather than
// per path -- MERGED and DECLINED both land on the same /pull-requests path,
// so multiHarness's path-suffix routing cannot tell them apart the way this
// test needs to.
func stateHarness(t *testing.T, bodies map[string]string) (*Adapter, *[]string) {
	t.Helper()
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.String())
		body, ok := bodies[r.URL.Query().Get("state")]
		if !ok {
			t.Fatalf("unexpected state=%q", r.URL.Query().Get("state"))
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

const oneMergedPR = `{"values": [
  {"id": 32, "state": "MERGED", "draft": false, "title": "m", "updatedDate": 200}
]}`

const oneDeclinedPR = `{"values": [
  {"id": 33, "state": "DECLINED", "draft": false, "title": "x", "updatedDate": 100}
]}`

// Bitbucket has no single state naming merged+declined. The Python implementation fetches
// MERGED and DECLINED separately, each already bounded by the limit, then
// merges and sorts newest-first and caps again -- asking for state=ALL and
// filtering client-side is a DIFFERENT request (ALL also carries every OPEN
// pull request, which can crowd the fetch's own limit out before a closed
// one is seen), so this pins the two-fetch shape rather than the single one.
func TestPRsClosedMeansMergedPlusDeclined(t *testing.T) {
	a, asked := stateHarness(t, map[string]string{"MERGED": oneMergedPR, "DECLINED": oneDeclinedPR})
	out, err := a.PRs(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), forge.PRFilter{State: "closed", Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(*asked) != 2 {
		t.Fatalf("asked %d requests, want 2 (MERGED and DECLINED, separately): %v", len(*asked), *asked)
	}
	for _, u := range *asked {
		if !strings.Contains(u, "order=NEWEST") {
			t.Errorf("request %q is missing order=NEWEST, which the Python implementation's _fetch_prs always asks for", u)
		}
	}
	if len(out) != 2 {
		t.Fatalf("out = %d PRs, want 2 (merged + declined): %+v", len(out), out)
	}
	if out[0].ID != 32 || out[1].ID != 33 {
		t.Errorf("out = %+v, want the merged PR (updated later) before the declined one", out)
	}
	for _, pr := range out {
		if pr.State == "open" {
			t.Errorf("PR %d is open and should have been filtered out of state=closed", pr.ID)
		}
	}
}

// The fetch limit bounds EACH of the two requests, not the merged result --
// otherwise asking for 1 closed PR when there are two merged and two declined
// could silently drop a genuinely newer one that a bigger per-state fetch
// would have found.
func TestPRsClosedCapsAfterMergingBothFetches(t *testing.T) {
	a, asked := stateHarness(t, map[string]string{
		"MERGED": `{"values": [
			{"id": 1, "state": "MERGED", "draft": false, "title": "m1", "updatedDate": 400},
			{"id": 2, "state": "MERGED", "draft": false, "title": "m2", "updatedDate": 100}
		]}`,
		"DECLINED": `{"values": [
			{"id": 3, "state": "DECLINED", "draft": false, "title": "d1", "updatedDate": 300},
			{"id": 4, "state": "DECLINED", "draft": false, "title": "d2", "updatedDate": 200}
		]}`,
	})
	out, err := a.PRs(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), forge.PRFilter{State: "closed", Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range *asked {
		if !strings.Contains(u, "limit=2") {
			t.Errorf("request %q should carry limit=2 -- each fetch is bounded by the same limit", u)
		}
	}
	if len(out) != 2 || out[0].ID != 1 || out[1].ID != 3 {
		t.Fatalf("out = %+v, want the two newest across both fetches (400, then 300)", out)
	}
}

// The Python implementation's cmd_pr calls api() for /merge with no fallback, and api() dies
// on a failed request -- so did the pre-port Go runPR this adapter method
// replaces. A pull request printed with no mergeable= line and exit 0 looks
// like a successful answer when the server could not actually be asked
// whether this merges, which is worse than the error it is standing in for,
// so the read has to fail the same way both of those always have.
func TestAFailedMergeCheckFailsTheRead(t *testing.T) {
	a, _ := multiHarness(t,
		map[string]string{"/pull-requests/932": onePR},
		map[string]bool{"/merge": true},
	)
	pr, mc, err := a.PR(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), "932", true)
	if err == nil {
		t.Fatal("a failed merge check should fail the read, matching the Python implementation's api()")
	}
	if pr != nil {
		t.Errorf("pr = %+v, want nil on a failed read", pr)
	}
	if mc != nil {
		t.Errorf("mc = %+v, want nil on a failed read", mc)
	}
}

const mergeOK = `{"canMerge": true, "conflicted": false, "vetoes": []}`

func TestPRReturnsTheMergeCheckWhenItSucceeds(t *testing.T) {
	a, _ := multiHarness(t,
		map[string]string{"/pull-requests/932": onePR, "/pull-requests/932/merge": mergeOK},
		nil,
	)
	pr, mc, err := a.PR(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), "932", true)
	if err != nil {
		t.Fatal(err)
	}
	if pr == nil || pr.ID != 932 {
		t.Fatalf("pr = %+v, want the pull request", pr)
	}
	if mc == nil || !mc.CanMerge {
		t.Fatalf("mc = %+v, want a populated, mergeable MergeCheck", mc)
	}
	// mergeOK's own vetoes are [], not absent -- a mergeable pull request
	// has no blockers, and that must decode as an empty, non-nil slice so it
	// marshals as "vetoes":[] rather than null. See
	// TestDecodedPullRequestAndMergeCheckHaveNoUnexpectedNulls for why null
	// is a contract break, not a cosmetic one.
	if mc.Vetoes == nil {
		t.Error("mc.Vetoes is nil, want a non-nil empty slice so it marshals as [] rather than null")
	}
}

// onePRNoReviewers is onePR with its reviewers array emptied, to pin
// decodePR's initialisation of Reviewers independently of a merge check --
// onePR itself always has two, so it cannot exercise the empty case.
const onePRNoReviewers = `{
  "id": 932, "version": 4, "state": "OPEN", "draft": true,
  "title": "Wire the grid to the paging API",
  "description": "body text",
  "updatedDate": 1757000000000,
  "fromRef": {"displayId": "feature/x", "id": "refs/heads/feature/x"},
  "toRef":   {"displayId": "master",    "id": "refs/heads/master"},
  "author":  {"user": {"name": "a.dev", "displayName": "A Dev", "emailAddress": "a@example.invalid", "active": true}},
  "reviewers": []
}`

// A pull request with no reviewers must decode to an empty, non-nil slice,
// not the nil a decoder that only appends inside a loop would leave --
// nil marshals as null, and null is not [] to anything consuming --json.
func TestAPullRequestWithNoReviewersHasAnEmptyNonNilSlice(t *testing.T) {
	a, _ := harness(t, onePRNoReviewers)
	pr, _, err := a.PR(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), "932", false)
	if err != nil {
		t.Fatal(err)
	}
	if pr.Reviewers == nil {
		t.Fatal("pr.Reviewers is nil, want a non-nil empty slice so it marshals as [] rather than null")
	}
	if len(pr.Reviewers) != 0 {
		t.Fatalf("pr.Reviewers = %+v, want none", pr.Reviewers)
	}
}

// TestDecodedPullRequestAndMergeCheckHaveNoUnexpectedNulls drives the
// adapter over a payload whose arrays are empty (onePRNoReviewers, mergeOK)
// and asserts that what actually comes back marshals with no non-omitempty
// field as null. This is the path a value actually travels -- decodePR and
// decodeMergeCheck -- rather than a bare struct literal no decode function
// ever produces, and it still fails loudly if a future change to either
// decode function forgets to initialise a new slice.
func TestDecodedPullRequestAndMergeCheckHaveNoUnexpectedNulls(t *testing.T) {
	a, _ := multiHarness(t,
		map[string]string{"/pull-requests/932": onePRNoReviewers, "/pull-requests/932/merge": mergeOK},
		nil,
	)
	pr, mc, err := a.PR(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), "932", true)
	if err != nil {
		t.Fatal(err)
	}
	assertNoUnexpectedNulls(t, *pr)
	assertNoUnexpectedNulls(t, *mc)
}

// #90: a pull request's own addressing -- which commit each end is at, and
// which repository it lives in -- was decoded away. A consumer holding only
// --json could not tell which revision a reviewer approved, nor build a
// second call against the pull request's own repository.
func TestAPRCarriesItsHeadShaRepositoryAndReviewerCommits(t *testing.T) {
	a := &Adapter{}
	pr := a.decodePR(forge.ParseRepoRef("OTHER/repo-one"), map[string]any{
		"id": float64(7), "state": "OPEN",
		"fromRef": map[string]any{"displayId": "feature", "id": "refs/heads/feature", "latestCommit": "deadbeef",
			"repository": map[string]any{"slug": "repo-one", "project": map[string]any{"key": "OTHER"}}},
		"toRef":     map[string]any{"displayId": "master", "id": "refs/heads/master", "latestCommit": "cafebabe"},
		"reviewers": []any{map[string]any{"user": map[string]any{"name": "b.dev"}, "status": "APPROVED", "lastReviewedCommit": "deadbeef"}},
		"properties": map[string]any{"openTaskCount": float64(2),
			"mergeResult": map[string]any{"outcome": "CONFLICTED"}},
	})
	if pr.Source.Commit != "deadbeef" || pr.Target.Commit != "cafebabe" ||
		pr.Repository != (forge.RepoID{Project: "OTHER", Slug: "repo-one"}) ||
		pr.Reviewers[0].LastReviewedCommit != "deadbeef" || pr.OpenTasks == nil || *pr.OpenTasks != 2 ||
		pr.MergeOutcome != "conflicted" {
		t.Fatalf("%+v", pr)
	}
}

// A payload with no properties block leaves the counter absent rather than
// reporting zero open tasks, which is a different claim.
func TestAPRWithNoPropertiesReportsNoTaskCountAtAll(t *testing.T) {
	pr := (&Adapter{}).decodePR(forge.ParseRepoRef("OTHER/repo-one"), map[string]any{
		"id": float64(7), "state": "OPEN",
		"fromRef": map[string]any{"displayId": "feature"},
		"toRef":   map[string]any{"displayId": "master"},
	})
	if pr.OpenTasks != nil || pr.MergeOutcome != "" {
		t.Fatalf("absence reported as a value: %+v", pr)
	}
}

// A fork is the only payload where the two refs name different
// repositories, and it is the case that decides which one Repository means:
// the pull request is addressed through the repository it TARGETS, so a
// consumer handed the fork's slug would build a second call that 404s.
func TestAForkedPRNamesTheRepositoryItTargets(t *testing.T) {
	pr := (&Adapter{}).decodePR(forge.ParseRepoRef("OTHER/repo-one"), map[string]any{
		"id": float64(7), "state": "OPEN",
		"fromRef": map[string]any{"displayId": "feature",
			"repository": map[string]any{"slug": "repo-one-fork", "project": map[string]any{"key": "~SOMEONE"}}},
		"toRef": map[string]any{"displayId": "master",
			"repository": map[string]any{"slug": "repo-one", "project": map[string]any{"key": "OTHER"}}},
	})
	if pr.Repository != (forge.RepoID{Project: "OTHER", Slug: "repo-one"}) {
		t.Fatalf("the fork answered for the pull request: %+v", pr.Repository)
	}
}

// Each reviewer filter sends the indexed pair that was measured against a real
// server (#150, tests/fixtures/prfilter/cases.json), and nothing else.
//
// Graded as a request rather than as a result, which is the point: an adapter
// that dropped the field would return exactly the rows this fixture carries,
// and every result-shaped assertion would pass. So is Bitbucket, which answers
// an unknown parameter NAME with 200 and the unfiltered list -- only the query
// string can tell "filtered" from "asked the wrong question".
//
// The "mine" shapes cost one identity lookup first, because the login is this
// adapter's own Me(); a named reviewer costs none.
func TestAReviewerFilterSendsTheMeasuredPair(t *testing.T) {
	for _, tc := range []struct {
		name     string
		filter   forge.PRFilter
		identity bool
		pairs    url.Values
	}{
		{"a named login", forge.PRFilter{State: "open", Reviewer: "r.viewer", Limit: 10}, false,
			url.Values{"role.1": {"REVIEWER"}, "username.1": {"r.viewer"}}},
		{"my own reviews", forge.PRFilter{State: "open", ReviewerMine: true, Limit: 10}, true,
			url.Values{"role.1": {"REVIEWER"}, "username.1": {"a.developer"}}},
		// Measured as an AND: the named reviewer was on one pull request the
		// credential had not authored, and the server answered none.
		{"mine, reviewed by a named login", forge.PRFilter{State: "open", AuthorMine: true, Reviewer: "r.viewer", Limit: 10}, true,
			url.Values{"role.1": {"AUTHOR"}, "username.1": {"a.developer"}, "role.2": {"REVIEWER"}, "username.2": {"r.viewer"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, asked := authorHarness(t, "a.developer")
			if _, err := a.PRs(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), tc.filter); err != nil {
				t.Fatal(err)
			}
			want := 1
			if tc.identity {
				want = 2
			}
			if len(*asked) != want {
				t.Fatalf("asked %v, want %d request(s)", *asked, want)
			}
			if tc.identity && (*asked)[0].Path != "/rest/api/1.0/projects" {
				t.Errorf("first request = %s, want the identity lookup", (*asked)[0])
			}
			q := url.Values{"state": {"OPEN"}, "order": {"NEWEST"}, "limit": {"10"}}
			for k, v := range tc.pairs {
				q[k] = v
			}
			if got := (*asked)[len(*asked)-1].Query(); got.Encode() != q.Encode() {
				t.Errorf("listing query = %s, want %s", got.Encode(), q.Encode())
			}
		})
	}
}

// Both reviewer filters at once name two different people, and are refused
// before any request -- in particular before the identity lookup ReviewerMine
// would otherwise need.
func TestBothReviewerFiltersAreRefusedBeforeAnyRequest(t *testing.T) {
	a, asked := authorHarness(t, "a.developer")
	_, err := a.PRs(context.Background(), forge.ParseRepoRef("PROJ/repo-one"),
		forge.PRFilter{State: "open", Reviewer: "r.viewer", ReviewerMine: true, Limit: 10})
	var conflict *forge.ConflictingReviewerFiltersError
	if !errors.As(err, &conflict) {
		t.Fatalf("err = %v, want a *forge.ConflictingReviewerFiltersError", err)
	}
	if len(*asked) != 0 {
		t.Errorf("asked %v, want no request at all", *asked)
	}
}

// The zero value must produce a byte-identical request, and must cost no
// identity lookup.
//
// The frozen replay corpus is keyed on the request, so a reviewer parameter
// added unconditionally would make every recorded pull-request listing
// unreachable -- replay declines, the code takes the not-found path, and the
// case passes while grading none of the code it names (#41's shape). An
// unconditional Me() call would do the same thing by a different route: an
// extra request nothing recorded.
func TestNoReviewerFilterAddsNothingToTheQueryAndCostsNoExtraRequest(t *testing.T) {
	a, asked := multiHarness(t, map[string]string{"/pull-requests": fourOpenTwoDrafts}, nil)
	if _, err := a.PRs(context.Background(), forge.ParseRepoRef("PROJ/repo-one"),
		forge.PRFilter{State: "open", Limit: 10}); err != nil {
		t.Fatal(err)
	}
	if len(*asked) != 1 {
		t.Fatalf("asked %v, want exactly 1 request -- an identity lookup for an unasked-for filter is a request nobody wanted", *asked)
	}
	for _, key := range []string{"role.1", "username.1", "role.2", "username.2"} {
		if strings.Contains((*asked)[0], key+"=") {
			t.Errorf("query %q carries %s with no AuthorMine and no reviewer filter set", (*asked)[0], key)
		}
	}
}

// A listing that filled -n says so: Bitbucket's isLastPage false means the
// server has more past this page, and without the signal `pr list` showed a
// full page as if it were the whole repository -- so a key missing from it
// read as absent. A last page, a page with no isLastPage, and the closed
// pseudo-state cut back to the limit are each checked.
func TestPRsReportsWhenTheServerHasMoreThanTheLimit(t *testing.T) {
	var _ forge.ListTruncation = (*Adapter)(nil)
	more := `{"isLastPage": false, "nextPageStart": 1, "values": [{"id": 1, "state": "OPEN", "updatedDate": 1}]}`
	last := `{"isLastPage": true, "values": [{"id": 1, "state": "OPEN", "updatedDate": 1}]}`
	for _, c := range []struct {
		name   string
		bodies map[string]string
		state  string
		want   bool
	}{
		{"more past the page", map[string]string{"OPEN": more}, "open", true},
		{"the last page", map[string]string{"OPEN": last}, "open", false},
		{"closed, merged has more", map[string]string{"MERGED": `{"isLastPage": false, "values": [{"id": 2, "updatedDate": 2}]}`, "DECLINED": oneDeclinedPR}, "closed", true},
		{"closed, both done but cut to the limit", map[string]string{
			"MERGED":   `{"isLastPage": true, "values": [{"id": 2, "updatedDate": 2}]}`,
			"DECLINED": `{"isLastPage": true, "values": [{"id": 3, "updatedDate": 1}]}`}, "closed", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, _ := stateHarness(t, c.bodies)
			if _, err := a.PRs(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), forge.PRFilter{State: c.state, Limit: 1}); err != nil {
				t.Fatal(err)
			}
			if got := a.ListTruncated(); got != c.want {
				t.Fatalf("ListTruncated = %v, want %v", got, c.want)
			}
			// The same answer handed back with the list, for a caller that
			// lists concurrently and so has no "last call" to ask about.
			_, b, err := a.PagedPRs(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), forge.PRFilter{State: c.state, Limit: 1})
			if err != nil || b.Truncated != c.want || !b.NewestFirst {
				t.Fatalf("PagedPRs bound = %+v, %v; want truncated %v, newest first", b, err, c.want)
			}
		})
	}
	// Reset per call: on one adapter, a cut listing then a complete one.
	a, _ := stateHarness(t, map[string]string{"OPEN": more, "MERGED": `{"isLastPage": true, "values": []}`,
		"DECLINED": `{"isLastPage": true, "values": []}`})
	_, _ = a.PRs(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), forge.PRFilter{State: "open", Limit: 1})
	if !a.ListTruncated() {
		t.Fatal("the cut listing was not reported")
	}
	_, _ = a.PRs(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), forge.PRFilter{State: "closed", Limit: 5})
	if a.ListTruncated() {
		t.Fatal("a complete listing after a cut one is still reported as cut")
	}
}
