package cli

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// `antler pr list --mine` on Bitbucket must send what it has always sent: one
// identity lookup, then each listing carrying the author pair with the login
// that lookup returned.
//
// This is a characterization, and it passes on the tree before #131 as well
// as after it. That is the point: #131 moves WHERE "me" is answered, from
// internal/cli to the adapter, and on Bitbucket the move must change no byte
// the server receives. Its ability to fail is proven by planting a defect --
// see the plan's Task 5.
func TestMineOnBitbucketSendsTheSameRequestsItAlwaysHas(t *testing.T) {
	t.Setenv("ANTLER_STATE", t.TempDir())
	h := newWriteHarness(t, map[string]http.HandlerFunc{
		"GET /rest/api/1.0/projects":                                   serve([]byte(`{"values":[]}`)),
		"GET /rest/api/1.0/projects/PROJ/repos/repo-one/pull-requests": serve([]byte(`{"values":[]}`)),
	})
	h.me = "a.developer"
	if err := h.run(t, prsRegistration(), "list", "--mine", "-n", "7"); err != nil {
		t.Fatal(err)
	}
	if len(h.requests) != 2 {
		t.Fatalf("made %d requests (%v), want 2: the identity lookup and one listing", len(h.requests), h.requests)
	}
	if id := h.requests[0]; id.Path != "/rest/api/1.0/projects" || id.Query.Get("limit") != "1" {
		t.Errorf("first request = %s?%s, want the identity lookup /rest/api/1.0/projects?limit=1", id.Path, id.Query.Encode())
	}
	want := url.Values{
		"state": {"OPEN"}, "order": {"NEWEST"}, "limit": {"7"},
		"role.1": {"AUTHOR"}, "username.1": {"a.developer"},
	}
	if got := h.requests[1].Query; got.Encode() != want.Encode() {
		t.Errorf("listing query = %s, want %s", got.Encode(), want.Encode())
	}
	if !strings.Contains(h.stdout.String(), "authored by me") {
		t.Errorf("the summary line does not say the listing is narrowed:\n%s", h.stdout.String())
	}
}

// `antler pr list --mine` walks every remembered repository with ONE adapter, so
// Me() answers once (pkg/forge/bitbucketv1's own memoisation, pinned by
// TestAuthorMineAcrossRepositoriesAsksWhoOnce) -- but that memoisation is not
// by itself proof the filter survives it. A request-count-only check cannot
// tell "the second repo's listing carries the author pair" from "AuthorMine
// silently stopped being sent once Me() was cached", since both shapes make
// exactly one identity request. So this asserts every listing request, not
// only their count.
func TestMineOnBitbucketWithTwoRemoteReposCarriesTheFilterOnBoth(t *testing.T) {
	t.Setenv("ANTLER_STATE", t.TempDir())
	h := newWriteHarnessRepos(t, []string{"repo-one", "repo-two"}, map[string]http.HandlerFunc{
		"GET /rest/api/1.0/projects":                                   serve([]byte(`{"values":[]}`)),
		"GET /rest/api/1.0/projects/PROJ/repos/repo-one/pull-requests": serve([]byte(`{"values":[]}`)),
		"GET /rest/api/1.0/projects/PROJ/repos/repo-two/pull-requests": serve([]byte(`{"values":[]}`)),
	})
	h.me = "a.developer"
	if err := h.run(t, prsRegistration(), "list", "--mine", "-n", "7"); err != nil {
		t.Fatal(err)
	}
	if len(h.requests) != 3 {
		t.Fatalf("made %d requests (%v), want 3: one identity lookup and one listing per repo", len(h.requests), h.requests)
	}
	ids, listings := 0, 0
	for _, r := range h.requests {
		if r.Path == "/rest/api/1.0/projects" {
			ids++
			continue
		}
		if strings.HasSuffix(r.Path, "/pull-requests") {
			listings++
			if r.Query.Get("role.1") != "AUTHOR" || r.Query.Get("username.1") != "a.developer" {
				t.Errorf("listing %s carries role.1=%q username.1=%q, want AUTHOR / a.developer",
					r.Path, r.Query.Get("role.1"), r.Query.Get("username.1"))
			}
		}
	}
	if ids != 1 {
		t.Errorf("made %d identity requests for two repositories, want 1", ids)
	}
	if listings != 2 {
		t.Errorf("made %d pull-request listings for two repositories, want 2", listings)
	}
}

// --json-raw goes AROUND the adapter, so it resolves "me" itself -- and before
// #131 it did so twice: once in runPRs, whose answer it then discarded, and
// once in emitRawPRs. Two identity requests for one listing. runPRs no longer
// asks at all, so the one in emitRawPRs is the only one.
func TestMineUnderJSONRawAsksWhoOnce(t *testing.T) {
	t.Setenv("ANTLER_STATE", t.TempDir())
	h := newWriteHarness(t, map[string]http.HandlerFunc{
		"GET /rest/api/1.0/projects":                                   serve([]byte(`{"values":[]}`)),
		"GET /rest/api/1.0/projects/PROJ/repos/repo-one/pull-requests": serve([]byte(`{"values":[]}`)),
	})
	h.me = "a.developer"
	if err := h.run(t, prsRegistration(), "list", "--json-raw", "--mine", "-n", "7"); err != nil {
		t.Fatal(err)
	}
	ids := 0
	for _, r := range h.requests {
		if r.Path == "/rest/api/1.0/projects" {
			ids++
		}
	}
	if ids != 1 {
		t.Errorf("made %d identity requests, want 1 -- a listing should learn who its caller is once", ids)
	}
	last := h.requests[len(h.requests)-1]
	if last.Query.Get("role.1") != "AUTHOR" || last.Query.Get("username.1") != "a.developer" {
		t.Errorf("the --json-raw listing carries role.1=%q username.1=%q, want AUTHOR / a.developer",
			last.Query.Get("role.1"), last.Query.Get("username.1"))
	}
}

// codeListHarness points the CODE role at a test server of any kind and
// records every request that arrived. listHarness (issue_list_query_test.go)
// is the same shape for the issues role; newWriteHarness is Bitbucket-only.
type codeListHarness struct {
	env    *Env
	stdout *bytes.Buffer
	stderr *bytes.Buffer
	asked  []string
}

func newCodeListHarness(t *testing.T, kind string, repos []string) *codeListHarness {
	t.Helper()
	h := &codeListHarness{stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.asked = append(h.asked, r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		// GitLab's identity lookup, so an adapter that answers a "mine"
		// filter from its own Me() can get as far as the listing.
		if r.URL.Path == "/api/v4/user" {
			_, _ = w.Write([]byte(`{"username":"a.developer","state":"active"}`))
			return
		}
		// GitHub's, and its search, which is where its "who" filters go.
		if r.URL.Path == "/user" {
			_, _ = w.Write([]byte(`{"login":"a-developer"}`))
			return
		}
		if r.URL.Path == "/search/issues" {
			_, _ = w.Write([]byte(`{"total_count":0,"items":[]}`))
			return
		}
		_, _ = w.Write([]byte(`[]`))
	}))
	t.Cleanup(srv.Close)
	t.Setenv("ANTLER_STATE", t.TempDir())
	cfg := &config.Config{Resolution: &config.Resolution{
		Org: "test-org",
		Roles: map[config.Role]config.Source{
			config.RoleCode: {
				Name: "test-code", Kind: kind,
				Host:          strings.TrimPrefix(srv.URL, "http://"),
				CredentialKey: "svc",
			},
		},
	}}
	cfg.Eff = effWithRepos(t, kind, repos)
	h.env = &Env{
		Opts: &Options{MaxChars: 6000}, Stdout: h.stdout, Stderr: h.stderr,
		Stdin: strings.NewReader(""), Store: secret.Fake{"svc": "NOTAREALTOKEN"},
		Cfg:             cfg,
		aimClientAtTest: func(c *transport.Client) { c.SetSchemeForTest("http", srv.Client()) },
	}
	return h
}

// run reuses listHarness' root-building, which binds the same persistent flags
// a real `antler` root does.
func (h *codeListHarness) run(t *testing.T, args ...string) error {
	t.Helper()
	lh := &listHarness{env: h.env, stdout: h.stdout, stderr: h.stderr}
	return lh.run(t, prsRegistration(), "list", args...)
}

// On GitHub, --mine reaches the adapter and is answered through the
// repository-scoped search, with author: filled from the adapter's own Me():
// one identity lookup, then the search. It refused by name until the search's
// qualifiers were measured (tests/fixtures/prfilter/cases.json).
func TestMineOnGitHubSearchesByAuthor(t *testing.T) {
	h := newCodeListHarness(t, "github", []string{"acme/widgets"})
	if err := h.run(t, "--mine", "--reviewer", "r-viewer"); err != nil {
		t.Fatal(err)
	}
	if len(h.asked) != 2 || h.asked[0] != "/user" || !strings.HasPrefix(h.asked[1], "/search/issues?") {
		t.Fatalf("asked %v, want the identity lookup and then one search", h.asked)
	}
	for _, want := range []string{"author%3Aa-developer", "review-requested%3Ar-viewer", "repo%3Aacme%2Fwidgets"} {
		if !strings.Contains(h.asked[1], want) {
			t.Errorf("search %s does not carry %s", h.asked[1], want)
		}
	}
}

// On GitLab, --mine reaches the adapter and is answered with author_username
// off the adapter's own Me(): one identity lookup, then the listing carrying
// the filter. It refused by name until #150 measured the parameter.
func TestMineOnGitLabSendsAuthorUsername(t *testing.T) {
	h := newCodeListHarness(t, "gitlab", []string{"acme/widgets"})
	if err := h.run(t, "--mine", "--reviewer", "r.viewer"); err != nil {
		t.Fatal(err)
	}
	if len(h.asked) != 2 || h.asked[0] != "/api/v4/user" {
		t.Fatalf("asked %v, want the identity lookup and then one listing", h.asked)
	}
	for _, want := range []string{"author_username=a.developer", "reviewer_username=r.viewer"} {
		if !strings.Contains(h.asked[1], want) {
			t.Errorf("listing %s does not carry %s", h.asked[1], want)
		}
	}
	if !strings.Contains(h.stdout.String(), "authored by me, where r.viewer is a reviewer") {
		t.Errorf("the summary line does not name both filters:\n%s", h.stdout.String())
	}
}

// --json-raw on a non-Bitbucket source is refused by the legacy client before
// any request, and --mine must not change that by looking the caller up first.
//
// The tempting implementation of emitRawPRs' identity lookup is the adapter's
// own Me(), which is the right answer everywhere else. Here it is not: on a
// GitLab source it would spend a GET /api/v4/user asking who the caller is, and
// the Bitbucket-shaped listing after it would then be refused anyway. This test
// is what stops that being written.
func TestMineUnderJSONRawOnANonBitbucketSourceSendsNothing(t *testing.T) {
	for _, kind := range []string{"gitlab", "github"} {
		t.Run(kind, func(t *testing.T) {
			h := newCodeListHarness(t, kind, []string{"acme/widgets"})
			if err := h.run(t, "--json-raw", "--mine"); err == nil {
				t.Fatal("--json-raw --mine succeeded on a source its Bitbucket-only escape hatch cannot read")
			}
			if len(h.asked) != 0 {
				t.Errorf("asked %v, want no request at all", h.asked)
			}
		})
	}
}

// --mine alongside a reviewer filter on Bitbucket is exactly the requests it
// needs, in order: one identity lookup, then one listing carrying BOTH pairs,
// on the adapter path and on the --json-raw path alike.
//
// This test used to pin the opposite -- "refused with zero requests" -- while
// no adapter had a reviewer parameter measured, and its comment said it would
// become this once #120 Phase B let one declare it; #150 did. What it guarded
// then still holds: no identity request is spent twice. --mine --reviewing
// resolves one login and uses it for both pairs, which is why the count is two
// and not three. The ordering half -- no request before a refusal on a host
// that still refuses -- is TestAnUnsupportedReviewerFilterIsRefusedBeforeMinesIdentityLookup.
//
// The two paths are graded against the SAME expected query on purpose:
// --json-raw promises the listing the command makes, in the server's bytes.
func TestMineWithAReviewerFlagSendsBothPairsAfterOneIdentityLookup(t *testing.T) {
	for _, tc := range []struct {
		name     string
		args     []string
		reviewer string
	}{
		{"adapter path, reviewing", []string{"--mine", "--reviewing"}, "a.developer"},
		{"adapter path, named reviewer", []string{"--mine", "--reviewer", "someone"}, "someone"},
		{"json-raw path, reviewing", []string{"--json-raw", "--mine", "--reviewing"}, "a.developer"},
		{"json-raw path, named reviewer", []string{"--json-raw", "--mine", "--reviewer", "someone"}, "someone"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("ANTLER_STATE", t.TempDir())
			h := newWriteHarness(t, map[string]http.HandlerFunc{
				"GET /rest/api/1.0/projects":                                   serve([]byte(`{"values":[]}`)),
				"GET /rest/api/1.0/projects/PROJ/repos/repo-one/pull-requests": serve([]byte(`{"values":[]}`)),
			})
			h.me = "a.developer"
			if err := h.run(t, prsRegistration(), "list", append(tc.args, "-n", "7")...); err != nil {
				t.Fatal(err)
			}
			if len(h.requests) != 2 || h.requests[0].Path != "/rest/api/1.0/projects" {
				t.Fatalf("made %d requests (%v), want the identity lookup and then one listing", len(h.requests), h.requests)
			}
			want := url.Values{
				"state": {"OPEN"}, "order": {"NEWEST"}, "limit": {"7"},
				"role.1": {"AUTHOR"}, "username.1": {"a.developer"},
				"role.2": {"REVIEWER"}, "username.2": {tc.reviewer},
			}
			if got := h.requests[1].Query; got.Encode() != want.Encode() {
				t.Errorf("listing query = %s, want %s", got.Encode(), want.Encode())
			}
		})
	}
}
