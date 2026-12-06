package cli

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

const mergeablePR = `{"number":5,"state":"open","title":"t","mergeable":true,"mergeable_state":"clean",
  "head":{"ref":"x"},"base":{"ref":"main"},"html_url":"https://github.example.invalid/o/r/pull/5"}`

func mergeMethodHarness(t *testing.T, repo string) *writeHarness {
	t.Helper()
	return newCodeWriteHarness(t, "github", "o/r", map[string]http.HandlerFunc{
		"GET /repos/o/r":               serve([]byte(repo)),
		"GET /repos/o/r/pulls/5":       serve([]byte(mergeablePR)),
		"PUT /repos/o/r/pulls/5/merge": serve([]byte(`{"merged":true}`)),
	})
}

func sentMergeMethod(t *testing.T, h *writeHarness) any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(h.one(t, "PUT").Body, &body); err != nil {
		t.Fatal(err)
	}
	return body["merge_method"]
}

// A squash-only repository: with no flag the merge names squash, and the
// confirmation says which and why, so the person is not surprised by it.
func TestMergeOnGitHubDefaultsToTheMethodTheRepositoryAllows(t *testing.T) {
	h := mergeMethodHarness(t, `{"allow_merge_commit":false,"allow_squash_merge":true,"allow_rebase_merge":false}`)
	if err := h.run(t, prMergeRegistration(), "merge", "5", "--yes"); err != nil {
		t.Fatalf("%v\n%s", err, h.stderr.String())
	}
	if got := sentMergeMethod(t, h); got != "squash" {
		t.Fatalf("merge_method = %v, want squash", got)
	}
	if !strings.Contains(h.stdout.String(), "method: squash (the first the repository allows)") {
		t.Errorf("the confirmation does not say which method:\n%s", h.stdout.String())
	}
}

func TestMergeOnGitHubSendsTheMethodAsked(t *testing.T) {
	h := mergeMethodHarness(t, `{"allow_merge_commit":true,"allow_squash_merge":true,"allow_rebase_merge":true}`)
	if err := h.run(t, prMergeRegistration(), "merge", "5", "--method", "rebase", "--yes"); err != nil {
		t.Fatal(err)
	}
	if got := sentMergeMethod(t, h); got != "rebase" {
		t.Fatalf("merge_method = %v, want rebase", got)
	}
}

// The dry run is the chosen method, in the summary and in the printed request.
func TestMergeDryRunShowsTheChosenMethod(t *testing.T) {
	h := mergeMethodHarness(t, `{"allow_merge_commit":false,"allow_squash_merge":false,"allow_rebase_merge":true}`)
	if err := h.run(t, prMergeRegistration(), "merge", "5", "--dry-run"); err != nil {
		t.Fatal(err)
	}
	out := h.stdout.String()
	if !strings.Contains(out, "method: rebase") || !strings.Contains(out, `"merge_method"`) || !strings.Contains(out, "rebase") {
		t.Errorf("the dry run does not show the method:\n%s", out)
	}
	for _, r := range h.requests {
		if r.Method == "PUT" {
			t.Errorf("a dry run sent %s %s", r.Method, r.Path)
		}
	}
}

func TestMergeRefusesAMethodTheRepositoryForbidsBeforeSending(t *testing.T) {
	h := mergeMethodHarness(t, `{"allow_merge_commit":true,"allow_squash_merge":false,"allow_rebase_merge":true}`)
	err := h.run(t, prMergeRegistration(), "merge", "5", "--method", "squash", "--yes")
	if err == nil || !strings.Contains(err.Error(), "squash") {
		t.Fatalf("err = %v", err)
	}
	for _, r := range h.requests {
		if r.Method == "PUT" {
			t.Errorf("sent %s %s", r.Method, r.Path)
		}
	}
}

// Bitbucket Data Center's merge strategy is a repository setting the merge
// request does not carry, so --method is refused by name there, with no
// request made.
func TestMergeMethodIsRefusedByNameOnBitbucket(t *testing.T) {
	h := newCodeWriteHarness(t, "bitbucket", "PROJ/repo", nil)
	err := h.run(t, prMergeRegistration(), "merge", "5", "--method", "squash", "--yes")
	if err == nil || !strings.Contains(err.Error(), "--method is not available on") || !strings.Contains(err.Error(), "bitbucket") {
		t.Fatalf("err = %v", err)
	}
	if len(h.requests) != 0 {
		t.Errorf("requests were made: %+v", h.requests)
	}
}
