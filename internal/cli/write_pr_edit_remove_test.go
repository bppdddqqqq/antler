package cli

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"testing"
)

// --remove-reviewer takes a reviewer off an existing pull request (#218),
// which needed the web UI before. On Bitbucket the PUT carries the whole list,
// so a removal is the list without them -- every other reviewer still sent,
// sorted, as every reviewer list on the wire is, because rail 11 still holds.
func TestRemovingAReviewerSendsEveryOtherOne(t *testing.T) {
	h := newPREditHarness(t, prBody(t, eightReviewers, nil))
	if err := h.run(t, "854", "--remove-reviewer", "eva.dvorak", "--yes"); err != nil {
		t.Fatal(err)
	}
	got := reviewerNames(t, h.sent(t))
	want := []string{}
	for _, n := range eightReviewers {
		if n != "eva.dvorak" {
			want = append(want, n)
		}
	}
	sort.Strings(want)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("reviewers on the wire = %v, want %v", got, want)
	}
	if !strings.Contains(h.stdout.String(), "1 removed (eva.dvorak)") {
		t.Errorf("confirmation does not name the removal:\n%s", h.stdout.String())
	}
}

// Taking the LAST reviewer off must send an empty list. A nil one means
// "leave them alone" to the adapter, which would re-read the list and send it
// straight back: the removal would report success and change nothing.
func TestRemovingTheLastReviewerSendsAnEmptyList(t *testing.T) {
	h := newPREditHarness(t, prBody(t, []string{"jan.novak"}, nil))
	if err := h.run(t, "854", "--remove-reviewer", "jan.novak", "--yes"); err != nil {
		t.Fatal(err)
	}
	if got := reviewerNames(t, h.sent(t)); len(got) != 0 {
		t.Fatalf("reviewers on the wire = %v, want none", got)
	}
}

// A login that is not on the pull request is refused before anything is
// asked or sent: a typo would otherwise remove nobody and report success.
func TestRemovingSomebodyNotOnThePRIsRefused(t *testing.T) {
	h := newPREditHarness(t, prBody(t, eightReviewers, nil))
	err := h.run(t, "854", "--remove-reviewer", "nobody.here", "--yes")
	if err == nil || !strings.Contains(err.Error(), "is not a reviewer on PR #854") {
		t.Fatalf("err = %v, want the not-a-reviewer refusal", err)
	}
	if n := h.count("PUT"); n != 0 {
		t.Fatalf("%d PUTs sent for a refused removal", n)
	}
}

// GitHub adds and removes reviewers through separate requests, so a name
// left out of the list is not removed there; the removal is a DELETE of its
// own on requested_reviewers.
func TestRemovingAReviewerOnGitHubSendsADelete(t *testing.T) {
	h := newCodeWriteHarness(t, "github", "acme/widgets", map[string]http.HandlerFunc{
		"GET /repos/acme/widgets/pulls/5": serve([]byte(`{"number": 5, "title": "T", "state": "open",
		  "head": {"ref": "feature/x"}, "base": {"ref": "trunk"}, "user": {"login": "author-dev"},
		  "requested_reviewers": [{"login": "a-dev"}, {"login": "b-dev"}]}`)),
		"GET /user": serve([]byte(`{"login": "me-dev"}`)),
		"DELETE /repos/acme/widgets/pulls/5/requested_reviewers": serve([]byte(`{"number": 5, "title": "T", "state": "open",
		  "head": {"ref": "feature/x"}, "base": {"ref": "trunk"}, "user": {"login": "author-dev"},
		  "requested_reviewers": [{"login": "b-dev"}]}`)),
		"POST /repos/acme/widgets/pulls/5/requested_reviewers": serve([]byte(`{"number": 5, "title": "T", "state": "open",
		  "head": {"ref": "feature/x"}, "base": {"ref": "trunk"}, "user": {"login": "author-dev"},
		  "requested_reviewers": [{"login": "b-dev"}]}`)),
		"PATCH /repos/acme/widgets/pulls/5": serve([]byte(`{"number": 5, "title": "T", "state": "open",
		  "head": {"ref": "feature/x"}, "base": {"ref": "trunk"}, "user": {"login": "author-dev"},
		  "requested_reviewers": [{"login": "a-dev"}, {"login": "b-dev"}]}`)),
	})
	reg := prEditRegistration()
	cmd := reg.build(h.env, reg.spec)
	cmd.SetArgs([]string{"5", "--remove-reviewer", "a-dev", "--yes"})
	cmd.SetOut(h.stdout)
	cmd.SetErr(h.stderr)
	if err := cmd.Execute(); err != nil {
		t.Fatalf("%v\nstderr: %s", err, h.stderr.String())
	}
	var body map[string]any
	if err := json.Unmarshal(h.one(t, "DELETE").Body, &body); err != nil {
		t.Fatal(err)
	}
	if rs, _ := body["reviewers"].([]any); len(rs) != 1 || rs[0] != "a-dev" {
		t.Fatalf("DELETE body = %v, want reviewers [a-dev]", body)
	}
	for _, r := range h.requests {
		if r.Method == "POST" && strings.Contains(string(r.Body), "a-dev") {
			t.Fatalf("the removed reviewer was requested again: %s", r.Body)
		}
	}
}

// GitLab's PUT replaces reviewer_ids, and taking the last one off has to
// send [] -- a nil slice marshals to null, which is not "nobody".
func TestRemovingTheLastReviewerOnGitLabSendsAnEmptyArray(t *testing.T) {
	h := newCodeWriteHarness(t, "gitlab", "acme/widgets", map[string]http.HandlerFunc{
		"GET /api/v4/projects/acme/widgets/merge_requests/12": serve([]byte(`{"iid": 12, "title": "T",
		  "state": "opened", "source_branch": "feature/x", "target_branch": "main",
		  "author": {"username": "author.dev"}, "reviewers": [{"username": "a.dev"}]}`)),
		"GET /api/v4/user": serve([]byte(`{"id": 1, "username": "me.dev"}`)),
		"PUT /api/v4/projects/acme/widgets/merge_requests/12": serve([]byte(`{"iid": 12, "title": "T",
		  "state": "opened", "source_branch": "feature/x", "target_branch": "main",
		  "author": {"username": "author.dev"}, "reviewers": []}`)),
	})
	reg := prEditRegistration()
	cmd := reg.build(h.env, reg.spec)
	cmd.SetArgs([]string{"12", "--remove-reviewer", "a.dev", "--yes"})
	cmd.SetOut(h.stdout)
	cmd.SetErr(h.stderr)
	if err := cmd.Execute(); err != nil {
		t.Fatalf("%v\nstderr: %s", err, h.stderr.String())
	}
	put := h.one(t, "PUT")
	if !strings.Contains(string(put.Body), `"reviewer_ids":[]`) {
		t.Fatalf("PUT body = %s, want reviewer_ids []", put.Body)
	}
}

// pr edit always sent the PR's draft state, unchanged or not, and GitHub
// refuses any draft change over REST -- so every edit there failed, a plain
// retitle included. Draft now goes out only when --ready or --draft asks.
func TestARetitleOnGitHubSendsNoDraftChange(t *testing.T) {
	h := newCodeWriteHarness(t, "github", "acme/widgets", map[string]http.HandlerFunc{
		"GET /repos/acme/widgets/pulls/5": serve([]byte(`{"number": 5, "title": "T", "state": "open",
		  "head": {"ref": "feature/x"}, "base": {"ref": "trunk"}, "user": {"login": "author-dev"}}`)),
		"GET /user": serve([]byte(`{"login": "me-dev"}`)),
		"PATCH /repos/acme/widgets/pulls/5": serve([]byte(`{"number": 5, "title": "Better", "state": "open",
		  "head": {"ref": "feature/x"}, "base": {"ref": "trunk"}, "user": {"login": "author-dev"}}`)),
	})
	reg := prEditRegistration()
	cmd := reg.build(h.env, reg.spec)
	cmd.SetArgs([]string{"5", "-t", "Better", "--yes"})
	cmd.SetOut(h.stdout)
	cmd.SetErr(h.stderr)
	if err := cmd.Execute(); err != nil {
		t.Fatalf("%v\nstderr: %s", err, h.stderr.String())
	}
	if !strings.Contains(string(h.one(t, "PATCH").Body), `"title":"Better"`) {
		t.Fatalf("PATCH did not carry the new title")
	}
}
