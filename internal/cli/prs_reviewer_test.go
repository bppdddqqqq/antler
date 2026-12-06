package cli

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/spf13/pflag"
)

// The two reviewer flags name two different people, so giving both is refused
// before anything is fetched.
//
// It is not a Spec.Mutex group: runPRs refuses it with a typed error that
// Spec.Mutex's generic usage error could not carry. This test is what stops
// the refusal being lost if either route changes.
func TestGivingBothReviewerFlagsIsRefused(t *testing.T) {
	_, errb, code := runAntler(t, "pr", "list", "--reviewer", "r.viewer", "--reviewing")
	if code == 0 {
		t.Fatalf("exit 0, want a refusal; stderr = %q", errb)
	}
	if !strings.Contains(errb, "r.viewer") || !strings.Contains(errb, "my own reviews") {
		t.Errorf("stderr = %q, want it to name the login and the other filter", errb)
	}
}

// The conflict is a typed error, not a bare string, so a caller can tell it
// apart from every other refusal with errors.As -- joining the
// FileNotInDiffError / LineNotAnchorableError family forge.go already has,
// rather than sitting beside it unused.
func TestGivingBothReviewerFlagsReturnsTheTypedConflictError(t *testing.T) {
	h := newWriteHarness(t, map[string]http.HandlerFunc{})
	err := h.run(t, prsRegistration(), "list", "--reviewer", "r.viewer", "--reviewing")
	var conflict *forge.ConflictingReviewerFiltersError
	if !errors.As(err, &conflict) {
		t.Fatalf("err = %v (%T), want a *forge.ConflictingReviewerFiltersError", err, err)
	}
	if conflict.Reviewer != "r.viewer" {
		t.Errorf("Reviewer = %q, want %q", conflict.Reviewer, "r.viewer")
	}
	if len(h.requests) != 0 {
		t.Errorf("made %d requests, want 0 -- a syntactic refusal must not wait behind a request", len(h.requests))
	}
}

// A syntactic refusal -- one that needs nothing but the flags themselves --
// must not wait behind a network round trip. --mine's identity lookup used to
// run in runPRs before the conflict check, so giving --mine alongside a
// reviewer conflict spent a real request resolving the caller's own login
// before ever refusing. Since #131 the lookup is the adapter's, inside PRs,
// which is later still -- this stays as the guard against it moving back.
func TestTheConflictIsRefusedBeforeMinesIdentityLookup(t *testing.T) {
	h := newWriteHarness(t, map[string]http.HandlerFunc{})
	err := h.run(t, prsRegistration(), "list", "--mine", "--reviewer", "r.viewer", "--reviewing")
	var conflict *forge.ConflictingReviewerFiltersError
	if !errors.As(err, &conflict) {
		t.Fatalf("err = %v (%T), want a *forge.ConflictingReviewerFiltersError", err, err)
	}
	if len(h.requests) != 0 {
		t.Errorf("made %d requests, want 0 -- a syntactic refusal must not wait behind --mine's identity lookup", len(h.requests))
	}
}

// --json-raw returning into emitRawPRs used to happen BEFORE the conflict
// check in runPRs, so giving --json-raw alongside a reviewer conflict never
// reached that check at all -- it landed in emitRawPRs' own reviewer-support
// refusal instead and reported "not been measured" rather than naming the
// actual mistake (two people, not one host).
func TestJSONRawNamesTheConflictRatherThanTheUnsupportedFilter(t *testing.T) {
	h := newWriteHarness(t, map[string]http.HandlerFunc{})
	err := h.run(t, prsRegistration(), "list", "--json-raw", "--reviewer", "r.viewer", "--reviewing")
	var conflict *forge.ConflictingReviewerFiltersError
	if !errors.As(err, &conflict) {
		t.Fatalf("err = %v (%T), want a *forge.ConflictingReviewerFiltersError -- --json-raw must not mask the actual mistake behind a support refusal", err, err)
	}
	if len(h.requests) != 0 {
		t.Errorf("made %d requests, want 0", len(h.requests))
	}
}

// The --json-raw escape hatch (emitRawPRs) rebuilds the request itself, going
// AROUND the forge adapter, so it has to send the reviewer pair the adapter
// sends -- the promise is the listing the command makes, in the server's own
// bytes. It used to refuse every reviewer filter in Bitbucket's name (#147);
// once the adapter could answer one, that refusal was a second, wrong answer.
//
// Both paths are run against the same server and their listing queries
// compared, so the two cannot drift apart without this failing.
func TestJSONRawSendsTheReviewerPairTheAdapterSends(t *testing.T) {
	listing := func(argv ...string) recordedRequest {
		t.Helper()
		t.Setenv("ANTLER_STATE", t.TempDir())
		h := newWriteHarness(t, map[string]http.HandlerFunc{
			"GET /rest/api/1.0/projects/PROJ/repos/repo-one/pull-requests": serve([]byte(`{"values":[]}`)),
		})
		if err := h.run(t, prsRegistration(), "list", argv...); err != nil {
			t.Fatal(err)
		}
		if len(h.requests) != 1 {
			t.Fatalf("%v: made %d requests (%v), want exactly the listing -- a named reviewer needs no identity lookup", argv, len(h.requests), h.requests)
		}
		return h.requests[0]
	}
	raw := listing("--json-raw", "--reviewer", "b.dev")
	model := listing("--reviewer", "b.dev")
	if raw.Query.Get("role.1") != "REVIEWER" || raw.Query.Get("username.1") != "b.dev" {
		t.Errorf("--json-raw listing query = %s, want role.1=REVIEWER&username.1=b.dev", raw.Query.Encode())
	}
	if raw.Query.Encode() != model.Query.Encode() {
		t.Errorf("--json-raw sent %s, the adapter sent %s -- the escape hatch must make the same listing", raw.Query.Encode(), model.Query.Encode())
	}
}

// --mine --reviewing on GitHub spends ONE identity lookup for both filters
// and sends one search carrying both qualifiers (#157's concern, on the host
// that used to refuse it): an identity is never asked for twice, and the
// refusal this test used to pin has no host left to make it -- every code
// adapter now declares both reviewer filters.
func TestMineAndReviewingOnGitHubAskWhoOnce(t *testing.T) {
	h := newCodeListHarness(t, "github", []string{"acme/widgets"})
	if err := h.run(t, "--mine", "--reviewing"); err != nil {
		t.Fatal(err)
	}
	if len(h.asked) != 2 || h.asked[0] != "/user" || !strings.HasPrefix(h.asked[1], "/search/issues?") {
		t.Fatalf("asked %v, want one identity lookup and one search", h.asked)
	}
	for _, want := range []string{"author%3Aa-developer", "review-requested%3Aa-developer"} {
		if !strings.Contains(h.asked[1], want) {
			t.Errorf("search %s does not carry %s", h.asked[1], want)
		}
	}
}

// emitRawPRs, called directly, resolves --reviewing with the same identity
// lookup --mine uses and spends it once for both: two requests, not three.
// runPRs is the one caller today, but this function should not depend on that
// to keep its own request count.
func TestEmitRawPRsAsksWhoOnceForMineAndReviewing(t *testing.T) {
	h := newWriteHarness(t, map[string]http.HandlerFunc{
		"GET /rest/api/1.0/projects":                                   serve([]byte(`{"values":[]}`)),
		"GET /rest/api/1.0/projects/PROJ/repos/repo-one/pull-requests": serve([]byte(`{"values":[]}`)),
	})
	fs := pflag.NewFlagSet("t", pflag.ContinueOnError)
	fs.String("reviewer", "", "")
	fs.Bool("reviewing", false, "")
	fs.Bool("mine", false, "")
	fs.String("project", "", "")
	fs.String("repo", "", "")
	fs.String("state", "open", "")
	fs.Int("limit", 25, "")
	if err := fs.Parse([]string{"--mine", "--reviewing"}); err != nil {
		t.Fatal(err)
	}
	if err := h.env.emitRawPRs(context.Background(), flagLookup{fs: fs}); err != nil {
		t.Fatal(err)
	}
	if len(h.requests) != 2 {
		t.Fatalf("made %d requests (%v), want 2: one identity lookup, one listing", len(h.requests), h.requests)
	}
	q := h.requests[1].Query
	if q.Get("username.1") != h.me || q.Get("username.2") != h.me || q.Get("role.2") != "REVIEWER" {
		t.Errorf("listing query = %s, want both pairs carrying %q", q.Encode(), h.me)
	}
}

// --json-raw with a reviewer filter on a source other than Bitbucket is
// refused before any request, and in words that name the source (#147).
// emitRawPRs' guard used to answer here in Bitbucket's name, sending the
// reader to the wrong product. GitLab and GitHub can both express the filter,
// so the refusal is the escape hatch's own -- it rebuilds Bitbucket's listing
// and reads no other kind -- and names the kind it was handed.
func TestJSONRawWithAReviewerFilterIsRefusedInTheSourcesOwnName(t *testing.T) {
	for _, argv := range [][]string{
		{"--json-raw", "--reviewing"},
		{"--json-raw", "--reviewer", "b.dev"},
	} {
		for _, kind := range []string{"github", "gitlab"} {
			t.Run(kind+" "+strings.Join(argv, " "), func(t *testing.T) {
				h := newCodeListHarness(t, kind, []string{"acme/widgets"})
				err := h.run(t, argv...)
				if err == nil || !strings.Contains(err.Error(), `"`+kind+`"`) {
					t.Fatalf("err = %v, want a refusal naming the %s kind", err, kind)
				}
				if len(h.asked) != 0 {
					t.Errorf("asked %v, want no request at all", h.asked)
				}
			})
		}
	}
}
