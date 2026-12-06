package cli

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Follow-up 1: antler log finds your issues in each tracker's own terms --
// GitLab's assignee filter and GitHub's -- rather than refusing every tracker
// that does not speak JQL, and each organisation's block asks its own host
// who "me" is.
func TestLogReadsTheWorklistOfAGitLabAndAGitHubTracker(t *testing.T) {
	t.Chdir(cliOneRepoMainline(t))
	h := twoHostHarness(t)
	asked := map[string]url.Values{}
	record := func(name string, next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			asked[name] = r.URL.Query()
			next(w, r)
		}
	}
	gl := inhouseHost + " GET /api/v4/projects/inhouse/app/issues"
	gh := publicHost + " GET /repos/public/antler/issues"
	h.routes[gl] = record("gitlab", h.routes[gl])
	h.routes[gh] = record("github", h.routes[gh])
	h.routes[inhouseHost+" GET /api/v4/projects/inhouse/app/merge_requests"] = answer(`[]`)
	h.routes[publicHost+" GET /repos/public/antler/pulls"] = answer(`[]`)

	out, stderr, code := h.run("log", "--all-orgs")
	if code != 0 || strings.Contains(stderr, "JQL") {
		t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s\nrequests: %v", code, out, stderr, h.paths)
	}
	for _, want := range []string{"── inhouse  (primary) ──", "inhouse one", "── public ──", "public two"} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout lacks %q:\n%s", want, out)
		}
	}
	if q := asked["gitlab"]; q.Get("assignee_username") != "house.me" || q.Get("state") != "opened" {
		t.Errorf("GitLab was asked %v, want assignee_username=house.me and state=opened", q)
	}
	if q := asked["github"]; q.Get("assignee") != "pub.me" || q.Get("state") != "open" {
		t.Errorf("GitHub was asked %v, want assignee=pub.me and state=open", q)
	}
	// Newest first, in each adapter's own sort parameters. Without them both
	// hosts answer in creation order, and a limited worklist drops the issue
	// updated most recently (#177 was the same thing for GitLab's merge
	// requests).
	if q := asked["gitlab"]; q.Get("order_by") != "updated_at" || q.Get("sort") != "desc" {
		t.Errorf("GitLab was asked %v, want order_by=updated_at and sort=desc", q)
	}
	if q := asked["github"]; q.Get("sort") != "updated" || q.Get("direction") != "desc" {
		t.Errorf("GitHub was asked %v, want sort=updated and direction=desc", q)
	}
}

// antler status's "my open issues" is the same worklist as antler log's, and
// asked the same way: a GitLab or a GitHub tracker answers it through its own
// assignee filter, where status used to send JQL, be refused, and silently
// leave the section out.
func TestStatusListsTheOpenIssuesOfAGitLabAndAGitHubTracker(t *testing.T) {
	t.Chdir(cliOneRepoMainline(t))
	h := twoHostHarness(t)
	h.mount = map[string]bool{"status": true}
	h.routes[inhouseHost+" GET /api/v4/projects/inhouse/app/merge_requests"] = answer(`[]`)
	h.routes[publicHost+" GET /repos/public/antler/pulls"] = answer(`[]`)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"status"}, "inhouse one"},
		{[]string{"--for", "public", "status"}, "public two"},
	} {
		out, stderr, code := h.run(tc.args...)
		if code != 0 {
			t.Fatalf("%v: exit %d\nstdout:\n%s\nstderr:\n%s", tc.args, code, out, stderr)
		}
		i := strings.Index(out, "my open issues")
		if i < 0 || !strings.Contains(out[i:], tc.want) {
			t.Errorf("%v: no \"my open issues\" section listing %q:\n%s\nrequests: %v", tc.args, tc.want, out, h.paths)
		}
	}
}

// A tracker that refuses the worklist refuses for its own organisation only:
// under --all-orgs the refusal is that block's, in the adapter's own words,
// and the other organisation's block still prints its issues. The refusal is
// the GitHub adapter's own sentence for a 404, so it is the tracker refusing
// rather than antler refusing on its behalf.
func TestLogKeepsATrackersRefusalInsideItsOwnOrganisationsBlock(t *testing.T) {
	t.Chdir(cliOneRepoMainline(t))
	h := twoHostHarness(t)
	h.routes[publicHost+" GET /repos/public/antler/issues"] = http.NotFound
	h.routes[inhouseHost+" GET /api/v4/projects/inhouse/app/merge_requests"] = answer(`[]`)
	h.routes[publicHost+" GET /repos/public/antler/pulls"] = answer(`[]`)

	out, stderr, code := h.run("log", "--all-orgs")
	if code == 0 {
		t.Fatalf("exit 0 with one organisation refused\nstdout:\n%s\nstderr:\n%s", out, stderr)
	}
	i, j := strings.Index(out, "── inhouse  (primary) ──"), strings.Index(out, "── public ──")
	if i < 0 || j < i {
		t.Fatalf("both blocks should still be headed, primary first:\n%s\nstderr:\n%s", out, stderr)
	}
	if k := strings.Index(out, "inhouse one"); k < i || k > j {
		t.Errorf("the answering organisation's issue is not in its own block:\n%s\nstderr:\n%s", out, stderr)
	}
	if strings.Contains(out[j:], "public two") {
		t.Errorf("the refusing organisation's block printed an issue:\n%s", out)
	}
	if !strings.Contains(stderr, "antler: public: 404 for public/antler") {
		t.Errorf("the refusal is not public's, in the adapter's words:\n%s", stderr)
	}
	if strings.Contains(stderr, "antler: inhouse:") {
		t.Errorf("the refusal leaked into inhouse's block:\n%s", stderr)
	}
}
