package cli

import (
	"net/http"
	"strings"
	"testing"
)

// Merge is the most destructive verb the binary has, and until now no test
// entered bitbucketv1.Merge at all. Bitbucket locks the merge on the PR's
// version, so the request must carry the version it just read -- twice, in
// the query and the body, the way the Python implementation sends it.
//
// The GET route for the pull request itself answers three times over the run
// (the merge-check fetch, Merge's own re-read of the version, and the
// closing read-back), and only the last of those may report MERGED -- Merge
// discards the POST's own response body, so what the command prints is read
// back with a fresh GET, and a route that always answered the same bytes
// would grade nothing about that read-back.
func TestMergeSendsTheVersionItRead(t *testing.T) {
	merged := false
	h := newWriteHarness(t, map[string]http.HandlerFunc{
		"GET /rest/api/1.0/projects/PROJ/repos/repo-one/pull-requests/854": func(w http.ResponseWriter, r *http.Request) {
			extra := map[string]any{"version": 3}
			if merged {
				extra = map[string]any{"version": 4, "state": "MERGED"}
			}
			w.Write(prBody(t, eightReviewers, extra))
		},
		"GET /rest/api/1.0/projects/PROJ/repos/repo-one/pull-requests/854/merge": serve(
			[]byte(`{"canMerge":true,"conflicted":false,"vetoes":[]}`)),
		"POST /rest/api/1.0/projects/PROJ/repos/repo-one/pull-requests/854/merge": func(w http.ResponseWriter, r *http.Request) {
			merged = true
			w.Write([]byte(`{"id":854,"state":"MERGED","version":4}`))
		},
	})
	if err := h.run(t, prMergeRegistration(), "merge", "854", "--yes"); err != nil {
		t.Fatal(err)
	}
	post := h.one(t, "POST")
	// A real send is compact JSON (pkg/transport.MarshalNoEscape), not the
	// space-after-colon PyJSON --dry-run prints -- so the body is checked
	// against the wire shape rather than the dry-run one.
	if post.Query.Get("version") != "3" || !strings.Contains(string(post.Body), `"version":3`) {
		t.Fatalf("merge did not carry version 3: %s %s", post.Query, post.Body)
	}
	if !strings.Contains(h.stdout.String(), "MERGED") {
		t.Fatalf("closing line does not report the server's state:\n%s", h.stdout.String())
	}
}
