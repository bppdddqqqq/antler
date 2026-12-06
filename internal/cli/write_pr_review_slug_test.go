package cli

import (
	"net/http"
	"strings"
	"testing"
)

// reviewSlugHarness is a Bitbucket source whose credential is c.dev, a
// reviewer on PR 9, and whose user directory answers with users.
func reviewSlugHarness(t *testing.T, prReviewers string, users http.HandlerFunc) *writeHarness {
	t.Helper()
	who := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-AUSERNAME", "c.dev")
			next(w, r)
		}
	}
	pr := `{"id": 9, "version": 1, "state": "OPEN", "title": "t",
	  "author": {"user": {"name": "a.dev", "slug": "a.dev"}},
	  "reviewers": ` + prReviewers + `}`
	return newCodeWriteHarness(t, "bitbucket", "PROJ/repo", map[string]http.HandlerFunc{
		"GET /rest/api/1.0/projects":                                                         who(serve([]byte(`{"values":[]}`))),
		"GET /rest/api/1.0/projects/PROJ/repos/repo/pull-requests/9":                         serve([]byte(pr)),
		"GET /rest/api/1.0/users":                                                            users,
		"PUT /rest/api/1.0/projects/PROJ/repos/repo/pull-requests/9/participants/c.dev_slug": serve([]byte(`{"status":"APPROVED"}`)),
	})
}

// The dry run shows the path the review settled on: here the slug the pull
// request lists for the credential's own login, with no directory read.
func TestReviewDryRunShowsTheSlugThePullRequestLists(t *testing.T) {
	h := reviewSlugHarness(t, `[{"user": {"name": "c.dev", "slug": "c.dev_slug"}}]`,
		func(w http.ResponseWriter, r *http.Request) { t.Errorf("the directory was asked: %s", r.URL) })
	if err := h.run(t, prReviewRegistration("approve", "approve a pull request"), "approve", "9", "--dry-run"); err != nil {
		t.Fatalf("%v\n%s", err, h.stderr.String())
	}
	if !strings.Contains(h.stdout.String(), "/pull-requests/9/participants/c.dev_slug") {
		t.Errorf("the dry run does not show the slug's path:\n%s", h.stdout.String())
	}
	if h.stderr.Len() != 0 {
		t.Errorf("stderr = %q, want nothing", h.stderr.String())
	}
}

// A directory that refuses this PAT is the login fallback, said on stderr in
// one line -- and never "the PAT is invalid or expired", which is what a
// directory 401 surfaced as when it was an error.
func TestReviewFallsBackToTheLoginAndSaysSoWhenTheDirectoryRefuses(t *testing.T) {
	for _, code := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		h := reviewSlugHarness(t, `[]`, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(code) })
		if err := h.run(t, prReviewRegistration("approve", "approve a pull request"), "approve", "9", "--dry-run"); err != nil {
			t.Fatalf("HTTP %d: %v\n%s", code, err, h.stderr.String())
		}
		if !strings.Contains(h.stdout.String(), "/pull-requests/9/participants/c.dev ") &&
			!strings.Contains(h.stdout.String(), "/pull-requests/9/participants/c.dev\n") {
			t.Errorf("HTTP %d: the dry run does not show the login's path:\n%s", code, h.stdout.String())
		}
		errOut := h.stderr.String()
		if strings.Count(errOut, "\n") != 1 || !strings.HasPrefix(errOut, "antler: warning: ") ||
			!strings.Contains(errOut, `"c.dev"`) {
			t.Errorf("HTTP %d: stderr = %q, want one warning line naming the login", code, errOut)
		}
		if strings.Contains(errOut, "invalid or expired") {
			t.Errorf("HTTP %d: the directory's refusal reads as a bad PAT: %q", code, errOut)
		}
	}
}
