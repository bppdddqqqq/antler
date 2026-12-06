package githubv3

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/ci"
)

// numbers is each build's number and PR, in order, for one comparison.
func numbers(bs []ci.Build) string {
	var out []string
	for _, b := range bs {
		out = append(out, fmt.Sprintf("%d:%s", b.Number, b.PR))
	}
	return strings.Join(out, " ")
}

func TestJoinIsIdentityAndSendsNothing(t *testing.T) {
	// No client: Join and the rest of the configuration-only methods must
	// answer without one, as ciJoin asks them.
	a := New(nil, []string{"octo-org/repo-one", "octo-org/tools"})

	for _, repo := range []string{"octo-org/anything", "repo-one", "octo-org/repo-one", "tools"} {
		j, err := a.Join(repo)
		if err != nil || !j.Branches || !j.PullRequests {
			t.Errorf("Join(%q) = %+v, %v; want joined both ways", repo, j, err)
		}
	}
	for _, repo := range []string{"missing", "", "a/b/c", "/repo-one", "octo-org/"} {
		_, err := a.Join(repo)
		if !errors.Is(err, ci.ErrNotJoined) || !strings.Contains(err.Error(), "name it owner/") {
			t.Errorf("Join(%q) = %v; want ErrNotJoined", repo, err)
		}
	}
	if _, err := a.Join("a/b/c"); err == nil || !strings.Contains(err.Error(), "not a GitHub repository") {
		t.Errorf("Join(a/b/c) = %v", err)
	}
	if _, err := a.Join("missing"); err == nil || !strings.Contains(err.Error(), "name it owner/missing") {
		t.Errorf("Join(missing) = %v", err)
	}

	// The owner tells two same-named repositories apart; the bare name cannot.
	b := New(nil, []string{"octo-org/repo-one", "other-org/repo-one"})
	for _, repo := range []string{"octo-org/repo-one", "other-org/repo-one"} {
		if j, err := b.Join(repo); err != nil || !j.Branches || !j.PullRequests {
			t.Errorf("Join(%q) = %+v, %v", repo, j, err)
		}
	}
	_, err := b.Join("repo-one")
	if !errors.Is(err, ci.ErrNotJoined) || !strings.Contains(err.Error(), "name it owner/repo-one") {
		t.Errorf("ambiguous Join = %v", err)
	}
}

func TestNoSingleJobHoldsAPullRequestOrABranch(t *testing.T) {
	a := New(nil, []string{"octo-org/repo-one"})
	for _, repo := range []string{"octo-org/repo-one", "repo-one", "missing"} {
		if j := a.PRJob(repo, 12); j != nil {
			t.Errorf("PRJob(%q) = %v", repo, j)
		}
		if j := a.BranchJob(repo, "main"); j != nil {
			t.Errorf("BranchJob(%q) = %v", repo, j)
		}
	}
	if !a.IsPRBuild("octo-org/repo-one", 12, ci.Build{PR: "12"}) {
		t.Error("PR 12's build is not PR 12's")
	}
	if a.IsPRBuild("octo-org/repo-one", 12, ci.Build{PR: ""}) || a.IsPRBuild("octo-org/repo-one", 12, ci.Build{PR: "13"}) {
		t.Error("an unattributed or another PR's build is PR 12's")
	}
	on := func(branch string) ci.Build {
		return ci.Build{Job: ci.JobPath{"octo-org", "repo-one", "ci.yml"}, Branch: branch}
	}
	if !a.IsBranchBuild("octo-org/repo-one", "main", on("main")) {
		t.Error("main's build is not main's")
	}
	if a.IsBranchBuild("octo-org/repo-one", "main", on("dev")) {
		t.Error("dev's build is main's")
	}
}

// reposServer answers the pull requests, the run listings and the branches.
func reposServer(t *testing.T) (*Adapter, *[]req) {
	t.Helper()
	return serve(t, func(_ http.Header, p, q string) (int, string) {
		switch {
		case p == repoPath+"/pulls/12":
			return 200, fixture(t, "pull-12.json")
		case p == repoPath+"/pulls/13":
			return 200, fixture(t, "pull-13-fork.json")
		case p == repoPath+"/actions/runs" && strings.Contains(q, "event=pull_request"):
			return 200, fixture(t, "runs-pr.json")
		case p == repoPath+"/actions/runs" && strings.Contains(q, "branch=main"):
			return 200, fixture(t, "runs-branch-main.json")
		case p == repoPath+"/actions/runs":
			return 200, fixture(t, "runs-repo.json")
		case p == repoPath+"/branches":
			return 200, fixture(t, "branches.json")
		}
		return 404, `{"message":"Not Found"}`
	})
}

func TestPRBuildsAreTheHeadRepositorysRunsPerWorkflow(t *testing.T) {
	ctx := context.Background()
	a, asked := reposServer(t)

	builds, err := a.PRBuilds(ctx, "octo-org/repo-one", 12, 2)
	if err != nil {
		t.Fatal(err)
	}
	// 605 is ci.yml's third; 609 a fork's; 606 a pull_request_target run.
	if got := numbers(builds); got != "610:12 608:12 607:12" {
		t.Errorf("builds %s", got)
	}
	for _, b := range builds {
		want := "ci.yml"
		if b.Number == 608 {
			want = "lint.yml"
		}
		if fmt.Sprint(b.Job) != fmt.Sprint(ci.JobPath{"octo-org", "repo-one", want}) {
			t.Errorf("build %d job %v", b.Number, b.Job)
		}
	}
	want := repoPath + "/pulls/12\n" +
		repoPath + "/actions/runs?branch=feature%2FKEY-1-x&event=pull_request&per_page=100"
	if got := uris(*asked); got != want {
		t.Errorf("asked:\n%s\nwant\n%s", got, want)
	}

	// A bare name is resolved through github.repos to the same requests.
	*asked = nil
	if bs, err := a.PRBuilds(ctx, "repo-one", 12, 2); err != nil || numbers(bs) != "610:12 608:12 607:12" || uris(*asked) != want {
		t.Errorf("bare: %s %v, asked %v", numbers(bs), err, *asked)
	}

	// A fork's pull request keeps only the fork's runs, even with an empty
	// pull_requests, and each carries the pull request asked for.
	*asked = nil
	builds, err = a.PRBuilds(ctx, "octo-org/repo-one", 13, 2)
	if err != nil || numbers(builds) != "609:13" {
		t.Errorf("fork: %s %v", numbers(builds), err)
	}
	if got := uris(*asked); !strings.HasSuffix(got, "/actions/runs?branch=main&event=pull_request&per_page=100") {
		t.Errorf("fork asked:\n%s", got)
	}

	// A pull request that is not there is no such job, worded with its number.
	_, err = a.PRBuilds(ctx, "octo-org/repo-one", 99, 2)
	if !errors.Is(err, ci.ErrNoSuchJob) || !strings.Contains(err.Error(), "pull request 99 of octo-org/repo-one") {
		t.Errorf("missing PR: %v", err)
	}

	// Not joined: nothing is asked.
	*asked = nil
	if _, err := a.PRBuilds(ctx, "missing", 12, 2); !errors.Is(err, ci.ErrNotJoined) || len(*asked) != 0 {
		t.Errorf("not joined: %v, asked %v", err, *asked)
	}
}

// A pull request whose fork was deleted has a null head.repo: no run can be
// told to be its, and an empty list would read as "not built yet". It is an
// error that is not a missing job, so `antler pr` says why instead.
func TestPRBuildsOfADeletedForkSaysSoAndAsksForNoRuns(t *testing.T) {
	deleted := strings.Replace(fixture(t, "pull-13-fork.json"),
		`"repo": {
      "name": "repo-one",
      "full_name": "someone/repo-one"
    }`, `"repo": null`, 1)
	if deleted == fixture(t, "pull-13-fork.json") {
		t.Fatal("the fixture's head repository was not replaced")
	}
	a, asked := serve(t, func(_ http.Header, p, _ string) (int, string) {
		if p == repoPath+"/pulls/13" {
			return 200, deleted
		}
		return 404, `{"message":"Not Found"}`
	})
	builds, err := a.PRBuilds(context.Background(), "octo-org/repo-one", 13, 2)
	if err == nil || builds != nil {
		t.Fatalf("builds %v, err %v; want an error", builds, err)
	}
	if errors.Is(err, ci.ErrNoSuchJob) || !errors.Is(err, ci.ErrNoHeadRepository) {
		t.Errorf("a deleted fork is ErrNoHeadRepository, not a missing job: %v", err)
	}
	if !strings.HasPrefix(err.Error(), "the pull request's fork was deleted") {
		t.Errorf("err = %v", err)
	}
	if got := uris(*asked); got != repoPath+"/pulls/13" {
		t.Errorf("asked:\n%s", got)
	}
}

func TestBranchBuildsLeaveOutPullRequestAndForkRuns(t *testing.T) {
	a, asked := reposServer(t)
	builds, err := a.BranchBuilds(context.Background(), "octo-org/repo-one", "main", 1)
	if err != nil {
		t.Fatal(err)
	}
	// 699 is ci.yml's second; 698 and 697 pull-request runs; 696 a fork's.
	if got := numbers(builds); got != "701: 700:" {
		t.Errorf("builds %s", got)
	}
	if got := uris(*asked); got != repoPath+"/actions/runs?branch=main&per_page=100" {
		t.Errorf("asked %s", got)
	}
	if bs, _ := a.BranchBuilds(context.Background(), "octo-org/repo-one", "main", 5); numbers(bs) != "701: 700: 699:" {
		t.Errorf("limit 5: %s", numbers(bs))
	}
}

func TestBranchesPagesAndRefusesPastTenPages(t *testing.T) {
	a, asked := reposServer(t)
	names, err := a.Branches(context.Background(), "octo-org/repo-one")
	if err != nil || fmt.Sprint(names) != "[main feature/KEY-1-x]" {
		t.Errorf("branches %v %v", names, err)
	}
	if got := uris(*asked); got != repoPath+"/branches?per_page=100" {
		t.Errorf("asked %s", got)
	}

	b, asked := serve(t, func(h http.Header, _, _ string) (int, string) {
		h.Set("Link", `<https://api.github.invalid/x?page=99>; rel="next"`)
		return 200, fixture(t, "branches.json")
	})
	_, err = b.Branches(context.Background(), "octo-org/repo-one")
	if err == nil || !strings.Contains(err.Error(), "more than 1000 branches") || !strings.Contains(err.Error(), "--branch") {
		t.Errorf("capped: %v", err)
	}
	if len(*asked) != 10 {
		t.Errorf("asked %d pages", len(*asked))
	}
}

func TestRecentBuildsAreOneRequestAndOnePerJob(t *testing.T) {
	ctx := context.Background()
	a, asked := reposServer(t)

	builds, err := a.RecentPRBuilds(ctx, "octo-org/repo-one", 1)
	if err != nil {
		t.Fatal(err)
	}
	// 607 and 605 repeat (12, ci.yml); 606 is pull_request_target. The fork's
	// run, 609, has no pull request GitHub names.
	if got := numbers(builds); got != "610:12 609: 608:12" {
		t.Errorf("recent PR builds %s", got)
	}
	if got := uris(*asked); got != repoPath+"/actions/runs?event=pull_request&per_page=100" {
		t.Errorf("asked %s", got)
	}

	*asked = nil
	builds, err = a.RecentBranchBuilds(ctx, "octo-org/repo-one", 1)
	if err != nil {
		t.Fatal(err)
	}
	// 799 and 795 repeat (main, ci.yml) and (dev, ci.yml); 798 is a pull
	// request's; 796 a fork's.
	if got := numbers(builds); got != "801: 800: 797:" {
		t.Errorf("recent branch builds %s", got)
	}
	if got := uris(*asked); got != repoPath+"/actions/runs?per_page=100" {
		t.Errorf("asked %s", got)
	}
	// With room for every run: 798 is still a pull request's, 796 a fork's.
	if bs, _ := a.RecentBranchBuilds(ctx, "octo-org/repo-one", 5); numbers(bs) != "801: 800: 799: 797: 795:" {
		t.Errorf("perJob 5: %s", numbers(bs))
	}
}

func TestBuildZeroOnAWorkflowWhoseSearchWasCappedDoesNotPanic(t *testing.T) {
	// Five linked pages with no run on them: the capped wording must not
	// name a branch a three-segment path has none of.
	a, asked := serve(t, func(h http.Header, _, _ string) (int, string) {
		h.Set("Link", `<https://api.github.invalid/x?page=9>; rel="next"`)
		return 200, runsPage()
	})
	_, err := a.Build(context.Background(), wfP, 0)
	if !errors.Is(err, ci.ErrNoSuchBuild) || !strings.Contains(err.Error(), "no run among the first 5 pages of runs of octo-org/repo-one/ci.yml") {
		t.Errorf("capped Build(0) on a workflow: %v", err)
	}
	if len(*asked) != 5 {
		t.Errorf("asked %d", len(*asked))
	}
}

// prRun is a run of workflow wf (a file in .github/workflows), naming pull
// request pr when pr is not 0.
func prRun(id int, wf string, wfID int, event, branch, headRepo string, pr int) string {
	prs := "[]"
	if pr != 0 {
		prs = fmt.Sprintf(`[{"number":%d}]`, pr)
	}
	return fmt.Sprintf(`{"id":%d,"path":".github/workflows/%s","workflow_id":%d,"event":%q,"head_branch":%q,`+
		`"status":"completed","conclusion":"success","created_at":"2026-11-17T10:00:00Z",`+
		`"head_repository":{"full_name":%q},"pull_requests":%s}`, id, wf, wfID, event, branch, headRepo, prs)
}

func TestPullRequestViewsTellPullRequestsAndHeadsApart(t *testing.T) {
	ctx := context.Background()
	listing := runsPage(
		// A fork's same-named branch is another pull request's.
		prRun(20, "ci.yml", 1, "pull_request", "feature/KEY-1-x", "someone/repo-one", 0),
		// pull_request_target on the head branch of the head repository.
		prRun(19, "ci.yml", 1, "pull_request_target", "feature/KEY-1-x", "octo-org/repo-one", 12),
		prRun(18, "ci.yml", 1, "pull_request", "feature/KEY-1-x", "octo-org/repo-one", 12),
		// Another pull request's run of the same workflow.
		prRun(17, "ci.yml", 1, "pull_request", "dev", "octo-org/repo-one", 14),
		// A second fork's run of the same workflow.
		prRun(16, "ci.yml", 1, "pull_request", "main", "other/repo-one", 0),
	)
	a, _ := serve(t, func(_ http.Header, p, _ string) (int, string) {
		if p == repoPath+"/pulls/12" {
			return 200, fixture(t, "pull-12.json")
		}
		return 200, listing
	})
	bs, err := a.PRBuilds(ctx, "octo-org/repo-one", 12, 5)
	if err != nil || numbers(bs) != "18:12" {
		t.Errorf("PRBuilds = %s %v; want only 18", numbers(bs), err)
	}
	bs, err = a.RecentPRBuilds(ctx, "octo-org/repo-one", 1)
	if err != nil || numbers(bs) != "20: 18:12 17:14 16:" {
		t.Errorf("RecentPRBuilds = %s %v", numbers(bs), err)
	}
}
