package gitlabv4

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

func checksHarness(t *testing.T, routes map[string]string, next map[string]bool) (*Adapter, *[]string) {
	t.Helper()
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		k := r.URL.EscapedPath()
		if p := r.URL.Query().Get("page"); p != "" {
			k += "?page=" + p
		}
		asked = append(asked, k)
		body, ok := routes[k]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if next[k] {
			w.Header().Set("X-Next-Page", "2")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	c, err := transport.New(config.Target{Name: "t", Host: strings.TrimPrefix(srv.URL, "http://"), CredentialKey: "k", Kind: "gitlab"},
		secret.Credentials(secret.Fake{"k": "tok"}), transport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSchemeForTest("http", srv.Client())
	return New(c, "code.example.invalid", "test-code"), &asked
}

const glProject = "/api/v4/projects/group%2Fproject"

func TestGitLabCommitChecksNormalisesAndPages(t *testing.T) {
	a, _ := checksHarness(t, map[string]string{
		glProject + "/repository/commits/abc/statuses": `[
		  {"name":"test","status":"running","started_at":"2026-11-13T10:00:00Z"},
		  {"name":"deploy","status":"manual"},
		  {"name":"ext","status":"failed","target_url":"https://ci.example.invalid/1","description":"broke","finished_at":"2026-11-13T11:00:00Z"}]`,
		glProject + "/repository/commits/abc/statuses?page=2": `[{"name":"lint","status":"canceled"}]`,
	}, map[string]bool{glProject + "/repository/commits/abc/statuses": true})
	got, err := a.CommitChecks(context.Background(), forge.ParseRepoRef("group/project"), "abc")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"test": forge.CheckRunning, "deploy": forge.CheckSkipped, "ext": forge.CheckFailure, "lint": forge.CheckCancelled}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for _, c := range got {
		if want[c.Key] != c.State {
			t.Errorf("%s = %s, want %s", c.Key, c.State, want[c.Key])
		}
	}
	if got[2].URL == "" || got[2].Updated.IsZero() || got[0].Updated.IsZero() {
		t.Errorf("lost a URL or time: %+v", got)
	}
}

// Measured on gitlab.com: a merged-results pipeline runs on a merge commit
// GitLab makes, so the head commit's own statuses can be empty while the
// pipeline runs. PRChecks reads the head pipeline's commit too, marks those
// checks with it, and lets the pipeline's entry win a shared name -- and the
// merge request it already read is not read again.
func TestGitLabPRChecksFollowsTheHeadPipelineToItsCommit(t *testing.T) {
	a, asked := checksHarness(t, map[string]string{
		glProject + "/merge_requests/7": `{"iid":7,"state":"opened","sha":"head1","source_branch":"x","target_branch":"main",
		  "source_project_id":11,"target_project_id":11,
		  "head_pipeline":{"project_id":11,"sha":"merge1","status":"running"}}`,
		glProject + "/repository/commits/head1/statuses":         `[{"name":"ext","status":"success"},{"name":"test","status":"failed"}]`,
		"/api/v4/projects/11/repository/commits/merge1/statuses": `[{"name":"test","status":"running"}]`,
	}, nil)
	repo := forge.ParseRepoRef("group/project")
	pr, _, err := a.PR(context.Background(), repo, "7", false)
	if err != nil {
		t.Fatal(err)
	}
	if pr.Source.Commit != "head1" {
		t.Fatalf("Source.Commit = %q, want the MR's sha", pr.Source.Commit)
	}
	got, err := a.PRChecks(context.Background(), repo, pr)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %+v, want test (from the pipeline) and ext", got)
	}
	if got[0].Key != "test" || got[0].State != forge.CheckRunning || got[0].Commit != "merge1" {
		t.Errorf("pipeline entry = %+v, want test running on merge1", got[0])
	}
	if got[1].Key != "ext" || got[1].Commit != "" {
		t.Errorf("head entry = %+v, want ext with no commit of its own", got[1])
	}
	mrReads := 0
	for _, p := range *asked {
		if strings.HasSuffix(p, "/merge_requests/7") {
			mrReads++
		}
	}
	if mrReads != 1 {
		t.Errorf("read the merge request %d times, want once: %v", mrReads, *asked)
	}
}

// A fork's merge request with no pipeline yet: its head is read in the
// source project as well, where a pipeline will report.
func TestGitLabPRChecksReadsAForksSourceProject(t *testing.T) {
	a, asked := checksHarness(t, map[string]string{
		glProject + "/merge_requests/8":                         `{"iid":8,"state":"opened","sha":"head2","source_project_id":22,"target_project_id":11}`,
		glProject + "/repository/commits/head2/statuses":        `[]`,
		"/api/v4/projects/22/repository/commits/head2/statuses": `[{"name":"build","status":"pending"}]`,
	}, nil)
	repo := forge.ParseRepoRef("group/project")
	// No PR read first: PRChecks reads the merge request itself.
	got, err := a.PRChecks(context.Background(), repo, &forge.PullRequest{ID: 8, Source: forge.Ref{Commit: "head2"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].State != forge.CheckPending || got[0].Commit != "" {
		t.Fatalf("got %+v (asked %v)", got, *asked)
	}
}

// Head pipeline on the head commit in the same project: one statuses read.
func TestGitLabPRChecksReadsOnceWhenThePipelineIsOnTheHead(t *testing.T) {
	a, asked := checksHarness(t, map[string]string{
		glProject + "/merge_requests/9":              `{"iid":9,"sha":"h","source_project_id":11,"target_project_id":11,"head_pipeline":{"project_id":11,"sha":"h"}}`,
		glProject + "/repository/commits/h/statuses": `[]`,
	}, nil)
	repo := forge.ParseRepoRef("group/project")
	pr, _, _ := a.PR(context.Background(), repo, "9", false)
	got, err := a.PRChecks(context.Background(), repo, pr)
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("got %#v, %v", got, err)
	}
	if len(*asked) != 2 {
		t.Errorf("asked %v, want the MR and one statuses read", *asked)
	}
}

// A branch pipeline and a detached merge-request pipeline on one commit
// report the same job under two refs; it counts once, as its newest status.
func TestGitLabCommitChecksCountsAJobOnTwoRefsOnce(t *testing.T) {
	a, _ := checksHarness(t, map[string]string{
		glProject + "/repository/commits/abc/statuses": `[
		  {"id":10,"name":"test","status":"failed","ref":"feature"},
		  {"id":30,"name":"lint","status":"success","ref":"feature"},
		  {"id":20,"name":"test","status":"running","ref":"refs/merge-requests/1/head"}]`,
	}, nil)
	got, err := a.CommitChecks(context.Background(), forge.ParseRepoRef("group/project"), "abc")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Key != "test" || got[0].State != forge.CheckRunning || got[1].Key != "lint" {
		t.Fatalf("got %+v, want test (running, newest) then lint", got)
	}
}
