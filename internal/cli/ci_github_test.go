package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/bppdddqqqq/antler/internal/ci"
	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// Every ci read, antler pr's build line and the TUI's CI seams against a
// GitHub Actions source (spec 2026-11-18-ci-github-actions D2, D3, D5, D10),
// end to end and offline, on the rig in ci_github_rig_test.go.

const ghHead = "4f2e8c1d9a7b6e5f3c2d1a0b9e8f7d6c5b4a3e2d" // pull-12.json's head

// ghRows is each non-empty line of a listing, trimmed.
func ghRows(out string) []string {
	var rows []string
	for _, l := range strings.Split(out, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			rows = append(rows, l)
		}
	}
	return rows
}

// ghNumbers is the "#<n>" of each row of a `ci builds` listing.
func ghNumbers(out string) []string {
	var ns []string
	for _, row := range ghRows(out) {
		for _, f := range strings.Fields(row) {
			if strings.HasPrefix(f, "#") {
				ns = append(ns, f)
				break
			}
		}
	}
	return ns
}

func TestCIJobsOnGitHubListsTheWorkflowsOfEachRepository(t *testing.T) {
	r := newGHWriteRig(t, ghCentral, false)
	out, err := r.run(ciJobsRegistration(), "jobs")
	if err != nil {
		t.Fatal(err)
	}
	rows := ghRows(out)
	if len(rows) != 3 || !strings.HasSuffix(rows[0], " octo-org/repo-one/ci.yml") ||
		!strings.HasSuffix(rows[1], " octo-org/repo-one/lint.yml") || !strings.HasPrefix(rows[1], "disabled") {
		t.Errorf("jobs:\n%s", out)
	}
	if got := r.asked(); !slices.Equal(got, []string{"GET " + ghRepo + "/actions/workflows", "GET " + ghRepo + "/actions/runs"}) {
		t.Errorf("asked %v, want the one repository's workflows and its newest runs", got)
	}

	r.forget()
	_, err = r.run(ciJobsRegistration(), "jobs", "--all")
	if err == nil || err.Error() != "GitHub has no job root; name a repository, owner/repo" {
		t.Errorf("--all: %v", err)
	}
	if got := r.asked(); len(got) != 0 {
		t.Errorf("--all asked %v", got)
	}

	out, err = r.run(ciJobsRegistration(), "jobs", "octo-org/repo-one/ci.yml")
	if err != nil {
		t.Fatal(err)
	}
	if rows := ghRows(out); len(rows) != 1 || !strings.HasSuffix(rows[0], " octo-org/repo-one/ci.yml") ||
		!strings.HasPrefix(rows[0], "enabled") {
		t.Errorf("one workflow:\n%s", out)
	}
}

func TestCIBuildsOnGitHubByWorkflowBranchPullRequestCommitAndKey(t *testing.T) {
	r := newGHWriteRig(t, ghCentral, false)
	for _, c := range []struct {
		args []string
		want []string
	}{
		// Resolved under the one github.repos repository.
		{[]string{"ci.yml"}, []string{"#30433642", "#30433641", "#30433640"}},
		// The branch view leaves the pull-request run (#30433641) out.
		{[]string{"octo-org/repo-one/ci.yml/main"}, []string{"#30433642", "#30433640"}},
		// 609 is a fork's, 606 a pull_request_target run.
		{[]string{"--pr", "12"}, []string{"#610", "#608", "#607", "#605"}},
		// 698 and 697 are pull-request runs, 696 a fork's.
		{[]string{"--branch", "main"}, []string{"#701", "#700", "#699"}},
		{[]string{"--key", "KEY-1"}, []string{"#610", "#608", "#607", "#605"}},
	} {
		out, err := r.run(ciBuildsRegistration(), append([]string{"builds"}, c.args...)...)
		if err != nil {
			t.Errorf("%v: %v", c.args, err)
			continue
		}
		if got := ghNumbers(out); !slices.Equal(got, c.want) {
			t.Errorf("%v: %v, want %v\n%s", c.args, got, c.want, out)
		}
	}
	out, err := r.run(ciBuildsRegistration(), "builds", "--commit", "4f2e8c")
	if err != nil {
		t.Fatal(err)
	}
	got := ghNumbers(out)
	for _, n := range []string{"#801", "#610", "#608"} {
		if !slices.Contains(got, n) {
			t.Errorf("--commit: %s missing from %v", n, got)
		}
	}
	if slices.Contains(got, "#30433650") {
		t.Errorf("--commit listed another commit's run: %v", got)
	}

	r.env.Opts.JSON = true
	out, err = r.run(ciBuildsRegistration(), "builds", "--pr", "12")
	if err != nil {
		t.Fatal(err)
	}
	var rows []struct {
		Number int      `json:"number"`
		Job    []string `json:"job"`
	}
	if err := json.Unmarshal([]byte(out), &rows); err != nil || len(rows) != 4 {
		t.Fatalf("--json: %v\n%s", err, out)
	}
	if rows[0].Number != 610 || !slices.Equal(rows[0].Job, []string{"octo-org", "repo-one", "ci.yml"}) ||
		!slices.Equal(rows[1].Job, []string{"octo-org", "repo-one", "lint.yml"}) {
		t.Errorf("--json rows %+v: number is the run id, job [owner, repo, workflow]", rows)
	}
}

// The documented difference from Jenkins (spec D10): a build's job is its
// workflow, so the job column names the workflow where Jenkins names the
// branch or pull-request job.
func TestTheJobColumnOnGitHubIsTheWorkflow(t *testing.T) {
	r := newGHWriteRig(t, ghCentral, false)
	for _, args := range [][]string{{"--branch", "main"}, {"--pr", "12"}, {"octo-org/repo-one/ci.yml/main"}} {
		out, err := r.run(ciBuildsRegistration(), append([]string{"builds"}, args...)...)
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range ghRows(out) {
			f := strings.Fields(row)
			if job := f[len(f)-1]; job != "octo-org/repo-one/ci.yml" && job != "octo-org/repo-one/lint.yml" {
				t.Errorf("%v: job column %q in %q, want the workflow", args, job, row)
			}
		}
	}
}

func TestCIBuildOnGitHubShowsTheJobsAsStagesAndTheFailedJobsLog(t *testing.T) {
	r := newGHWriteRig(t, ghCentral, false)
	out, err := r.run(ciBuildRegistration(), "build", "octo-org/repo-one/ci.yml#30433650")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"octo-org/repo-one/ci.yml #30433650  failure\n",
		"stages:\n",
		"  SUCCESS      build ",
		"  FAILED       test (ubuntu-latest, 1.27) ",
		"failed stage: test (ubuntu-latest, 1.27)\n",
		`  error: step "Run tests" failed`,
		"--- FAIL: TestParse",
		"##[error]Process completed with exit code 1.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "failing tests") {
		t.Errorf("GitHub has no test report, so no failing-tests section:\n%s", out)
	}

	// A run of lint.yml under the ci.yml heading is a missing build.
	r.forget()
	_, err = r.run(ciBuildRegistration(), "build", "octo-org/repo-one/ci.yml#30433660")
	if !errors.Is(err, ci.ErrNoSuchBuild) || err.Error() != "no such build octo-org/repo-one/ci.yml #30433660" {
		t.Errorf("another workflow's run: %v", err)
	}
	for _, a := range r.asked() {
		if strings.Contains(a, "/30433660/") || strings.Contains(a, "/logs") {
			t.Errorf("a refused run was read past its record: %v", r.asked())
		}
	}
}

func TestCILogOnGitHubIsTheFailedJobsLogOrEveryJob(t *testing.T) {
	r := newGHWriteRig(t, ghCentral, false)
	out, err := r.run(ciLogRegistration(), "log", "octo-org/repo-one/ci.yml#30433650")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "--- FAIL: TestParse") || strings.Contains(out, "go build ./...") {
		t.Errorf("the failed job's log alone:\n%s", out)
	}

	out, err = r.run(ciLogRegistration(), "log", "octo-org/repo-one/ci.yml#30433650", "--full")
	if err != nil {
		t.Fatal(err)
	}
	b, tst, dep := strings.Index(out, "=== build ===\n"), strings.Index(out, "=== test (ubuntu-latest, 1.27) ===\n"), strings.Index(out, "=== deploy ===\n")
	if b < 0 || tst < b || dep < tst || !strings.Contains(out[b:tst], "go build ./...") || !strings.Contains(out[tst:dep], "--- FAIL: TestParse") {
		t.Errorf("--full: every job under its header, in order:\n%s", out)
	}

	r.forget()
	_, err = r.run(ciLogRegistration(), "log", "octo-org/repo-one/ci.yml#30433650", "--step", "399444600")
	if !errors.Is(err, ci.ErrNoSuchStep) || !strings.Contains(err.Error(), "job 399444600 is a job of run 30433660, not of run 30433650") {
		t.Errorf("--step of another run: %v", err)
	}
	for _, a := range r.asked() {
		if strings.HasSuffix(a, "/logs") {
			t.Errorf("another run's job log was asked for: %v", r.asked())
		}
	}
}

func TestCIParamsOnGitHubListsTheDispatchInputs(t *testing.T) {
	r := newGHWriteRig(t, ghCentral, false)
	out, err := r.run(ciParamsRegistration(), "params", "octo-org/repo-one/ci.yml")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"octo-org/repo-one/ci.yml: 3 parameters",
		`target  string  default "staging"`,
		`dry_run  boolean  default "true"`,
		`level  choice  default "debug"  choices "info", "debug"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	_, err = r.run(ciParamsRegistration(), "params", "octo-org/repo-one/lint.yml")
	want := "workflow octo-org/repo-one/lint.yml has no workflow_dispatch trigger at its default branch, so it cannot be run by hand there"
	if err == nil || err.Error() != want {
		t.Errorf("no dispatch: %v", err)
	}
}

func runGHPR(r *ghWriteRig, id, repo string) (string, error) {
	return r.run(prRegistration(), "pr", id, "--repo", repo, "--no-merge-check")
}

// The code role on the first source and the ci role on the second, one host:
// the build line judges the head over every workflow, and one failing
// workflow is a failing pull request whichever finished last.
func TestPROnGitHubJudgesTheHeadOverEveryWorkflow(t *testing.T) {
	r := newGHWriteRig(t, ghCentral, false)
	out, err := runGHPR(r, "12", "octo-org/repo-one")
	if err != nil {
		t.Fatal(err)
	}
	want := "build: failure #610 (test (ubuntu-latest, 1.27) failed) https://github.invalid/octo-org/repo-one/actions/runs/610"
	if !strings.Contains(out, want) {
		t.Errorf("want %q in:\n%s", want, out)
	}
	if !slices.Contains(r.asked(), "GET "+ghRepo+"/actions/runs") {
		t.Errorf("the pull request's runs were not read: %v", r.asked())
	}

	r.env.Opts.JSON = true
	out, err = runGHPR(r, "12", "octo-org/repo-one")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct{ Build prBuild }
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(err)
	}
	if b := doc.Build; b.State != "current" || b.Number != 610 || b.Result != "failure" || b.Commit != ghHead {
		t.Errorf("build = %+v", b)
	}

	// ci.yml's newest run (610) passes and lint.yml's (608) fails: the pull
	// request has failed, though the run that finished last passed.
	runs := ghFixture(t, "runs-pr.json")
	at := func(id string) int {
		i := strings.Index(runs, `"id": `+id+`,`)
		if i < 0 {
			t.Fatalf("no run %s in runs-pr.json", id)
		}
		return i
	}
	swap := func(id, from, to string) {
		i := at(id)
		j := strings.Index(runs[i:], from)
		runs = runs[:i+j] + to + runs[i+j+len(from):]
	}
	swap("610", `"conclusion": "failure"`, `"conclusion": "success"`)
	swap("608", `"conclusion": "success"`, `"conclusion": "failure"`)
	r.override = func(method, path string, q map[string][]string) (int, string, bool) {
		return 200, runs, method == "GET" && path == ghRepo+"/actions/runs"
	}
	r.env.Opts.JSON = false
	out, err = runGHPR(r, "12", "octo-org/repo-one")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "build: failure #608") {
		t.Errorf("one failing workflow under a newer passing one:\n%s", out)
	}
}

// Review carry-over: a pull request whose fork was deleted has no head
// repository to match runs to. "none for <sha> yet" would say it has not
// been built; the line says why it cannot be told.
func TestPROnGitHubFromADeletedForkSaysWhyItHasNoBuild(t *testing.T) {
	r := newGHWriteRig(t, ghCentral, false)
	deleted := ghDeletedFork(t)
	r.override = func(method, path string, _ map[string][]string) (int, string, bool) {
		return 200, deleted, method == "GET" && path == ghRepo+"/pulls/13"
	}
	out, err := runGHPR(r, "13", "octo-org/repo-one")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "build: unavailable (the pull request's fork was deleted") {
		t.Errorf("deleted fork:\n%s", out)
	}
	if strings.Contains(out, "build: none for") {
		t.Errorf("a deleted fork read as not built yet:\n%s", out)
	}
	if slices.Contains(r.asked(), "GET "+ghRepo+"/actions/runs") {
		t.Errorf("runs were read for a pull request no run can be matched to: %v", r.asked())
	}
}

// Spec D5's repository argument: the owner tells two same-named repositories
// apart, so other-org's pull request asks for other-org's runs.
func TestPROnGitHubAsksForTheRunsOfTheOwnerNamed(t *testing.T) {
	r := newGHWriteRig(t, `{"github":{"repos":["octo-org/repo-one","other-org/repo-one"]}}`, false)
	out, err := runGHPR(r, "12", "other-org/repo-one")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "build: failure #610") {
		t.Errorf("other-org's build line:\n%s", out)
	}
	asked := r.asked()
	if !slices.Contains(asked, "GET /repos/other-org/repo-one/actions/runs") {
		t.Errorf("other-org's runs were not asked for: %v", asked)
	}
	for _, a := range asked {
		if strings.Contains(a, "/octo-org/") {
			t.Errorf("octo-org was asked about other-org's pull request: %v", asked)
		}
	}
}

// ghWorkCode is a code host that lists pull request 12 of mine at its head,
// and says every repository's default branch is main.
type ghWorkCode struct{ workCode }

func (c *ghWorkCode) PRs(_ context.Context, _ forge.RepoRef, _ forge.PRFilter) ([]forge.PullRequest, error) {
	return []forge.PullRequest{{ID: 12, Author: forge.User{Name: "me"}, Source: forge.Ref{Commit: ghHead}}}, nil
}

func TestTheTUIsCISeamsReadAGitHubSource(t *testing.T) {
	r := newGHWriteRig(t, ghCentral, false)
	src, note := r.env.openTUICI()
	if src == nil || note != "" {
		t.Fatalf("openTUICI: %v %q", src, note)
	}
	if got := r.asked(); len(got) != 0 {
		t.Errorf("opening the source asked %v", got)
	}

	builds, _ := r.env.tuiCISeamsFrom(src)
	bs, err := builds(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	var ns []int
	for _, b := range bs {
		ns = append(ns, b.Build.Number)
		if b.Job != "octo-org/repo-one/ci.yml" && b.Job != "octo-org/repo-one/lint.yml" {
			t.Errorf("CI tab row %d job %q, want its workflow", b.Build.Number, b.Job)
		}
	}
	for _, n := range []int{801, 799, 610} {
		if !slices.Contains(ns, n) {
			t.Errorf("CI tab: run %d missing from %v", n, ns)
		}
	}

	w, err := r.env.tuiOverviewWork(&ghWorkCode{}, nil, src)(context.Background())
	if err != nil || w.BuildsErr != "" || w.PRsErr != "" {
		t.Fatalf("Work: %v %+v", err, w)
	}
	if len(w.PRs) != 1 || w.PRs[0].PR.ID != 12 || w.PRs[0].CI != "failed" {
		t.Errorf("My PRs %+v, want PR 12 failed through IsPRBuild", w.PRs)
	}
	var rows []string
	for _, b := range w.Builds {
		rows = append(rows, fmt.Sprintf("%s #%d %s", b.Subject, b.Build.Number, b.Job))
	}
	// 801 (ci.yml) and 797 (lint.yml) are each workflow's newest main run,
	// both green; ties go to the newer. 800 is dev's; 796 a fork's.
	if want := []string{"PR #12 #610 octo-org/repo-one/ci.yml", "main #801 octo-org/repo-one/ci.yml"}; !slices.Equal(rows, want) {
		t.Errorf("CI widget %v, want %v", rows, want)
	}
}

// A failing workflow on main is the main row, though another workflow's run
// is newer: the worst workflow's newest run, through IsBranchBuild.
func TestTheOverviewsMainRowOnGitHubIsTheWorstWorkflow(t *testing.T) {
	r := newGHWriteRig(t, ghCentral, false)
	runs := ghFixture(t, "runs-repo.json")
	// lint.yml's main run fails; ci.yml's newest main run (801) passes.
	i := strings.Index(runs, `"id": 797`)
	if i < 0 {
		t.Fatal("no run 797 in runs-repo.json")
	}
	j := strings.Index(runs[i:], `"conclusion": "success"`)
	runs = runs[:i+j] + `"conclusion": "failure"` + runs[i+j+len(`"conclusion": "success"`):]
	r.override = func(method, path string, q map[string][]string) (int, string, bool) {
		return 200, runs, method == "GET" && path == ghRepo+"/actions/runs" && len(q["event"]) == 0 && len(q["branch"]) == 0
	}
	src, _ := r.env.openTUICI()
	if src == nil {
		t.Fatal("no source")
	}
	w, err := r.env.tuiOverviewWork(&ghWorkCode{}, nil, src)(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var main []string
	for _, b := range w.Builds {
		if b.Subject == "main" {
			main = append(main, fmt.Sprintf("#%d %s %s", b.Build.Number, b.Status, b.Job))
		}
	}
	if want := []string{"#797 failure octo-org/repo-one/lint.yml"}; !slices.Equal(main, want) {
		t.Errorf("main row %v, want %v", main, want)
	}
}

// ghCountingStore is the rig's credential, counting every read and the key
// each read asked for.
type ghCountingStore struct {
	secret.Fake
	mu   sync.Mutex
	keys []string
	host string // a bound credential's origin; "" is unbound
}

func (s *ghCountingStore) Get(service string) (transport.Credential, error) {
	s.mu.Lock()
	s.keys = append(s.keys, service)
	s.mu.Unlock()
	c, err := s.Fake.Get(service)
	c.Host = s.host
	return c, err
}

// The code and ci sources share one credential key on one host: each client
// built reads it once, through newClient (TestEveryClientIsBuiltThroughThe
// CLIsCredentialPath holds the construction site to that), and a credential
// bound to another host is refused for the ci source exactly as for the code
// source, before anything is sent.
func TestTheGitHubCISourceUsesTheCodeRolesCredentialPath(t *testing.T) {
	r := newGHWriteRig(t, ghCentral, false)
	store := &ghCountingStore{Fake: secret.Fake{"ghci-cred": "tok"}}
	r.env.Store = store
	if _, err := runGHPR(r, "12", "octo-org/repo-one"); err != nil {
		t.Fatal(err)
	}
	if r.clients != 2 || len(store.keys) != r.clients {
		t.Errorf("%d clients, %d credential reads %v; want one read per client, two clients (code and ci)", r.clients, len(store.keys), store.keys)
	}
	for _, k := range store.keys {
		if k != "ghci-cred" {
			t.Errorf("read credential %q, want the one key both sources name", k)
		}
	}

	store.host = "https://elsewhere.invalid"
	r.forget()
	_, codeErr := r.run(prRegistration(), "pr", "12", "--repo", "octo-org/repo-one", "--no-merge-check")
	_, ciErr := r.run(ciBuildsRegistration(), "builds", "ci.yml")
	if codeErr == nil || ciErr == nil {
		t.Fatalf("a credential bound elsewhere was used: code %v, ci %v", codeErr, ciErr)
	}
	want := `credential "ghci-cred" is bound to https://elsewhere.invalid`
	if !strings.Contains(codeErr.Error(), want) || !strings.Contains(ciErr.Error(), want) {
		t.Errorf("code: %v\nci: %v", codeErr, ciErr)
	}
	if codeErr.Error() != ciErr.Error() {
		t.Errorf("refused differently:\ncode: %v\nci:   %v", codeErr, ciErr)
	}
	if got := r.asked(); len(got) != 0 {
		t.Errorf("a refused credential sent %v", got)
	}
}

// ghDeletedFork is pull-13-fork.json with its head repository gone, as
// GitHub answers once the fork is deleted.
func ghDeletedFork(t *testing.T) string {
	t.Helper()
	s := strings.Replace(ghFixture(t, "pull-13-fork.json"), `"repo": {
      "name": "repo-one",
      "full_name": "someone/repo-one"
    }`, `"repo": null`, 1)
	if !strings.Contains(s, `"repo": null`) {
		t.Fatal("the fixture's head repository was not replaced")
	}
	return s
}

// A deleted fork's pull request in one repository costs a sweep over several
// that repository alone: the others' builds still list. Named as the one
// repository, it is the error, since nothing else answers.
func TestCIBuildsPRSweepSkipsARepositoryWhosePullRequestsForkWasDeleted(t *testing.T) {
	r := newGHWriteRig(t, `{"github":{"repos":["octo-org/repo-one","octo-org/repo-two"]}}`, false)
	deleted := strings.ReplaceAll(ghDeletedFork(t), "octo-org/repo-one", "octo-org/repo-two")
	r.override = func(method, path string, _ map[string][]string) (int, string, bool) {
		return 200, deleted, method == "GET" && path == "/repos/octo-org/repo-two/pulls/12"
	}
	out, err := r.run(ciBuildsRegistration(), "builds", "--pr", "12")
	if err != nil {
		t.Fatalf("one repository's deleted fork failed the sweep: %v", err)
	}
	if got := ghNumbers(out); !slices.Equal(got, []string{"#610", "#608", "#607", "#605"}) {
		t.Errorf("repo-one's builds %v:\n%s", got, out)
	}
	_, err = r.run(ciBuildsRegistration(), "builds", "--pr", "12", "--repo", "octo-org/repo-two")
	if err == nil || !strings.Contains(err.Error(), "the pull request's fork was deleted") {
		t.Errorf("named repository: %v", err)
	}
}

// Controller ruling on spec D5: Join is identity, so a repository the person
// names outside github.repos is joined and gets a build line from its own runs.
func TestPROnGitHubOfARepositoryOutsideGithubReposStillGetsABuildLine(t *testing.T) {
	r := newGHWriteRig(t, ghCentral, false)
	out, err := runGHPR(r, "12", "octo-org/repo-two")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "build: failure #610 (test (ubuntu-latest, 1.27) failed) https://github.invalid/octo-org/repo-two/actions/runs/610") {
		t.Errorf("no build line for a repository outside github.repos:\n%s", out)
	}
	if !slices.Contains(r.asked(), "GET /repos/octo-org/repo-two/actions/runs") {
		t.Errorf("repo-two's runs were not read: %v", r.asked())
	}
}

// GitHub serves a job's log only once the job has finished (measured): ci log
// of a running build says so rather than printing nothing.
func TestCILogOfARunningBuildSaysTheLogIsNotThereYet(t *testing.T) {
	r := newGHWriteRig(t, ghCentral, false)
	var stderr bytes.Buffer
	r.env.Stderr = &stderr
	out, err := r.run(ciLogRegistration(), "log", "octo-org/repo-one/ci.yml#30433651")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stderr.String(), "the build is still running, and the server has no log for it yet") {
		t.Errorf("stderr:\n%s\nstdout:\n%s", stderr.String(), out)
	}
	// A finished build's log carries no such note.
	stderr.Reset()
	if _, err := r.run(ciLogRegistration(), "log", "octo-org/repo-one/ci.yml#30433650"); err != nil ||
		strings.Contains(stderr.String(), "still running") {
		t.Errorf("finished: %v\n%s", err, stderr.String())
	}
}

// A repository with no workflows is an empty listing, not a row for the
// repository itself, which read as a job.
func TestCIJobsOfARepositoryWithNoWorkflowsListsNone(t *testing.T) {
	r := newGHWriteRig(t, ghCentral, false)
	r.override = func(_, path string, _ map[string][]string) (int, string, bool) {
		if path == ghRepo+"/actions/workflows" {
			return 200, `{"total_count":0,"workflows":[]}`, true
		}
		return 0, "", false
	}
	out, err := r.run(ciJobsRegistration(), "jobs", "octo-org/repo-one")
	if err != nil {
		t.Fatal(err)
	}
	if rows := ghRows(out); len(rows) != 1 || rows[0] != "(no jobs)" {
		t.Errorf("jobs:\n%s", out)
	}
	// A workflow, which has no children, is still shown as itself.
	out, err = r.run(ciJobsRegistration(), "jobs", "octo-org/repo-one/ci.yml")
	if err != nil || len(ghRows(out)) != 1 {
		t.Errorf("one workflow: %v\n%s", err, out)
	}
}
