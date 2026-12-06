package cli

import (
	"net/http"
	"strings"
	"testing"
)

// #250: right after its base moves GitHub answers `mergeable: null` while it
// recomputes, and pr merge read that as a refusal with "no reason" -- in
// Bitbucket's name, on a GitHub source. Not knowing yet is its own answer,
// and nothing is sent.
func TestMergeOnGitHubSaysAnUnfinishedCheckIsNotARefusal(t *testing.T) {
	h := newCodeWriteHarness(t, "github", "o/r", map[string]http.HandlerFunc{
		"GET /repos/o/r/pulls/5": serve([]byte(`{"number":5,"state":"open","title":"t",
		  "mergeable":null,"head":{"ref":"x"},"base":{"ref":"main"},
		  "html_url":"https://github.example.invalid/o/r/pull/5"}`)),
	})
	err := h.run(t, prMergeRegistration(), "merge", "5", "--yes")
	if err == nil {
		t.Fatal("a merge whose check has not finished must not be sent")
	}
	if !strings.Contains(err.Error(), "not finished checking") {
		t.Errorf("err = %q, want it to say the check has not finished", err)
	}
	all := h.stdout.String() + h.stderr.String() + err.Error()
	if strings.Contains(all, "Bitbucket") {
		t.Errorf("a GitHub refusal names Bitbucket:\n%s", all)
	}
	for _, r := range h.requests {
		if r.Method != "GET" {
			t.Errorf("sent %s %s", r.Method, r.Path)
		}
	}
}

// A refusal with no veto points at the pull request itself, not at a product
// the source may not be.
func TestMergeOnGitHubPointsAtThePullRequestWhenNoReasonIsGiven(t *testing.T) {
	h := newCodeWriteHarness(t, "github", "o/r", map[string]http.HandlerFunc{
		"GET /repos/o/r/pulls/5": serve([]byte(`{"number":5,"state":"open","title":"t",
		  "mergeable":false,"head":{"ref":"x"},"base":{"ref":"main"},
		  "html_url":"https://github.example.invalid/o/r/pull/5"}`)),
	})
	if err := h.run(t, prMergeRegistration(), "merge", "5", "--yes"); err == nil {
		t.Fatal("an unmergeable pull request must be refused")
	}
	out := h.stdout.String()
	if strings.Contains(out, "Bitbucket") || !strings.Contains(out, "/o/r/pull/5") {
		t.Errorf("want the PR's own URL and no product name:\n%s", out)
	}
}
