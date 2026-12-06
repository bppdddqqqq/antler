package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// CreatePR was never entered by a test. The request carries the title, the
// two refs and the reviewers; the closing line reports the id the server
// gave.
//
// The routes go beyond the brief's own sketch of them: pr-create also reads
// the caller's own login (Me, GET /rest/api/1.0/projects), the repo's
// reviewer groups (always, whether or not --reviewer-group is used) and
// whether the source branch is really on the server (GET .../branches) --
// none of those are optional round trips this command can skip.
func TestCreatePostsTitleBranchesAndReviewers(t *testing.T) {
	h := newWriteHarness(t, map[string]http.HandlerFunc{
		"GET /rest/api/1.0/projects": serve([]byte(`{"values":[]}`)),
		// A non-master default, so the assertion below can only pass if this
		// route -- not a swallowed-error "master" fallback in
		// Env.defaultBranch -- is really what supplied --to.
		"GET /rest/api/1.0/projects/PROJ/repos/repo-one/branches/default": serve(
			[]byte(`{"id":"refs/heads/develop","displayId":"develop"}`)),
		"GET /rest/api/1.0/projects/PROJ/repos/repo-one/branches": serve(
			[]byte(`{"values":[{"displayId":"feature/x","id":"refs/heads/feature/x"}]}`)),
		"GET /rest/api/1.0/projects/PROJ/repos/repo-one/settings/reviewer-groups": serve([]byte(`[]`)),
		"GET /rest/api/1.0/users": serve([]byte(`{"values":[{"name":"b.dev","displayName":"B Dev","emailAddress":"b@example.invalid","active":true}]}`)),
		"POST /rest/api/1.0/projects/PROJ/repos/repo-one/pull-requests": serve([]byte(`{"id":855,"version":0,"state":"OPEN","title":"Add the thing","draft":false,
			  "fromRef":{"displayId":"feature/x","id":"refs/heads/feature/x"},"toRef":{"displayId":"master","id":"refs/heads/master"},
			  "author":{"user":{"name":"pat.sample"}},"reviewers":[{"user":{"name":"b.dev"},"status":"UNAPPROVED"}],"links":{"self":[{"href":"http://x/pr/855"}]}}`)),
	})
	if err := h.run(t, prCreateRegistration(), "create", "--repo", "repo-one", "--from", "feature/x",
		"--title", "Add the thing", "-d", "why", "--reviewer", "b.dev", "--yes"); err != nil {
		t.Fatal(err)
	}
	post := h.one(t, "POST")
	var body map[string]any
	if err := json.Unmarshal(post.Body, &body); err != nil {
		t.Fatalf("POST body is not JSON: %s", post.Body)
	}
	if body["title"] != "Add the thing" ||
		asMap(body["fromRef"])["id"] != "refs/heads/feature/x" ||
		asMap(body["toRef"])["id"] != "refs/heads/develop" {
		t.Fatalf("request lost its title, its refs, or the server-supplied default branch: %s", post.Body)
	}
	if names := reviewerNames(t, body); len(names) != 1 || names[0] != "b.dev" {
		t.Fatalf("reviewers on the wire: %v", names)
	}
	if !strings.Contains(h.stdout.String(), "#855") {
		t.Fatalf("closing line does not name the created PR:\n%s", h.stdout.String())
	}
}

// A short branch name loses the first page of a substring listing to longer
// names containing it, and the create was refused as "not on the server" for
// a branch that was there (#252). The check now pages until the exact name
// turns up, so it passes only if the second page is really asked for.
func TestCreateFindsTheBranchPastAPageOfLongerNamesContainingIt(t *testing.T) {
	var first strings.Builder
	first.WriteString(`{"isLastPage":false,"nextPageStart":100,"values":[`)
	for i := 0; i < 100; i++ {
		if i > 0 {
			first.WriteString(",")
		}
		fmt.Fprintf(&first, `{"displayId":"feature/dev-%d"}`, i)
	}
	first.WriteString(`]}`)
	h := newWriteHarness(t, map[string]http.HandlerFunc{
		"GET /rest/api/1.0/projects": serve([]byte(`{"values":[]}`)),
		"GET /rest/api/1.0/projects/PROJ/repos/repo-one/branches": func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("filterText") != "dev" {
				t.Errorf("filterText = %q, want the branch name", r.URL.Query().Get("filterText"))
			}
			if r.URL.Query().Get("start") == "100" {
				w.Write([]byte(`{"isLastPage":true,"values":[{"displayId":"dev"}]}`))
				return
			}
			w.Write([]byte(first.String()))
		},
		"GET /rest/api/1.0/projects/PROJ/repos/repo-one/settings/reviewer-groups": serve([]byte(`[]`)),
		"POST /rest/api/1.0/projects/PROJ/repos/repo-one/pull-requests": serve([]byte(`{"id":856,"version":0,"state":"OPEN","title":"dev","draft":false,
			  "fromRef":{"displayId":"dev","id":"refs/heads/dev"},"toRef":{"displayId":"master","id":"refs/heads/master"},
			  "author":{"user":{"name":"pat.sample"}},"reviewers":[],"links":{"self":[{"href":"http://x/pr/856"}]}}`)),
	})
	if err := h.run(t, prCreateRegistration(), "create", "--repo", "repo-one", "--from", "dev",
		"--to", "master", "--no-default-reviewers", "--yes"); err != nil {
		t.Fatalf("%v\nstderr: %s", err, h.stderr.String())
	}
	h.one(t, "POST")
}

// The exact lookup still refuses a branch that is really absent: a 404 from
// the single-branch endpoint is the answer "not pushed", not an error.
func TestCreateRefusesABranchTheExactLookupDoesNotFind(t *testing.T) {
	h := newCodeWriteHarness(t, "github", "acme/widgets", map[string]http.HandlerFunc{
		"GET /repos/acme/widgets": serve([]byte(`{"default_branch": "trunk"}`)),
		"GET /user":               serve([]byte(`{"login": "me-dev"}`)),
	})
	err := h.run(t, prCreateRegistration(), "create", "--from", "feature/x", "--yes")
	if err == nil || !strings.Contains(err.Error(), "is not on the server") {
		t.Fatalf("err = %v, want the not-pushed refusal", err)
	}
	for _, r := range h.requests {
		if r.Method == "POST" {
			t.Fatalf("sent a create for a branch the server does not have: %s", r.Path)
		}
	}
}

// Bitbucket takes draft as a field on the create, sent only when asked: a
// create without --draft must stay the request it always was.
func TestCreateSendsDraftToBitbucketOnlyWhenAsked(t *testing.T) {
	for _, draft := range []bool{true, false} {
		h := newWriteHarness(t, map[string]http.HandlerFunc{
			"GET /rest/api/1.0/projects": serve([]byte(`{"values":[]}`)),
			"GET /rest/api/1.0/projects/PROJ/repos/repo-one/branches": serve(
				[]byte(`{"isLastPage":true,"values":[{"displayId":"feature/x"}]}`)),
			"GET /rest/api/1.0/projects/PROJ/repos/repo-one/settings/reviewer-groups": serve([]byte(`[]`)),
			"POST /rest/api/1.0/projects/PROJ/repos/repo-one/pull-requests": serve([]byte(`{"id":857,"version":0,"state":"OPEN","title":"T","draft":true,
			  "fromRef":{"displayId":"feature/x","id":"refs/heads/feature/x"},"toRef":{"displayId":"master","id":"refs/heads/master"},
			  "author":{"user":{"name":"pat.sample"}},"reviewers":[],"links":{"self":[{"href":"http://x/pr/857"}]}}`)),
		})
		args := []string{"--repo", "repo-one", "--from", "feature/x", "--to", "master", "-t", "T", "--no-default-reviewers", "--yes"}
		if draft {
			args = append(args, "--draft")
		}
		if err := h.run(t, prCreateRegistration(), "create", args...); err != nil {
			t.Fatalf("draft=%v: %v\nstderr: %s", draft, err, h.stderr.String())
		}
		var body map[string]any
		if err := json.Unmarshal(h.one(t, "POST").Body, &body); err != nil {
			t.Fatal(err)
		}
		if v, ok := body["draft"]; draft && v != true || !draft && ok {
			t.Errorf("draft=%v: body draft = %v (present %v)", draft, v, ok)
		}
	}
}
