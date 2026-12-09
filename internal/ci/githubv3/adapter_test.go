package githubv3

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bppdddqqqq/antler/internal/ci"
	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

type req struct{ method, uri string }

// route answers one request: its escaped path and raw query in, a status and
// a body out. h is the response's header, for a Link or a Location.
type route func(h http.Header, path, query string) (int, string)

// serve answers each request from rt, recording every one so a test can
// assert on method and wire path -- internal/ci/jenkinsv2's harness, with the
// query handed over too, because GitHub pages and filters in it.
//
// The client is httptest's (SetSchemeForTest), which replaces the production
// http.Client and its CheckRedirect: nothing here can see the transport drop
// auth headers on a cross-host redirect. That rail is proven where it lives,
// by TestARedirectToAnotherHostDropsEveryAuthHeader in pkg/transport.
func serve(t *testing.T, rt route) (*Adapter, *[]req) {
	t.Helper()
	var asked []req
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, req{r.Method, r.URL.RequestURI()})
		code, body := rt(w.Header(), r.URL.EscapedPath(), r.URL.RawQuery)
		if w.Header().Get("Content-Type") == "" {
			if strings.HasPrefix(body, "{") {
				w.Header().Set("Content-Type", "application/json")
			} else {
				w.Header().Set("Content-Type", "text/plain")
			}
		}
		w.WriteHeader(code)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	c, err := transport.New(config.Target{
		Name: "t", Host: strings.TrimPrefix(srv.URL, "http://"),
		CredentialKey: "k", Kind: "github",
	}, secret.Credentials(secret.Fake{"k": "token"}), transport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSchemeForTest("http", srv.Client())
	return New(c, []string{"octo-org/repo-one"}), &asked
}

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "tests", "fixtures", "github-actions", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func uris(asked []req) string {
	var out []string
	for _, r := range asked {
		out = append(out, r.uri)
	}
	return strings.Join(out, "\n")
}

const repoPath = "/repos/octo-org/repo-one"

var (
	repoP = ci.JobPath{"octo-org", "repo-one"}
	wfP   = ci.JobPath{"octo-org", "repo-one", "ci.yml"}
)

func TestJobAddressesEachLevel(t *testing.T) {
	ctx := context.Background()
	a, asked := serve(t, func(_ http.Header, p, _ string) (int, string) {
		switch p {
		case repoPath:
			return 200, fixture(t, "repo.json")
		case repoPath + "/actions/workflows/ci.yml":
			return 200, fixture(t, "workflow-ci.json")
		case repoPath + "/actions/workflows/lint.yml":
			return 200, fixture(t, "workflow-disabled.json")
		case repoPath + "/branches/feature/x":
			return 200, fixture(t, "branch-main.json")
		}
		return 404, `{"message":"Not Found"}`
	})

	// An owner costs nothing: GitHub has no cheap endpoint for it, and a wrong
	// one fails a step later, at the repository.
	j, err := a.Job(ctx, ci.JobPath{"octo-org"})
	if err != nil || j.Kind != "folder" || j.State != ci.StateEnabled || j.Buildable || len(*asked) != 0 {
		t.Fatalf("owner: %+v %v, asked %v", j, err, *asked)
	}

	j, err = a.Job(ctx, repoP)
	if err != nil || j.Kind != "folder" || j.State != ci.StateEnabled || j.Buildable ||
		j.URL != "https://github.invalid/octo-org/repo-one" || uris(*asked) != repoPath {
		t.Fatalf("repo: %+v %v, asked %v", j, err, *asked)
	}

	*asked = nil
	j, err = a.Job(ctx, wfP)
	if err != nil || j.Kind != "multibranch" || j.State != ci.StateEnabled || !j.Buildable || j.Last != nil ||
		uris(*asked) != repoPath+"/actions/workflows/ci.yml" {
		t.Fatalf("workflow: %+v %v, asked %v", j, err, *asked)
	}

	j, err = a.Job(ctx, ci.JobPath{"octo-org", "repo-one", "lint.yml"})
	if err != nil || j.State != ci.StateDisabled || j.Buildable {
		t.Fatalf("disabled workflow: %+v %v", j, err)
	}

	// A branch holding "/" is one segment of the path. Each "/"-separated part
	// is escaped and the "/" kept, as GitHub's branch names reach
	// /branches/{branch} in its documentation; Task 11 measures it.
	*asked = nil
	j, err = a.Job(ctx, ci.JobPath{"octo-org", "repo-one", "ci.yml", "feature/x"})
	if err != nil || j.Kind != "pipeline" || j.State != ci.StateEnabled || !j.Buildable || j.Last != nil {
		t.Fatalf("branch: %+v %v", j, err)
	}
	if got := uris(*asked); got != repoPath+"/actions/workflows/ci.yml\n"+repoPath+"/branches/feature/x" {
		t.Errorf("branch asked:\n%s", got)
	}

	for _, p := range []ci.JobPath{
		{"octo-org", "nope"},
		{"octo-org", "repo-one", "nope.yml"},
		{"octo-org", "repo-one", "ci.yml", "nope"},
	} {
		_, err := a.Job(ctx, p)
		if !errors.Is(err, ci.ErrNoSuchJob) || !strings.Contains(err.Error(), "does not exist, or this token cannot see it") ||
			!strings.Contains(err.Error(), "Actions (read)") {
			t.Errorf("%v: %v", p, err)
		}
	}
}

func TestJobEscapesEachSegmentOnce(t *testing.T) {
	a, asked := serve(t, func(http.Header, string, string) (int, string) { return 200, fixture(t, "workflow-ci.json") })
	_, _ = a.Job(context.Background(), ci.JobPath{"octo-org", "repo one", "c i.yml", "feat/a b%"})
	want := "/repos/octo-org/repo%20one/actions/workflows/c%20i.yml\n/repos/octo-org/repo%20one/branches/feat/a%20b%25"
	if got := uris(*asked); got != want {
		t.Errorf("asked:\n%s\nwant\n%s", got, want)
	}
}

func TestJobsListsARepositorysWorkflows(t *testing.T) {
	a, asked := serve(t, func(_ http.Header, p, _ string) (int, string) {
		switch p {
		case repoPath + "/actions/workflows":
			return 200, fixture(t, "workflows.json")
		case repoPath + "/actions/runs":
			return 200, fixture(t, "runs-repo.json")
		}
		return 404, `{"message":"Not Found"}`
	})
	jobs, err := a.Jobs(context.Background(), repoP)
	if err != nil {
		t.Fatal(err)
	}
	// Every workflow's newest run comes from one more request, whatever the
	// number of workflows: the repository's newest page of runs.
	if got, want := uris(*asked), repoPath+"/actions/workflows?per_page=100\n"+
		repoPath+"/actions/runs?per_page=100"; got != want {
		t.Errorf("asked:\n%s\nwant\n%s", got, want)
	}
	// --json-raw is GitHub's own listing, not the runs read after it.
	if string(a.LastRaw()) != fixture(t, "workflows.json") {
		t.Errorf("LastRaw = %.80s", a.LastRaw())
	}
	var got []string
	for _, j := range jobs {
		last := "<nil>"
		if j.Last != nil {
			last = fmt.Sprintf("#%d", j.Last.Number)
		}
		got = append(got, fmt.Sprintf("%s %s %s %v last=%s", strings.Join(j.Path, "/"), j.Kind, j.State, j.Buildable, last))
	}
	want := []string{
		// Each workflow's first run on the page, which is newest first.
		"octo-org/repo-one/ci.yml multibranch enabled true last=#801",
		"octo-org/repo-one/lint.yml multibranch disabled false last=#797",
		// A workflow outside .github/workflows/ has no file name to type, so
		// its numeric id is its segment; it is GitHub's own, which nobody
		// can run, so it is not buildable.
		// With no run on the page, it keeps no Last.
		"octo-org/repo-one/7001 multibranch enabled false last=<nil>",
	}
	for _, j := range jobs {
		if j.Last != nil && strings.Join(j.Last.Job, "/") != strings.Join(j.Path, "/") {
			t.Errorf("%v: Last is a build of %v", j.Path, j.Last.Job)
		}
	}
	// A page of runs that cannot be read leaves every Last nil, and the
	// listing stands.
	b, _ := serve(t, func(_ http.Header, p, _ string) (int, string) {
		if p == repoPath+"/actions/workflows" {
			return 200, fixture(t, "workflows.json")
		}
		return 500, `{"message":"boom"}`
	})
	if jobs, err := b.Jobs(context.Background(), repoP); err != nil || len(jobs) != 3 || jobs[0].Last != nil {
		t.Errorf("runs unreadable: %v %v", jobs, err)
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("jobs:\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// A workflow and its branch have no children, and nothing is asked.
	*asked = nil
	for _, p := range []ci.JobPath{wfP, append(append(ci.JobPath{}, wfP...), "main")} {
		if jobs, err := a.Jobs(context.Background(), p); err != nil || len(jobs) != 0 {
			t.Errorf("Jobs(%v) = %v, %v", p, jobs, err)
		}
	}
	if len(*asked) != 0 {
		t.Errorf("asked %v", *asked)
	}
}

func TestJobsFollowsLinkAndStopsAtTenPages(t *testing.T) {
	one := `{"total_count":2000,"workflows":[{"id":1,"name":"CI","path":".github/workflows/ci.yml","state":"active"}]}`
	a, asked := serve(t, func(h http.Header, _, _ string) (int, string) {
		h.Set("Link", `<https://api.github.invalid/repositories/1/actions/workflows?per_page=100&page=99>; rel="next"`)
		return 200, one
	})
	_, err := a.Jobs(context.Background(), repoP)
	if len(*asked) != 10 {
		t.Errorf("asked %d pages, want 10:\n%s", len(*asked), uris(*asked))
	}
	if (*asked)[1].uri != repoPath+"/actions/workflows?page=2&per_page=100" {
		t.Errorf("page 2 asked as %s", (*asked)[1].uri)
	}
	// A listing cut at the cap is refused rather than shown as though whole.
	if err == nil || !strings.Contains(err.Error(), "more than 10 pages") {
		t.Errorf("err = %v", err)
	}

	// With no next page, one page is all that is asked, and then the one
	// workflow's newest run.
	b, asked := serve(t, func(http.Header, string, string) (int, string) { return 200, one })
	if jobs, err := b.Jobs(context.Background(), repoP); err != nil || len(jobs) != 1 || len(*asked) != 2 {
		t.Errorf("one page: %v %v, asked %d", jobs, err, len(*asked))
	}
}

func TestJobsHasNoRoot(t *testing.T) {
	a, asked := serve(t, func(http.Header, string, string) (int, string) { return 200, "{}" })
	for _, p := range []ci.JobPath{nil, {"octo-org"}} {
		_, err := a.Jobs(context.Background(), p)
		if err == nil || err.Error() != "GitHub has no job root; name a repository, owner/repo" {
			t.Errorf("Jobs(%v): %v", p, err)
		}
	}
	if len(*asked) != 0 {
		t.Errorf("asked %v", *asked)
	}
}

func TestBuildsMapsEveryRunByTheTable(t *testing.T) {
	a, asked := serve(t, func(http.Header, string, string) (int, string) { return 200, fixture(t, "runs-workflow.json") })
	builds, err := a.Builds(context.Background(), wfP, 3)
	if err != nil {
		t.Fatal(err)
	}
	if got := uris(*asked); got != repoPath+"/actions/workflows/ci.yml/runs?per_page=3" {
		t.Errorf("asked %s", got)
	}
	at := func(s string) time.Time { tm, _ := time.Parse(time.RFC3339, s); return tm }
	want := []ci.Build{
		{Job: wfP, Number: 30433642, Running: true, Started: at("2026-11-17T10:00:05Z"),
			Cause: "push by octocat", Commit: "c5b97d5ae6c19d5c5df71a34c7fbeeda2479ccbc", Branch: "main",
			URL: "https://github.invalid/octo-org/repo-one/actions/runs/30433642"},
		{Job: wfP, Number: 30433641, Result: "success", Started: at("2026-11-16T09:00:30Z"), Duration: 4 * time.Minute,
			Cause: "pull_request by hubot", Commit: "4f2e8c1d9a7b6e5f3c2d1a0b9e8f7d6c5b4a3e2d", Branch: "feature/x", PR: "12",
			URL: "https://github.invalid/octo-org/repo-one/actions/runs/30433641"},
		// No run_started_at: Started falls back to created_at, and the
		// duration is measured from the start shown.
		{Job: wfP, Number: 30433640, Result: "aborted", Started: at("2026-11-15T08:00:00Z"), Duration: time.Minute,
			Cause: "workflow_dispatch", Commit: "9e8f7d6c5b4a3e2d4f2e8c1d9a7b6e5f3c2d1a0b", Branch: "main",
			URL: "https://github.invalid/octo-org/repo-one/actions/runs/30433640"},
	}
	if len(builds) != len(want) {
		t.Fatalf("got %d builds", len(builds))
	}
	for i := range want {
		g, w := builds[i], want[i]
		if fmt.Sprint(g.Job) != fmt.Sprint(w.Job) || g.Number != w.Number || g.Result != w.Result || g.Running != w.Running ||
			!g.Started.Equal(w.Started) || g.Duration != w.Duration || g.Cause != w.Cause || g.Commit != w.Commit ||
			g.Branch != w.Branch || g.PR != w.PR || g.URL != w.URL {
			t.Errorf("build %d:\n got %+v\nwant %+v", i, g, w)
		}
	}
}

func TestEveryRunStatusAndConclusionMapsByTheTable(t *testing.T) {
	for _, s := range []string{"queued", "in_progress", "waiting", "requested", "pending"} {
		// A conclusion on a run that is not completed is never shown as its result.
		b := toBuild(wfP, wireRun{Status: s, Conclusion: strp("success")})
		if !b.Running || b.Result != "" {
			t.Errorf("status %s: %+v", s, b)
		}
	}
	for conclusion, result := range map[string]string{
		"success": "success", "failure": "failure", "timed_out": "failure", "startup_failure": "failure",
		"cancelled": "aborted", "skipped": "not_built", "neutral": "not_built", "stale": "not_built",
		"action_required": "", "something_new": "",
	} {
		b := toBuild(wfP, wireRun{Status: "completed", Conclusion: strp(conclusion)})
		if b.Running || b.Result != result {
			t.Errorf("conclusion %s: running %v result %q, want %q", conclusion, b.Running, b.Result, result)
		}
	}
	// A running run has no duration: updated_at is not when it ended.
	b := toBuild(wfP, wireRun{Status: "in_progress", RunStartedAt: "2026-11-17T10:00:00Z", UpdatedAt: "2026-11-17T10:05:00Z"})
	if b.Duration != 0 {
		t.Errorf("running duration = %v", b.Duration)
	}
}

func strp(s string) *string { return &s }

// runsPage is a runs listing of the given runs, each a JSON object.
func runsPage(runs ...string) string {
	return `{"total_count":` + fmt.Sprint(len(runs)) + `,"workflow_runs":[` + strings.Join(runs, ",") + `]}`
}

func run(id int, event, branch, headRepo string) string {
	return fmt.Sprintf(`{"id":%d,"path":".github/workflows/ci.yml","workflow_id":161335,"event":%q,"head_branch":%q,`+
		`"status":"completed","conclusion":"success","created_at":"2026-11-17T10:00:00Z",`+
		`"head_repository":{"full_name":%q}}`, id, event, branch, headRepo)
}

func TestBuildsOnABranchDropsPullRequestAndForkRunsAndPages(t *testing.T) {
	pages := map[string]string{
		"": runsPage(run(10, "push", "main", "octo-org/repo-one"), run(9, "pull_request", "main", "octo-org/repo-one"),
			run(8, "pull_request_target", "main", "octo-org/repo-one"), run(7, "push", "main", "fork-owner/repo-one")),
		"2": runsPage(run(6, "workflow_dispatch", "main", "octo-org/repo-one"), run(5, "push", "main", "octo-org/repo-one")),
	}
	a, asked := serve(t, func(h http.Header, _, q string) (int, string) {
		page := ""
		if strings.Contains(q, "page=2") {
			page = "2"
		} else {
			h.Set("Link", `<https://api.github.invalid/x?page=2>; rel="next"`)
		}
		return 200, pages[page]
	})
	builds, err := a.Builds(context.Background(), ci.JobPath{"octo-org", "repo-one", "ci.yml", "main"}, 2)
	if err != nil {
		t.Fatal(err)
	}
	var nums []int
	for _, b := range builds {
		nums = append(nums, b.Number)
		if fmt.Sprint(b.Job) != fmt.Sprint(wfP) {
			t.Errorf("build %d job %v: a run's job is always its workflow", b.Number, b.Job)
		}
	}
	if fmt.Sprint(nums) != "[10 6]" {
		t.Errorf("builds %v, want [10 6]", nums)
	}
	want := repoPath + "/actions/workflows/ci.yml/runs?branch=main&per_page=100\n" +
		repoPath + "/actions/workflows/ci.yml/runs?branch=main&page=2&per_page=100"
	if got := uris(*asked); got != want {
		t.Errorf("asked:\n%s\nwant\n%s", got, want)
	}

	// Pages stop at five, whether or not the limit was met.
	b, asked := serve(t, func(h http.Header, _, _ string) (int, string) {
		h.Set("Link", `<https://api.github.invalid/x?page=9>; rel="next"`)
		return 200, runsPage(run(1, "pull_request", "main", "octo-org/repo-one"))
	})
	builds, err = b.Builds(context.Background(), ci.JobPath{"octo-org", "repo-one", "ci.yml", "main"}, 3)
	if err != nil || len(builds) != 0 || len(*asked) != 5 {
		t.Errorf("capped: %v %v, asked %d", builds, err, len(*asked))
	}

	// Number 0 on a branch view whose search was cut off says so: a bounded
	// search is never presented as a complete one.
	_, err = b.Build(context.Background(), ci.JobPath{"octo-org", "repo-one", "ci.yml", "main"}, 0)
	if !errors.Is(err, ci.ErrNoSuchBuild) || !strings.Contains(err.Error(), `no run of branch "main" among the newest 500 runs`) ||
		strings.Contains(err.Error(), "has no runs") {
		t.Errorf("capped Build(0): %v", err)
	}
	// Where the search was complete, nothing there is nothing there.
	c, _ := serve(t, func(http.Header, string, string) (int, string) { return 200, runsPage() })
	_, err = c.Build(context.Background(), ci.JobPath{"octo-org", "repo-one", "ci.yml", "main"}, 0)
	if !errors.Is(err, ci.ErrNoSuchBuild) || !strings.Contains(err.Error(), "has no runs") {
		t.Errorf("complete Build(0): %v", err)
	}
}

func TestBuildIsTheRunOnlyWhenItIsOnThePath(t *testing.T) {
	ctx := context.Background()
	a, asked := serve(t, func(_ http.Header, p, _ string) (int, string) {
		switch p {
		case repoPath + "/actions/runs/30433650":
			return 200, fixture(t, "run-completed.json")
		case repoPath + "/actions/runs/30433660":
			return 200, fixture(t, "run-other-workflow.json")
		case repoPath + "/actions/runs/77":
			return 200, run(77, "pull_request", "main", "octo-org/repo-one")
		case repoPath + "/actions/workflows/ci.yml/runs":
			return 200, fixture(t, "runs-workflow.json")
		}
		return 404, `{"message":"Not Found"}`
	})

	b, err := a.Build(ctx, wfP, 30433650)
	if err != nil || b.Number != 30433650 || b.Result != "failure" || fmt.Sprint(b.Job) != fmt.Sprint(wfP) ||
		uris(*asked) != repoPath+"/actions/runs/30433650" {
		t.Fatalf("build: %+v %v, asked %v", b, err, *asked)
	}
	// By numeric workflow id.
	if b, err := a.Build(ctx, ci.JobPath{"octo-org", "repo-one", "161335"}, 30433650); err != nil || b.Number != 30433650 {
		t.Errorf("by id: %+v %v", b, err)
	}
	// The base name matches exactly, case and all.
	if _, err := a.Build(ctx, ci.JobPath{"octo-org", "repo-one", "CI.yml"}, 30433650); !errors.Is(err, ci.ErrNoSuchBuild) {
		t.Errorf("CI.yml: %v", err)
	}
	// A run of another workflow is not this workflow's, and the refusal names both.
	_, err = a.Build(ctx, wfP, 30433660)
	if !errors.Is(err, ci.ErrNoSuchBuild) || !strings.Contains(err.Error(), `"lint.yml"`) || !strings.Contains(err.Error(), `"ci.yml"`) {
		t.Errorf("other workflow: %v", err)
	}
	// On a branch view, another branch and a pull-request run are not its runs.
	if _, err := a.Build(ctx, ci.JobPath{"octo-org", "repo-one", "ci.yml", "dev"}, 30433650); !errors.Is(err, ci.ErrNoSuchBuild) {
		t.Errorf("other branch: %v", err)
	}
	if b, err := a.Build(ctx, ci.JobPath{"octo-org", "repo-one", "ci.yml", "main"}, 30433650); err != nil || b.Number != 30433650 {
		t.Errorf("same branch: %+v %v", b, err)
	}
	if _, err := a.Build(ctx, ci.JobPath{"octo-org", "repo-one", "ci.yml", "main"}, 77); !errors.Is(err, ci.ErrNoSuchBuild) {
		t.Errorf("pull-request run on a branch view: %v", err)
	}
	// A run that is not there.
	if _, err := a.Build(ctx, wfP, 1); !errors.Is(err, ci.ErrNoSuchBuild) || !strings.Contains(err.Error(), "Actions (read)") {
		t.Errorf("missing: %v", err)
	}

	// Number 0 is the newest of the listing.
	*asked = nil
	if b, err := a.Build(ctx, wfP, 0); err != nil || b.Number != 30433642 ||
		uris(*asked) != repoPath+"/actions/workflows/ci.yml/runs?per_page=1" {
		t.Errorf("last: %+v %v, asked %v", b, err, *asked)
	}

	// A repository is not a workflow, and nothing is asked.
	*asked = nil
	if _, err := a.Build(ctx, repoP, 30433650); err == nil || !strings.Contains(err.Error(), "name a workflow: owner/repo/<workflow file>") {
		t.Errorf("Build on a repository: %v", err)
	}
	if _, err := a.Builds(ctx, repoP, 5); err == nil || !strings.Contains(err.Error(), "name a workflow: owner/repo/<workflow file>") {
		t.Errorf("Builds on a repository: %v", err)
	}
	if len(*asked) != 0 {
		t.Errorf("asked %v", *asked)
	}
}

// consoleServer answers the run, its jobs (jobsBody) and each job's log, the
// log as GitHub does: a 302 from the API to a second host that holds the text.
func consoleServer(t *testing.T, jobsBody string) (*Adapter, *[]req, *[]string) {
	t.Helper()
	var blobs []string
	blob := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		blobs = append(blobs, r.URL.Path)
		w.Header().Set("Content-Type", "text/plain")
		switch r.URL.Path {
		case "/logs/399444496":
			_, _ = w.Write([]byte(fixture(t, "job-log-build.txt")))
		case "/logs/399444497":
			_, _ = w.Write([]byte(fixture(t, "job-log-test.txt")))
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(blob.Close)
	a, asked := serve(t, func(h http.Header, p, _ string) (int, string) {
		switch {
		case p == repoPath:
			return 200, fixture(t, "repo.json")
		case p == repoPath+"/actions/workflows":
			return 200, fixture(t, "workflows.json")
		case p == repoPath+"/actions/workflows/ci.yml":
			return 200, fixture(t, "workflow-ci.json")
		case p == repoPath+"/actions/workflows/ci.yml/runs":
			return 200, fixture(t, "runs-workflow.json")
		case p == repoPath+"/branches/main":
			return 200, fixture(t, "branch-main.json")
		case p == repoPath+"/actions/runs/30433650":
			return 200, fixture(t, "run-completed.json")
		case p == repoPath+"/actions/jobs/399444497":
			return 200, fixture(t, "job-399444497.json")
		case p == repoPath+"/actions/runs/30433650/jobs":
			return 200, jobsBody
		case strings.HasPrefix(p, repoPath+"/actions/jobs/") && strings.HasSuffix(p, "/logs"):
			id := strings.TrimSuffix(strings.TrimPrefix(p, repoPath+"/actions/jobs/"), "/logs")
			h.Set("Location", blob.URL+"/logs/"+id)
			return 302, ""
		}
		return 404, `{"message":"Not Found"}`
	})
	return a, asked, &blobs
}

func TestConsoleIsEveryJobsLogUnderItsName(t *testing.T) {
	a, asked, blobs := consoleServer(t, fixture(t, "jobs.json"))
	text, truncated, err := a.Console(context.Background(), wfP, 30433650, 0)
	if err != nil {
		t.Fatal(err)
	}
	want := "=== build ===\n" + fixture(t, "job-log-build.txt") +
		"=== test (ubuntu-latest, 1.27) ===\n" + fixture(t, "job-log-test.txt") +
		"=== deploy ===\n"
	if text != want || truncated {
		t.Errorf("text (truncated %v):\n%s\nwant\n%s", truncated, text, want)
	}
	// The run is read to know it is this workflow's; a skipped job ran
	// nothing and has no log to ask for.
	wantAsked := repoPath + "/actions/runs/30433650\n" +
		repoPath + "/actions/runs/30433650/jobs?per_page=100\n" +
		repoPath + "/actions/jobs/399444496/logs\n" +
		repoPath + "/actions/jobs/399444497/logs"
	if got := uris(*asked); got != wantAsked {
		t.Errorf("asked:\n%s\nwant\n%s", got, wantAsked)
	}
	// The log is read through c.Do, which followed the 302 to its body.
	if fmt.Sprint(*blobs) != "[/logs/399444496 /logs/399444497]" {
		t.Errorf("blob host asked %v", *blobs)
	}
	for _, r := range *asked {
		if r.method != "GET" {
			t.Errorf("%s %s", r.method, r.uri)
		}
	}
}

func TestConsoleWithATailReadsFromTheLastJobBackwards(t *testing.T) {
	logs := func(asked []req) string {
		var out []string
		for _, r := range asked {
			if strings.HasSuffix(r.uri, "/logs") {
				out = append(out, r.uri)
			}
		}
		return strings.Join(out, " ")
	}
	// The test job's eight lines are enough for five: the build job is not read.
	a, asked, _ := consoleServer(t, fixture(t, "jobs.json"))
	text, truncated, err := a.Console(context.Background(), wfP, 30433650, 5)
	if err != nil {
		t.Fatal(err)
	}
	if got := logs(*asked); got != repoPath+"/actions/jobs/399444497/logs" {
		t.Errorf("logs read: %s", got)
	}
	testLines := strings.Split(strings.TrimSuffix(fixture(t, "job-log-test.txt"), "\n"), "\n")
	want := "=== test (ubuntu-latest, 1.27) ===\n" + strings.Join(testLines[len(testLines)-5:], "\n") + "\n" + "=== deploy ===\n"
	if text != want || !truncated {
		t.Errorf("tail 5 (truncated %v):\n%s\nwant\n%s", truncated, text, want)
	}

	// Ten lines need the build job too, read second.
	b, asked, _ := consoleServer(t, fixture(t, "jobs.json"))
	text, truncated, err = b.Console(context.Background(), wfP, 30433650, 10)
	if err != nil {
		t.Fatal(err)
	}
	if got := logs(*asked); got != repoPath+"/actions/jobs/399444497/logs "+repoPath+"/actions/jobs/399444496/logs" {
		t.Errorf("logs read: %s", got)
	}
	buildLines := strings.Split(strings.TrimSuffix(fixture(t, "job-log-build.txt"), "\n"), "\n")
	want = "=== build ===\n" + strings.Join(buildLines[len(buildLines)-2:], "\n") + "\n" +
		"=== test (ubuntu-latest, 1.27) ===\n" + fixture(t, "job-log-test.txt") + "=== deploy ===\n"
	if text != want || !truncated {
		t.Errorf("tail 10 (truncated %v):\n%s\nwant\n%s", truncated, text, want)
	}

	// A tail longer than every log is all of it, and not truncated.
	c, _, _ := consoleServer(t, fixture(t, "jobs.json"))
	if _, truncated, err := c.Console(context.Background(), wfP, 30433650, 100); err != nil || truncated {
		t.Errorf("tail 100: truncated %v, %v", truncated, err)
	}
}

func TestAJobNameCannotStartALineOfItsOwn(t *testing.T) {
	jobs := strings.Replace(fixture(t, "jobs.json"), `"name": "build"`, `"name": "build\n=== forged ===\u001b[2J"`, 1)
	a, _, _ := consoleServer(t, jobs)
	text, _, err := a.Console(context.Background(), wfP, 30433650, 0)
	if err != nil {
		t.Fatal(err)
	}
	// render.Line folds the line break; the escape is left to the guard every
	// text output passes through, and ciText strips ANSI before it.
	if !strings.HasPrefix(text, "=== build === forged ===\x1b[2J ===\n") {
		t.Errorf("header: %q", strings.SplitN(text, "\n", 2)[0])
	}
}

func TestConsoleRefusesARunOfAnotherWorkflow(t *testing.T) {
	a, asked, _ := consoleServer(t, fixture(t, "jobs.json"))
	_, _, err := a.Console(context.Background(), ci.JobPath{"octo-org", "repo-one", "lint.yml"}, 30433650, 0)
	if !errors.Is(err, ci.ErrNoSuchBuild) || len(*asked) != 1 {
		t.Errorf("err %v, asked %v", err, *asked)
	}
}

func TestTheAdapterSendsOnlyGET(t *testing.T) {
	a, asked, _ := consoleServer(t, fixture(t, "jobs.json"))
	ctx := context.Background()
	must := func(name string, err error) {
		t.Helper()
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	// The server answers every route the walk takes, so each method runs to
	// its end rather than stopping at a 404 after one request.
	_, err := a.Jobs(ctx, repoP)
	must("Jobs", err)
	_, err = a.Job(ctx, ci.JobPath{"octo-org", "repo-one", "ci.yml", "main"})
	must("Job", err)
	_, err = a.Builds(ctx, wfP, 5)
	must("Builds", err)
	_, err = a.Builds(ctx, ci.JobPath{"octo-org", "repo-one", "ci.yml", "main"}, 5)
	must("Builds on a branch", err)
	_, err = a.Build(ctx, wfP, 30433650)
	must("Build", err)
	_, err = a.Build(ctx, wfP, 0)
	must("Build 0", err)
	_, err = a.Stages(ctx, wfP, 30433650)
	must("Stages", err)
	_, _, err = a.StepLog(ctx, wfP, 30433650, "399444497", 5)
	must("StepLog", err)
	_, _, err = a.Console(ctx, wfP, 30433650, 0)
	must("Console", err)
	_, _, err = a.Console(ctx, wfP, 30433650, 3)
	must("Console tail", err)
	if len(*asked) < 10 {
		t.Fatalf("only %d requests: the walk asked too little to prove anything", len(*asked))
	}

	// RepoBuilds, against a server answering its own routes.
	rb, rbAsked := reposServer(t)
	_, err = rb.PRBuilds(ctx, "octo-org/repo-one", 12, 2)
	must("PRBuilds", err)
	_, err = rb.BranchBuilds(ctx, "octo-org/repo-one", "main", 2)
	must("BranchBuilds", err)
	_, err = rb.Branches(ctx, "octo-org/repo-one")
	must("Branches", err)
	_, err = rb.RecentPRBuilds(ctx, "octo-org/repo-one", 1)
	must("RecentPRBuilds", err)
	_, err = rb.RecentBranchBuilds(ctx, "octo-org/repo-one", 1)
	must("RecentBranchBuilds", err)
	if len(*rbAsked) < 6 {
		t.Fatalf("only %d RepoBuilds requests", len(*rbAsked))
	}
	*asked = append(*asked, *rbAsked...)
	for _, r := range *asked {
		if r.method != "GET" {
			t.Errorf("%s %s: the reader sends only GET", r.method, r.uri)
		}
	}
}

func TestASecondaryRateLimitIsWordedAndNotRetried(t *testing.T) {
	a, asked := serve(t, func(http.Header, string, string) (int, string) {
		return 403, `{"message":"You have exceeded a secondary rate limit. Please wait a few minutes before you try again.",` +
			`"documentation_url":"https://docs.github.invalid/rest/overview/rate-limits-for-the-rest-api"}`
	})
	_, err := a.Job(context.Background(), repoP)
	if err == nil || !strings.Contains(err.Error(), "GitHub's secondary rate limit") || !strings.Contains(err.Error(), "nothing was retried") {
		t.Errorf("err = %v", err)
	}
	if transport.StatusOf(err) != 403 {
		t.Errorf("the status is lost: %v", err)
	}
	if len(*asked) != 1 {
		t.Errorf("sent %d times", len(*asked))
	}

	// A 403 that is not a rate limit is left as the transport reported it.
	b, _ := serve(t, func(http.Header, string, string) (int, string) {
		return 403, `{"message":"Resource not accessible by integration"}`
	})
	if _, err := b.Job(context.Background(), repoP); err == nil || strings.Contains(err.Error(), "rate limit") {
		t.Errorf("plain 403: %v", err)
	}
}

// A secondary limit that carried Retry-After is one the transport throttled:
// a read was asked again up to three times before it reached here. So the
// words must not say "nothing was retried"; they name the wait the host gave.
// The error is shaped as the transport hands it back, its reason wrapped
// around the StatusError.
func TestASecondaryRateLimitThatNamedAWaitIsNotSaidToBeUnretried(t *testing.T) {
	se := &transport.StatusError{Code: 403, RetryAfter: 2 * time.Second,
		Body: `{"message":"You have exceeded a secondary rate limit. Please wait a few minutes before you try again."}`}
	err := rateLimited(fmt.Errorf("%w (the host asked to wait 2s; still refused after 3 attempts)", se))
	if err == nil || strings.Contains(err.Error(), "nothing was retried") {
		t.Fatalf("a throttled read claims it was not retried: %v", err)
	}
	if !strings.Contains(err.Error(), "GitHub's secondary rate limit") || !strings.Contains(err.Error(), "2s") {
		t.Fatalf("the words lost the limit or the wait: %v", err)
	}
	if transport.StatusOf(err) != 403 {
		t.Fatalf("the status is lost: %v", err)
	}
}

// xs is an endless run of x and newline bytes, for reading past a cap without
// holding a fixture that big. Every read is filled whole: a reader that
// answers 0 bytes and no error is one io.ReadAll asks for ever.
type xs struct{}

func (xs) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = "x\n"[i%2]
	}
	return len(p), nil
}

// One job's log is kept to ci.LogCap, and a read that stopped there says so:
// it used to end there as if the log did, under --full and under a tail
// alike (the tail of a cut log is the middle of it).
func TestAJobLogPastTheCapIsReportedCut(t *testing.T) {
	body, cut, err := readText(&http.Response{Body: io.NopCloser(io.LimitReader(xs{}, ci.LogCap+2))})
	if err != nil || !cut || len(body) != ci.LogCap {
		t.Fatalf("read %d bytes, cut %v, err %v; want %d, cut", len(body), cut, err, ci.LogCap)
	}
	body, cut, err = readText(&http.Response{Body: io.NopCloser(io.LimitReader(xs{}, ci.LogCap))})
	if err != nil || cut || len(body) != ci.LogCap {
		t.Fatalf("exactly the cap: %d bytes, cut %v, err %v", len(body), cut, err)
	}
}

func TestJSONRawIsGitHubsOwnRunsAndRun(t *testing.T) {
	a, _ := serve(t, func(_ http.Header, p, _ string) (int, string) {
		if strings.HasSuffix(p, "/runs") {
			return 200, fixture(t, "runs-workflow.json")
		}
		return 200, fixture(t, "run-completed.json")
	})
	if _, err := a.Builds(context.Background(), wfP, 3); err != nil || string(a.LastRaw()) != fixture(t, "runs-workflow.json") {
		t.Errorf("Builds: %v, LastRaw = %.80s", err, a.LastRaw())
	}
	var r struct {
		ID int `json:"id"`
	}
	if err := json.Unmarshal([]byte(fixture(t, "run-completed.json")), &r); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Build(context.Background(), wfP, r.ID); err != nil || string(a.LastRaw()) != fixture(t, "run-completed.json") {
		t.Errorf("Build: %v, LastRaw = %.80s", err, a.LastRaw())
	}
}
