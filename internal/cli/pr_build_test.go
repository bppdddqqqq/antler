package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/ci"
	"github.com/bppdddqqqq/antler/internal/ci/jenkinsv2"
	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/forge"
)

const (
	prBuildHead = "aaaaaaa1111111111111111111111111111111aa"
	prBuildOld  = "bbbbbbb2222222222222222222222222222222bb"
	prBuildPath = "/rest/api/1.0/projects/PROJ/repos/repo-one/pull-requests/854"
	prBuildJob  = ciPRProject + "/job/PR-854"
)

func prBuildWire(state, head string) string {
	return fmt.Sprintf(`{"id":854,"state":%q,"title":"Wire the grid","description":"BODY-TEXT",`+
		`"fromRef":{"displayId":"feature/KEY-123-x","id":"refs/heads/feature/KEY-123-x","latestCommit":%q},`+
		`"toRef":{"displayId":"master","id":"refs/heads/master"},`+
		`"author":{"user":{"name":"user-0000","displayName":"User Zero"}},"reviewers":[],"links":{"self":[{"href":"https://code.invalid/pr/854"}]}}`, state, head)
}

func prBuildRunning(n int, sha string) string {
	return fmt.Sprintf(`{"number":%d,"result":null,"building":true,"timestamp":1760000900000,"duration":0,`+
		`"actions":[{"lastBuiltRevision":{"SHA1":%q}}]}`, n, sha)
}

// prBuildRig serves a PR in the given state and the PR job's builds.
func prBuildRig(t *testing.T, state string, builds string) *ciRig {
	t.Helper()
	r := newCIRig(t, func(p string) (int, string) {
		switch p {
		case prBuildJob + "/api/json":
			if builds == "" {
				return 404, "Not Found"
			}
			return 200, `{"builds":[` + builds + `]}`
		case prBuildJob + "/7/wfapi/describe":
			return 200, ciFixture(t, "wfapi-describe-failed.json")
		}
		return 404, "Not Found"
	})
	r.code[prBuildPath] = prBuildWire(state, prBuildHead)
	return r
}

func runPRBuild(t *testing.T, r *ciRig, extra ...string) (string, error) {
	t.Helper()
	return r.run(prRegistration(), append([]string{"pr", "854", "--repo", "repo-one", "--no-merge-check"}, extra...)...)
}

func TestPRShowsTheBuildOfItsCurrentHead(t *testing.T) {
	r := prBuildRig(t, "OPEN", ciWireBuild(8, "SUCCESS", prBuildOld, 1760000000000)+","+ciWireBuild(7, "FAILURE", prBuildHead, 1760000500000)+","+ciWireBuild(6, "SUCCESS", prBuildHead, 1760000100000))
	out, err := runPRBuild(t, r)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	// #8 is newer but of an older commit; the head's newest build is #7.
	if !strings.Contains(out, "build: failure #7 (Test failed)") {
		t.Errorf("want the head's build and its failed stage:\n%s", out)
	}
	if !strings.Contains(out, "BODY-TEXT") {
		t.Errorf("the PR body is gone:\n%s", out)
	}
	r.env.Opts.JSON = true
	out, err = runPRBuild(t, r)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(out), &raw); err != nil {
		t.Fatal(err)
	}
	var b prBuild
	if err := json.Unmarshal(raw["build"], &b); err != nil {
		t.Fatalf("no build object: %v\n%s", err, out)
	}
	if b.State != "current" || b.Number != 7 || b.Result != "failure" || b.Stage == "" || b.Commit != prBuildHead {
		t.Errorf("build = %+v", b)
	}
	if _, ok := raw["mergeBuild"]; ok {
		t.Errorf("an open PR has no mergeBuild:\n%s", out)
	}
}

func TestPRWhoseHeadMovedSaysStale(t *testing.T) {
	r := prBuildRig(t, "OPEN", ciWireBuild(3, "SUCCESS", prBuildOld, 1760000000000))
	out, err := runPRBuild(t, r)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	want := "build: none for aaaaaaa yet; last was #3 success for bbbbbbb"
	if !strings.Contains(out, want) {
		t.Errorf("want %q:\n%s", want, out)
	}
	if strings.Contains(out, "build: success") {
		t.Errorf("a stale build must not read as the PR's result:\n%s", out)
	}
	r.env.Opts.JSON = true
	out, _ = runPRBuild(t, r)
	var doc struct{ Build prBuild }
	if err := json.Unmarshal([]byte(out), &doc); err != nil || doc.Build.State != "stale" {
		t.Fatalf("json build = %+v %v\n%s", doc.Build, err, out)
	}
	if doc.Build.Result != "" || doc.Build.Number != 0 || doc.Build.Last == nil ||
		doc.Build.Last.Number != 3 || doc.Build.Last.Result != "success" || doc.Build.Last.Commit != prBuildOld {
		t.Errorf("the older build must sit under last, with no top-level result: %+v %+v\n%s", doc.Build, doc.Build.Last, out)
	}
}

func TestPRWhoseNewestBuildRunsWithoutARevisionSaysSo(t *testing.T) {
	r := prBuildRig(t, "OPEN", prBuildRunning(9, ""))
	out, err := runPRBuild(t, r)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, "last was #9 running (revision not yet known)") || strings.Contains(out, "no result") {
		t.Errorf("output:\n%s", out)
	}
}

func TestPRWhoseNewestBuildRunsOfAnOlderCommitSaysRunningNotNoResult(t *testing.T) {
	r := prBuildRig(t, "OPEN", prBuildRunning(9, prBuildOld))
	out, err := runPRBuild(t, r)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, "last was #9 running for bbbbbbb") || strings.Contains(out, "no result") {
		t.Errorf("output:\n%s", out)
	}
}

func TestPRWithABuildOfTheHeadRunningSaysRunning(t *testing.T) {
	// The older build was green; the running one must not read as that green.
	r := prBuildRig(t, "OPEN", prBuildRunning(9, prBuildHead)+","+ciWireBuild(8, "SUCCESS", prBuildOld, 1760000000000))
	out, err := runPRBuild(t, r)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, "build: running #9") || strings.Contains(out, "build: success") {
		t.Errorf("output:\n%s", out)
	}
}

func TestPRWhenJenkinsFailsStillPrints(t *testing.T) {
	r := newCIRig(t, func(p string) (int, string) { return 401, "Unauthorized" })
	r.code[prBuildPath] = prBuildWire("OPEN", prBuildHead)
	out, err := runPRBuild(t, r)
	if err != nil {
		t.Fatalf("a CI failure must not fail pr: %v\n%s", err, out)
	}
	if !strings.Contains(out, "build: unavailable (") || !strings.Contains(out, "BODY-TEXT") {
		t.Errorf("401:\n%s", out)
	}

}

func TestPRWhenJenkinsRefusesTheConnectionStillPrints(t *testing.T) {
	r := prBuildRig(t, "OPEN", "")
	r.stopJenkins()
	out, err := runPRBuild(t, r)
	if err != nil {
		t.Fatalf("refused: %v\n%s", err, out)
	}
	if !strings.Contains(out, "build: unavailable (") || !strings.Contains(out, "BODY-TEXT") {
		t.Errorf("connection refused:\n%s", out)
	}
	r.env.Opts.JSON = true
	out, err = runPRBuild(t, r)
	var doc struct{ Build prBuild }
	if err != nil || json.Unmarshal([]byte(out), &doc) != nil || doc.Build.State != "unavailable" || doc.Build.Reason == "" {
		t.Errorf("json: %v %+v\n%s", err, doc.Build, out)
	}
}

// Whether a repository has CI is the ci adapter's join (ci.RepoBuilds), and
// it is asked of an adapter built with no client: a repository with no CI
// link costs no credential read, so a ci credential that is missing reaches
// only the repositories that have one.
func TestAnUnmappedRepoReadsNoCICredential(t *testing.T) {
	r := prBuildRig(t, "OPEN", ciWireBuild(3, "SUCCESS", prBuildHead, 1760000000000))
	r.env.Store = secret.Fake{"one-code-cred": "tok"} // no "one-ci"
	r.code["/rest/api/1.0/projects/PROJ/repos/repo-unmapped/pull-requests/854"] = prBuildWire("OPEN", prBuildHead)
	out, err := r.run(prRegistration(), "pr", "854", "--repo", "repo-unmapped", "--no-merge-check")
	if err != nil || strings.Contains(out, "build:") {
		t.Errorf("unmapped repo without a ci credential: %v\n%s", err, out)
	}
	// And the mapped one is told the credential is missing, as before.
	out, err = runPRBuild(t, r)
	if err != nil || !strings.Contains(out, "build: unavailable (") {
		t.Errorf("mapped repo without a ci credential: %v\n%s", err, out)
	}
}

func TestPRWithNoCIRoleOrMappingPrintsNoBuildLine(t *testing.T) {
	// A repo with no jenkins.repos entry.
	r := prBuildRig(t, "OPEN", ciWireBuild(3, "SUCCESS", prBuildHead, 1760000000000))
	r.code["/rest/api/1.0/projects/PROJ/repos/repo-unmapped/pull-requests/854"] = prBuildWire("OPEN", prBuildHead)
	out, err := r.run(prRegistration(), "pr", "854", "--repo", "repo-unmapped", "--no-merge-check")
	if err != nil || strings.Contains(out, "build:") {
		t.Errorf("unmapped repo: %v\n%s", err, out)
	}
	r.env.Opts.JSON = true
	out, _ = r.run(prRegistration(), "pr", "854", "--repo", "repo-unmapped", "--no-merge-check")
	if strings.Contains(out, `"build"`) || strings.Contains(out, "mergeBuild") {
		t.Errorf("no build key expected:\n%s", out)
	}
	if n := len(r.asked("one")); n != 0 {
		t.Errorf("Jenkins was asked %d times for an unmapped repo", n)
	}
	// A repo whose mapping has no pull-request project.
	r.code["/rest/api/1.0/projects/PROJ/repos/repo-nopr/pull-requests/854"] = prBuildWire("OPEN", prBuildHead)
	r.env.Opts.JSON = false
	out, err = r.run(prRegistration(), "pr", "854", "--repo", "repo-nopr", "--no-merge-check")
	if err != nil || strings.Contains(out, "build:") {
		t.Errorf("no PR project: %v\n%s", err, out)
	}
}

func TestAMergedPRWhosePRJobIsGoneSaysGone(t *testing.T) {
	r := prBuildRig(t, "MERGED", "")
	out, err := runPRBuild(t, r)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, "build: gone (the PR job was removed after the merge)") {
		t.Errorf("output:\n%s", out)
	}
	r.env.Opts.JSON = true
	out, _ = runPRBuild(t, r)
	var doc struct{ Build, MergeBuild prBuild }
	if err := json.Unmarshal([]byte(out), &doc); err != nil || doc.Build.State != "gone" {
		t.Errorf("json: %+v %v\n%s", doc, err, out)
	}
}

func TestAMergedPRWithoutAKnownMergeCommitSaysUnknown(t *testing.T) {
	r := prBuildRig(t, "MERGED", ciWireBuild(7, "SUCCESS", prBuildHead, 1760000500000))
	out, err := runPRBuild(t, r)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, "build: success #7") || !strings.Contains(out, "merge build: unknown (") {
		t.Errorf("output:\n%s", out)
	}
	r.env.Opts.JSON = true
	out, _ = runPRBuild(t, r)
	var doc struct{ Build, MergeBuild prBuild }
	if err := json.Unmarshal([]byte(out), &doc); err != nil || doc.Build.State != "current" ||
		doc.MergeBuild.State != "unknown" || doc.MergeBuild.Reason == "" {
		t.Errorf("json: %+v %v\n%s", doc, err, out)
	}
	// The branches project is not asked for what cannot be matched.
	if r.askedMatching("one", ciBranchProject) != 0 {
		t.Errorf("branches project was read: %v", r.asked("one"))
	}
}

// ---------- judgeBuilds across several jobs ----------

// judgeJob is one of a pull request's several jobs on a server that keeps
// each workflow apart, as GitHub Actions does.
func judgeJob(file string) ci.JobPath { return ci.JobPath{"octo-org", "repo-one", file} }

func judgeBuild(file string, n int, result string) ci.Build {
	return ci.Build{Job: judgeJob(file), Number: n, Commit: "abc", Result: result}
}

func judgeRunning(file string, n int) ci.Build {
	return ci.Build{Job: judgeJob(file), Number: n, Commit: "abc", Running: true}
}

func TestJudgeTakesTheWorstOfEachJobsNewestBuild(t *testing.T) {
	builds := []ci.Build{
		judgeBuild("test.yml", 30, "success"),
		judgeBuild("lint.yml", 20, "failure"),
		judgeBuild("test.yml", 10, "failure"),
	}
	got := judgeBuilds(context.Background(), nil, builds, "abc")
	if got.State != "current" || got.Result != "failure" || got.Number != 20 {
		t.Errorf("judged %+v, want current failure #20 (lint's newest)", got)
	}
}

func TestJudgeIgnoresAJobsOlderBuilds(t *testing.T) {
	builds := []ci.Build{
		judgeBuild("test.yml", 30, "success"),
		judgeBuild("test.yml", 20, "failure"),
		judgeBuild("lint.yml", 10, "success"),
	}
	got := judgeBuilds(context.Background(), nil, builds, "abc")
	if got.State != "current" || got.Result != "success" || got.Number != 30 {
		t.Errorf("judged %+v, want current success #30 (test's newest)", got)
	}
}

func TestJudgeRunningBeatsSuccessButNotFailure(t *testing.T) {
	got := judgeBuilds(context.Background(), nil,
		[]ci.Build{judgeBuild("test.yml", 30, "success"), judgeRunning("lint.yml", 20)}, "abc")
	if got.State != "running" || got.Number != 20 {
		t.Errorf("running and success: %+v, want running #20", got)
	}
	got = judgeBuilds(context.Background(), nil,
		[]ci.Build{judgeRunning("lint.yml", 30), judgeBuild("test.yml", 20, "failure")}, "abc")
	if got.State != "current" || got.Result != "failure" || got.Number != 20 {
		t.Errorf("running and failure: %+v, want current failure #20", got)
	}
}

// A workflow that skipped (not_built) or reported nothing does not turn a
// green pull request grey: GitHub counts a skipped or neutral workflow as
// not failing. Only when nothing else ran is it the verdict.
func TestJudgeSkippedRanksBelowSuccess(t *testing.T) {
	for _, c := range []struct {
		name   string
		builds []ci.Build
		number int
		result string
	}{
		{"skipped then success", []ci.Build{judgeBuild("lint.yml", 30, "not_built"), judgeBuild("test.yml", 20, "success")}, 20, "success"},
		{"no result then success", []ci.Build{judgeBuild("lint.yml", 30, ""), judgeBuild("test.yml", 20, "success")}, 20, "success"},
		{"skipped alone", []ci.Build{judgeBuild("lint.yml", 30, "not_built")}, 30, "not_built"},
	} {
		got := judgeBuilds(context.Background(), nil, c.builds, "abc")
		if got.State != "current" || got.Result != c.result || got.Number != c.number {
			t.Errorf("%s: %+v, want current %s #%d", c.name, got, c.result, c.number)
		}
	}
}

func TestJudgeOneJobIsTheNewestBuild(t *testing.T) {
	builds := []ci.Build{judgeBuild("test.yml", 30, "success"), judgeBuild("test.yml", 20, "failure")}
	got := judgeBuilds(context.Background(), nil, builds, "abc")
	if got.State != "current" || got.Result != "success" || got.Number != 30 {
		t.Errorf("judged %+v, want current success #30", got)
	}
}

// repoRecording is the Jenkins adapter, recording the repository every
// ci.RepoBuilds question was asked about.
type repoRecording struct {
	*jenkinsv2.Adapter
	repos *[]string
}

func (a repoRecording) Join(repo string) (ci.RepoJoin, error) {
	*a.repos = append(*a.repos, repo)
	return a.Adapter.Join(repo)
}

func (a repoRecording) PRJob(repo string, id int64) ci.JobPath {
	*a.repos = append(*a.repos, repo)
	return a.Adapter.PRJob(repo, id)
}

func (a repoRecording) PRBuilds(ctx context.Context, repo string, id int64, limit int) ([]ci.Build, error) {
	*a.repos = append(*a.repos, repo)
	return a.Adapter.PRBuilds(ctx, repo, id, limit)
}

// A bare slug cannot tell octo-org/repo-one from other-org/repo-one, so the
// CI server is handed the owner too; Jenkins keys on the last segment, which
// is still the slug, and finds the same job.
func TestThePRsBuildIsAskedForByOwnerAndSlug(t *testing.T) {
	r := prBuildRig(t, "OPEN", ciWireBuild(7, "SUCCESS", prBuildHead, 1760000500000))
	var repos []string
	swapCIReader(t, func(a *jenkinsv2.Adapter) ci.CI { return repoRecording{a, &repos} })
	pr := forge.PullRequest{ID: 854, State: "open", Repository: forge.RepoID{Project: "octo-org", Slug: "repo-one"},
		Source: forge.Ref{Commit: prBuildHead}}
	check := func(what, ref, want string, run func(forge.RepoRef) (state string, number int)) {
		t.Helper()
		repos = nil
		before := r.askedMatching("one", prBuildJob+"/api/json")
		if state, n := run(forge.ParseRepoRef(ref)); state != "current" || n != 7 {
			t.Errorf("%s of %s: %s #%d, want Jenkins' current #7", what, ref, state, n)
		}
		if r.askedMatching("one", prBuildJob+"/api/json") == before {
			t.Errorf("%s of %s never reached the PR job: %v", what, ref, r.asked("one"))
		}
		if len(repos) == 0 {
			t.Errorf("%s of %s asked the CI server nothing", what, ref)
		}
		for _, got := range repos {
			if got != want {
				t.Errorf("%s of %s asked about %q, want %q (all: %v)", what, ref, got, want, repos)
			}
		}
	}
	ctx := context.Background()
	viaPR := func(ref forge.RepoRef) (string, int) {
		b, _ := r.env.prBuilds(ctx, ref, &pr)
		if b == nil {
			return "", 0
		}
		return b.State, b.Number
	}
	check("prBuilds", "octo-org/repo-one", "octo-org/repo-one", viaPR)
	check("prBuilds", "repo-one", "repo-one", viaPR)
	c, rb, err := r.env.ciRepoBuilds()
	if err != nil {
		t.Fatal(err)
	}
	card := r.env.tuiPRCI(&tuiCISource{c: c, rb: rb})
	check("tuiPRCI", "octo-org/repo-one", "octo-org/repo-one", func(ref forge.RepoRef) (string, int) {
		if w, err := card(ctx, ref, pr); err != nil || w != "passed" {
			return w, 0
		}
		return "current", 7
	})
}
