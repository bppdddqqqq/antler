package bitbucketv1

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

// authorHarness is multiHarness with the one thing Me() needs: the
// X-AUSERNAME header Bitbucket Data Center puts on every authenticated
// response, which is how this server says who a credential is. It records the
// whole request -- path and parsed query -- because the question these tests
// settle is what was SENT, and a result-shaped assertion would pass under an
// adapter that dropped the filter and returned the fixture's every row.
func authorHarness(t *testing.T, me string) (*Adapter, *[]*url.URL) {
	t.Helper()
	var asked []*url.URL
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u := *r.URL
		asked = append(asked, &u)
		w.Header().Set("X-AUSERNAME", me)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/rest/api/1.0/projects":
			_, _ = w.Write([]byte(`{"values":[]}`))
		case strings.HasSuffix(r.URL.Path, "/pull-requests"):
			_, _ = w.Write([]byte(fourOpenTwoDrafts))
		default:
			t.Errorf("unexpected request for %s", r.URL.Path)
			http.NotFound(w, r)
		}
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

// AuthorMine is answered with this adapter's own Me() and the author pair it
// already sends -- role.1=AUTHOR, username.1=<login> -- and with nothing else.
//
// That pair is the one --mine has sent since the Python implementation. This
// change moves WHERE the login comes from, not what reaches the server, so the
// test pins the request as well as its order: the identity lookup first, then
// exactly the listing a caller-resolved login used to produce.
func TestAuthorMineSendsTheAuthorPairWithThisCredentialsOwnLogin(t *testing.T) {
	a, asked := authorHarness(t, "a.developer")
	if _, err := a.PRs(context.Background(), forge.ParseRepoRef("PROJ/repo-one"),
		forge.PRFilter{State: "open", AuthorMine: true, Limit: 10}); err != nil {
		t.Fatal(err)
	}
	if len(*asked) != 2 {
		t.Fatalf("asked %v, want exactly 2 requests: the identity lookup and the listing", *asked)
	}
	if id := (*asked)[0]; id.Path != "/rest/api/1.0/projects" || id.Query().Get("limit") != "1" {
		t.Errorf("first request = %s, want the identity lookup /rest/api/1.0/projects?limit=1 -- the request "+
			"--mine has always spent, so it is the one the frozen corpus and the probe both know", id)
	}
	list := (*asked)[1]
	if list.Path != "/rest/api/1.0/projects/PROJ/repos/repo-one/pull-requests" {
		t.Fatalf("second request = %s, want the pull-request listing", list)
	}
	want := url.Values{
		"state": {"OPEN"}, "order": {"NEWEST"}, "limit": {"10"},
		"role.1": {"AUTHOR"}, "username.1": {"a.developer"},
	}
	if got := list.Query(); got.Encode() != want.Encode() {
		t.Errorf("listing query = %s, want %s", got.Encode(), want.Encode())
	}
}

// The closed pseudo-state is two fetches, and both must carry the pair. One
// that resolved the login but passed it to the MERGED fetch alone would list
// every declined pull request in the repository as "mine".
func TestAuthorMineFiltersBothFetchesOfTheClosedPseudoState(t *testing.T) {
	a, asked := authorHarness(t, "a.developer")
	if _, err := a.PRs(context.Background(), forge.ParseRepoRef("PROJ/repo-one"),
		forge.PRFilter{State: "closed", AuthorMine: true, Limit: 5}); err != nil {
		t.Fatal(err)
	}
	states := map[string]bool{}
	for _, u := range *asked {
		if !strings.HasSuffix(u.Path, "/pull-requests") {
			continue
		}
		q := u.Query()
		states[q.Get("state")] = true
		if q.Get("role.1") != "AUTHOR" || q.Get("username.1") != "a.developer" {
			t.Errorf("the %s fetch carries role.1=%q username.1=%q, want AUTHOR / a.developer",
				q.Get("state"), q.Get("role.1"), q.Get("username.1"))
		}
	}
	if !states["MERGED"] || !states["DECLINED"] || len(states) != 2 {
		t.Errorf("fetched states %v, want exactly MERGED and DECLINED", states)
	}
}

// `antler pr list --mine` walks every remembered repository with ONE adapter, so
// the identity must be asked for once per process rather than once per
// repository. That is Me()'s memoisation, and this is the test that sees it:
// a single PRs call resolves the login once whether or not Me() remembers it,
// so only a second call can tell the two apart.
//
// It also grades that the filter SURVIVES the memoisation: a second repo whose
// listing carried no author pair at all would still pass a request-count-only
// check, since Me() is asked exactly once either way. So every listing request
// -- one per repo -- is asserted to carry role.1=AUTHOR and username.1 for
// this credential's own login, not only the identity lookup's own count.
func TestAuthorMineAcrossRepositoriesAsksWhoOnce(t *testing.T) {
	a, asked := authorHarness(t, "a.developer")
	for _, repo := range []string{"PROJ/repo-one", "PROJ/repo-two"} {
		if _, err := a.PRs(context.Background(), forge.ParseRepoRef(repo),
			forge.PRFilter{State: "open", AuthorMine: true, Limit: 5}); err != nil {
			t.Fatal(err)
		}
	}
	ids, listings := 0, 0
	for _, u := range *asked {
		switch {
		case u.Path == "/rest/api/1.0/projects":
			ids++
		case strings.HasSuffix(u.Path, "/pull-requests"):
			listings++
			q := u.Query()
			if q.Get("role.1") != "AUTHOR" || q.Get("username.1") != "a.developer" {
				t.Errorf("listing %s carries role.1=%q username.1=%q, want AUTHOR / a.developer",
					u, q.Get("role.1"), q.Get("username.1"))
			}
		}
	}
	if ids != 1 {
		t.Errorf("asked %v: %d identity lookups for two repositories, want 1", *asked, ids)
	}
	if listings != 2 {
		t.Errorf("asked %v: %d pull-request listings for two repositories, want exactly 2", *asked, listings)
	}
}

// A state the adapter will refuse costs no identity lookup. The refusal needs
// nothing but the filter itself, and spending a request on who the caller is
// before telling them the state word is wrong is the order this repository's
// reviewer refusals were written to avoid.
func TestAnUnknownStateIsRefusedBeforeAuthorMinesIdentityLookup(t *testing.T) {
	a, asked := authorHarness(t, "a.developer")
	if _, err := a.PRs(context.Background(), forge.ParseRepoRef("PROJ/repo-one"),
		forge.PRFilter{State: "no-such-state", AuthorMine: true, Limit: 5}); err == nil {
		t.Fatal("an unknown state was accepted")
	}
	if len(*asked) != 0 {
		t.Errorf("asked %v, want no request at all", *asked)
	}
}

// A refusal that needs nothing but the filter comes before AuthorMine's Me()
// lookup, for the principle the state refusal above is graded on: it must not
// spend a request against a shared server first. The reviewer filters used to
// be that refusal; now that they are sent, the one left is the conflict.
func TestAReviewerConflictComesBeforeAuthorMinesIdentityLookup(t *testing.T) {
	a, asked := authorHarness(t, "a.developer")
	_, err := a.PRs(context.Background(), forge.ParseRepoRef("PROJ/repo-one"),
		forge.PRFilter{State: "open", AuthorMine: true, Reviewer: "someone", ReviewerMine: true, Limit: 5})

	var conflict *forge.ConflictingReviewerFiltersError
	if !errors.As(err, &conflict) {
		t.Fatalf("err = %v, want a *forge.ConflictingReviewerFiltersError", err)
	}
	if len(*asked) != 0 {
		t.Errorf("asked %v, want no request at all -- in particular no identity lookup", *asked)
	}
}
