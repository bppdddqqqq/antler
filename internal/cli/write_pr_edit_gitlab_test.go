package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

// gitlabEdit is merge request 12 on a GitLab source, authored by author.dev,
// with reviewers on it, a user directory, and a PUT that answers the merge
// request back.
//
// GitLab's PUT is a patch, and reviewer_ids in it REPLACES the whole set. So
// what these grade is whether the field is on the wire at all, and when it
// is, whether it carries everyone it should -- the two ways a retitle used to
// take a reviewer off.
type gitlabEdit struct {
	me        string
	reviewers []string
	// users is the directory: a login's id, or absent for one GitLab does not
	// know. failing is a login whose lookup answers 500.
	users   map[string]int
	failing string
}

func (g gitlabEdit) harness(t *testing.T) *writeHarness {
	t.Helper()
	rs := make([]string, 0, len(g.reviewers))
	for _, r := range g.reviewers {
		rs = append(rs, fmt.Sprintf(`{"username": %q}`, r))
	}
	mr := []byte(`{"iid": 12, "title": "T", "state": "opened", "source_branch": "feature/x",
	  "target_branch": "main", "author": {"username": "author.dev"},
	  "reviewers": [` + strings.Join(rs, ", ") + `]}`)
	return newCodeWriteHarness(t, "gitlab", "acme/widgets", map[string]http.HandlerFunc{
		"GET /api/v4/projects/acme/widgets/merge_requests/12": serve(mr),
		"GET /api/v4/user": serve([]byte(fmt.Sprintf(`{"id": 1, "username": %q}`, g.me))),
		"GET /api/v4/users": func(w http.ResponseWriter, r *http.Request) {
			login := r.URL.Query().Get("username")
			if login == g.failing {
				w.WriteHeader(http.StatusInternalServerError)
				w.Write([]byte(`{"message": "500 Internal Server Error"}`))
				return
			}
			if id, ok := g.users[login]; ok {
				fmt.Fprintf(w, `[{"id": %d, "username": %q}]`, id, login)
				return
			}
			w.Write([]byte(`[]`))
		},
		"PUT /api/v4/projects/acme/widgets/merge_requests/12": serve(mr),
	})
}

// edit runs pr edit against a fresh harness and returns it with the error.
func (g gitlabEdit) edit(t *testing.T, args ...string) (*writeHarness, error) {
	t.Helper()
	h := g.harness(t)
	return h, h.run(t, prEditRegistration(), "edit", append([]string{"12"}, args...)...)
}

// sentPUT is the body of the one PUT the server saw, decoded.
func sentPUT(t *testing.T, h *writeHarness) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(h.one(t, "PUT").Body, &body); err != nil {
		t.Fatalf("PUT body is not JSON: %v", err)
	}
	return body
}

// previewedPUT is the body the one [dry-run] PUT printed, decoded.
func previewedPUT(t *testing.T, out string) map[string]any {
	t.Helper()
	i := strings.Index(out, "[dry-run] PUT ")
	if i < 0 || strings.Count(out, "[dry-run] PUT ") != 1 {
		t.Fatalf("want exactly one [dry-run] PUT:\n%s", out)
	}
	const mark = "[dry-run] body: "
	j := strings.Index(out[i:], mark)
	if j < 0 {
		t.Fatalf("the [dry-run] PUT printed no body:\n%s", out)
	}
	line, _, _ := strings.Cut(out[i+j+len(mark):], "\n")
	var body map[string]any
	if err := json.Unmarshal([]byte(line), &body); err != nil {
		t.Fatalf("the previewed body is not JSON: %v\n%s", err, line)
	}
	return body
}

// sameAsPreviewed runs the edit again under --dry-run and fails unless the
// preview shows exactly the request the send made: --dry-run is what a person
// reads before saying yes, so a preview that differs from the send is a
// consent to something else.
func (g gitlabEdit) sameAsPreviewed(t *testing.T, sent map[string]any, args ...string) {
	t.Helper()
	h, err := g.edit(t, append(args, "--dry-run")...)
	if err != nil {
		t.Fatalf("the dry run failed where the send did not: %v", err)
	}
	if n := h.count("PUT"); n != 0 {
		t.Fatalf("--dry-run sent %d PUTs", n)
	}
	if got := previewedPUT(t, h.stdout.String()); !reflect.DeepEqual(got, sent) {
		t.Fatalf("--dry-run previewed\n  %v\nbut the send was\n  %v", got, sent)
	}
}

// A retitle on GitLab does not touch the reviewers: GitLab's PUT is a patch,
// so leaving reviewer_ids out leaves them alone, and nothing has to be looked
// up. It used to re-send the whole list resolved through the directory, so a
// lookup that failed during a retitle took that reviewer off.
func TestAGitLabRetitleSendsNoReviewerIDs(t *testing.T) {
	g := gitlabEdit{me: "me.dev", reviewers: []string{"a.dev", "b.dev"},
		users: map[string]int{"a.dev": 11, "b.dev": 12}}
	h, err := g.edit(t, "--title", "Better", "--yes")
	if err != nil {
		t.Fatalf("%v\nstderr: %s", err, h.stderr.String())
	}
	body := sentPUT(t, h)
	if _, ok := body["reviewer_ids"]; ok {
		t.Fatalf("a retitle sent reviewer_ids, which replaces every reviewer: %v", body)
	}
	if body["title"] != "Better" {
		t.Fatalf("title = %v, want the new one", body["title"])
	}
	for _, r := range h.requests {
		if r.Path == "/api/v4/users" {
			t.Fatalf("a retitle looked a reviewer up (%v): there is nothing to resolve", r.Query)
		}
	}
	g.sameAsPreviewed(t, body, "--title", "Better")
}

// When an edit does change the reviewers, the set it sends replaces theirs,
// so a login that did not resolve is not "left alone" -- it is taken off.
// Any failed lookup refuses the whole edit, naming the login, before anything
// is sent; the preview refuses the same way.
func TestAGitLabReviewerChangeRefusesWhenALookupFails(t *testing.T) {
	g := gitlabEdit{me: "me.dev", reviewers: []string{"a.dev", "b.dev"},
		users: map[string]int{"a.dev": 11, "c.dev": 13}, failing: "b.dev"}
	for _, mode := range []string{"--yes", "--dry-run"} {
		h, err := g.edit(t, "--reviewer", "c.dev", mode)
		if err == nil || !strings.Contains(err.Error(), "b.dev") {
			t.Fatalf("%s: err = %v, want a refusal naming b.dev", mode, err)
		}
		if n := h.count("PUT"); n != 0 {
			t.Fatalf("%s: %d PUTs went out with a reviewer unresolved", mode, n)
		}
		if strings.Contains(h.stdout.String(), "[dry-run] PUT") {
			t.Fatalf("%s: a request was previewed that would never be sent:\n%s", mode, h.stdout.String())
		}
	}
}

// GitLab lets an author review their own merge request, and Bitbucket does
// not. The exclusion is Bitbucket's, so on GitLab an author who is a reviewer
// stays one through an edit that changes the reviewers -- and the summary
// counts them as kept, which is what the body says.
func TestASelfReviewingGitLabAuthorStaysAReviewer(t *testing.T) {
	g := gitlabEdit{me: "author.dev", reviewers: []string{"author.dev", "a.dev"},
		users: map[string]int{"author.dev": 10, "a.dev": 11, "c.dev": 13}}
	h, err := g.edit(t, "--reviewer", "c.dev", "--yes")
	if err != nil {
		t.Fatalf("%v\nstderr: %s", err, h.stderr.String())
	}
	body := sentPUT(t, h)
	ids, _ := body["reviewer_ids"].([]any)
	got := fmt.Sprint(ids)
	if got != "[10 11 13]" {
		t.Fatalf("reviewer_ids = %s, want the author (10), a.dev (11) and c.dev (13)", got)
	}
	if !strings.Contains(h.stdout.String(), "2 kept, 1 added (c.dev)") {
		t.Fatalf("the summary disagrees with the body:\n%s", h.stdout.String())
	}
	g.sameAsPreviewed(t, body, "--reviewer", "c.dev")
}
