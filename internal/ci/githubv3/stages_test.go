package githubv3

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/bppdddqqqq/antler/internal/ci"
)

// stageServer answers a run's jobs over two pages, each job's document, and
// a job's log as a 302 to a second host, as consoleServer does. logStatus, when
// set, answers every logs request with that status instead.
func stageServer(t *testing.T, logStatus int) (*Adapter, *[]req) {
	t.Helper()
	blob := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte(fixture(t, "job-log-test.txt")))
	}))
	t.Cleanup(blob.Close)
	return serve(t, func(h http.Header, p, q string) (int, string) {
		switch {
		case p == repoPath+"/actions/runs/30433650/jobs":
			if strings.Contains(q, "page=2") {
				return 200, fixture(t, "jobs-page2.json")
			}
			h.Set("Link", `<https://api.github.invalid/x?page=2>; rel="next"`)
			return 200, fixture(t, "jobs.json")
		case p == repoPath+"/actions/jobs/399444497":
			return 200, fixture(t, "job-399444497.json")
		case p == repoPath+"/actions/jobs/399444600":
			return 200, fixture(t, "job-399444600.json")
		case strings.HasPrefix(p, repoPath+"/actions/jobs/") && strings.HasSuffix(p, "/logs"):
			if logStatus != 0 {
				return logStatus, `{"message":"gone"}`
			}
			h.Set("Location", blob.URL+"/logs")
			return 302, ""
		}
		return 404, `{"message":"Not Found"}`
	})
}

func TestStagesAreTheRunsJobsByTheTable(t *testing.T) {
	a, asked := stageServer(t, 0)
	// publish started at 11:07:15 and is still running.
	a.now = func() time.Time { return time.Date(2026, 11, 17, 11, 9, 0, 0, time.UTC) }
	stages, err := a.Stages(context.Background(), wfP, 30433650)
	if err != nil {
		t.Fatal(err)
	}
	if got := uris(*asked); got != repoPath+"/actions/runs/30433650/jobs?per_page=100\n"+repoPath+"/actions/runs/30433650/jobs?page=2&per_page=100" {
		t.Errorf("asked:\n%s", got)
	}
	want := []ci.Stage{
		{ID: "399444496", Name: "build", Status: "SUCCESS", Duration: 2 * time.Minute},
		{ID: "399444497", Name: "test (ubuntu-latest, 1.27)", Status: "FAILED", Duration: 4*time.Minute + 10*time.Second,
			Error: `step "Run tests" failed`, FailedStepID: "399444497:2"},
		{ID: "399444498", Name: "deploy", Status: "NOT_EXECUTED"},
		{ID: "399444499", Name: "integration", Status: "ABORTED", Duration: 30 * time.Second},
		{ID: "399444500", Name: "publish", Status: "IN_PROGRESS", Duration: time.Minute + 45*time.Second},
	}
	if len(stages) != len(want) {
		t.Fatalf("stages = %+v", stages)
	}
	for i, w := range want {
		if stages[i] != w {
			t.Errorf("stage %d = %+v, want %+v", i, stages[i], w)
		}
	}
}

func TestEveryJobConclusionMapsByTheTable(t *testing.T) {
	for _, c := range []struct {
		status string
		concl  *string
		want   string
		failed bool
	}{
		{"completed", strp("failure"), "FAILED", true},
		{"completed", strp("timed_out"), "FAILED", true},
		{"completed", strp("cancelled"), "ABORTED", false},
		{"completed", strp("success"), "SUCCESS", false},
		{"completed", strp("skipped"), "NOT_EXECUTED", false},
		{"queued", nil, "IN_PROGRESS", false},
		{"in_progress", nil, "IN_PROGRESS", false},
		// Not in the table: no status rather than a guess.
		{"completed", strp("action_required"), "", false},
	} {
		s := toStage(wireJob{ID: 1, Name: "j", Status: c.status, Conclusion: c.concl}, time.Time{})
		if s.Status != c.want || (s.FailedStepID != "") != c.failed {
			t.Errorf("%s/%v -> %+v, want %q failed=%v", c.status, c.concl, s, c.want, c.failed)
		}
	}
}

func TestAStageErrorQuotesAServerSuppliedStepName(t *testing.T) {
	body := `{"total_count":1,"jobs":[{"id":5,"run_id":9,"name":"j","status":"completed","conclusion":"failure",` +
		`"started_at":"2026-11-17T11:00:00Z","completed_at":"2026-11-17T11:01:00Z",` +
		`"steps":[{"name":"ok","conclusion":"success"},{"name":"a\u001b[2Jb","conclusion":"failure"}]}]}`
	a, _ := serve(t, func(http.Header, string, string) (int, string) { return 200, body })
	stages, err := a.Stages(context.Background(), wfP, 9)
	if err != nil || len(stages) != 1 {
		t.Fatalf("%+v %v", stages, err)
	}
	if want := `step "a\x1b[2Jb" failed`; stages[0].Error != want {
		t.Errorf("Error = %q, want %q", stages[0].Error, want)
	}
	if strings.ContainsRune(stages[0].Error, 0x1b) {
		t.Error("the raw escape reached the sentence")
	}
}

func TestStagesOfAMissingRunIsErrNoSuchBuild(t *testing.T) {
	a, _ := stageServer(t, 0)
	if _, err := a.Stages(context.Background(), wfP, 1); !errors.Is(err, ci.ErrNoSuchBuild) {
		t.Errorf("err = %v", err)
	}
}

func TestStepLogIsTheJobsLogFollowedThroughItsRedirect(t *testing.T) {
	a, asked := stageServer(t, 0)
	text, truncated, err := a.StepLog(context.Background(), wfP, 30433650, "399444497", 0)
	if err != nil || truncated {
		t.Fatalf("%q %v %v", text, truncated, err)
	}
	if text != strings.ReplaceAll(fixture(t, "job-log-test.txt"), "\r\n", "\n") {
		t.Errorf("the body was not the log:\n%s", text)
	}
	if got := uris(*asked); got != repoPath+"/actions/jobs/399444497\n"+repoPath+"/actions/jobs/399444497/logs" {
		t.Errorf("asked:\n%s", got)
	}

	// A tail keeps the last lines and says it cut.
	tl, cut, err := a.StepLog(context.Background(), wfP, 30433650, "399444497", 2)
	if err != nil || !cut || lineCount(tl) != 2 {
		t.Errorf("tail: %q %v %v", tl, cut, err)
	}
}

func TestStepLogOfAJobOfAnotherRunIsNeverRead(t *testing.T) {
	a, asked := stageServer(t, 0)
	_, _, err := a.StepLog(context.Background(), wfP, 30433650, "399444600", 40)
	if !errors.Is(err, ci.ErrNoSuchStep) {
		t.Fatalf("err = %v", err)
	}
	for _, r := range *asked {
		if strings.HasSuffix(r.uri, "/logs") {
			t.Errorf("the log of another run's job was requested: %s", r.uri)
		}
	}
	// A job that is not there, and an id that is not a job id.
	if _, _, err := a.StepLog(context.Background(), wfP, 30433650, "1", 40); !errors.Is(err, ci.ErrNoSuchStep) {
		t.Errorf("missing job: %v", err)
	}
	n := len(*asked)
	if _, _, err := a.StepLog(context.Background(), wfP, 30433650, "../x", 40); !errors.Is(err, ci.ErrNoSuchStep) || len(*asked) != n {
		t.Errorf("non-numeric id: %v, asked %d more", err, len(*asked)-n)
	}
}

func TestStepLogOfAKeptNoLongerSaysSo(t *testing.T) {
	for _, code := range []int{404, 410} {
		a, _ := stageServer(t, code)
		_, _, err := a.StepLog(context.Background(), wfP, 30433650, "399444497", 40)
		if err == nil || !strings.Contains(err.Error(), "no longer kept") || errors.Is(err, ci.ErrNoSuchStep) {
			t.Errorf("%d: %v", code, err)
		}
	}
}

// stepsOf is a job's steps as GitHub lists them: number, name, conclusion.
func stepsOf(spec ...string) []wireStep {
	var out []wireStep
	for i := 0; i+1 < len(spec); i += 2 {
		out = append(out, wireStep{Number: len(out) + 1, Name: spec[i], Conclusion: strp(spec[i+1])})
	}
	return out
}

// measuredSteps is job-log-steps.txt's job: three declared steps after Set up
// job, the last of them failed, then the post steps.
var measuredSteps = stepsOf(
	"Set up job", "success",
	"Run actions/checkout@v4", "success",
	"lint", "success",
	"no secret in the tree", "failure",
	"Post Run actions/checkout@v4", "success",
	"Complete job", "success",
)

func TestStepSectionIsTheStepsOwnPartOfTheJobLog(t *testing.T) {
	log := fixture(t, "job-log-steps.txt")
	got := stepSection(log, measuredSteps, 4)
	want := "2026-12-09T12:53:45.1000000Z ##[group]Run set -euo pipefail\n" +
		"2026-12-09T12:53:45.2000000Z set -euo pipefail\n" +
		"2026-12-09T12:53:45.3000000Z ./check.sh\n" +
		"2026-12-09T12:53:45.4000000Z ##[endgroup]\n" +
		"2026-12-09T12:53:47.1000000Z check: 2 hit(s)\n" +
		"2026-12-09T12:53:47.2000000Z ##[error]Process completed with exit code 1.\n"
	if got != want {
		t.Errorf("step 4:\n%s\nwant\n%s", got, want)
	}
	// A step in the middle ends where the next one's Run line opens.
	if got := stepSection(log, measuredSteps, 3); got != "2026-12-09T12:53:37.1000000Z ##[group]Run make lint\n"+
		"2026-12-09T12:53:37.2000000Z make lint\n2026-12-09T12:53:37.3000000Z ##[endgroup]\n2026-12-09T12:53:38.1000000Z lint: ok\n" {
		t.Errorf("step 3:\n%s", got)
	}
	// A skipped step prints no Run line, so it is not counted.
	skipped := stepsOf("Set up job", "success", "Run actions/checkout@v4", "success", "optional", "skipped",
		"lint", "success", "no secret in the tree", "failure", "Complete job", "success")
	if got := stepSection(log, skipped, 5); got != want {
		t.Errorf("with a skipped step before it:\n%s", got)
	}
}

// A job with no post steps goes straight from its last step to Complete job,
// whose first line is "Cleaning up orphan processes" (measured): it is not the
// step's.
func TestStepSectionEndsWhereCompleteJobOpens(t *testing.T) {
	log := "2026-12-10T08:45:01.1000000Z Current runner version: '2.330.0'\n" +
		"2026-12-10T08:45:01.3000000Z ##[group]Run echo \"failing as asked\"\n" +
		"2026-12-10T08:45:01.3100000Z failing as asked\n" +
		"2026-12-10T08:45:01.3200000Z ##[error]Process completed with exit code 1.\n" +
		"2026-12-10T08:45:01.3300000Z Cleaning up orphan processes\n"
	steps := stepsOf("Set up job", "success", "fail when asked", "failure", "Complete job", "success")
	got := stepSection(log, steps, 2)
	if strings.Contains(got, "Cleaning up orphan processes") || !strings.HasSuffix(got, "exit code 1.\n") {
		t.Errorf("step 2:\n%s", got)
	}
}

func TestStepSectionThatCannotPairStopsAtTheLastError(t *testing.T) {
	log := fixture(t, "job-log-steps.txt")
	// One declared step fewer than Run lines, as a composite action's inner
	// steps make it: no pairing is guessed, and the cleanup is cut off.
	composite := stepsOf("Set up job", "success", "checkout", "success", "no secret in the tree", "failure", "Complete job", "success")
	got := stepSection(log, composite, 3)
	if !strings.HasSuffix(got, "##[error]Process completed with exit code 1.\n") || strings.Contains(got, "Post job cleanup.") ||
		!strings.HasPrefix(got, "2026-12-09T12:53:34.1000000Z Current runner version") {
		t.Errorf("unpaired:\n%s", got)
	}
	// With no error line either, the whole log is kept.
	clean := strings.ReplaceAll(log, "##[error]", "")
	if got := stepSection(clean, composite, 3); got != clean {
		t.Errorf("no error line:\n%s", got)
	}
}

func TestStepLogCutsAStepOutOfItsJob(t *testing.T) {
	a, asked := stageServer(t, 0)
	text, cut, err := a.StepLog(context.Background(), wfP, 30433650, "399444497:2", 0)
	if err != nil || cut || !strings.HasPrefix(text, "2026-11-17T11:02:25.0000000Z ##[group]Run go test ./...") ||
		!strings.HasSuffix(text, "##[error]Process completed with exit code 1.\n") {
		t.Errorf("step 2: %v %v\n%s", err, cut, text)
	}
	if got := uris(*asked); !strings.HasPrefix(got, repoPath+"/actions/jobs/399444497\n"+repoPath+"/actions/jobs/399444497/logs") {
		t.Errorf("asked:\n%s", got)
	}
	// A step the job does not have is refused before its log is asked for.
	*asked = nil
	for _, id := range []string{"399444497:9", "399444497:x", "399444497:0", "x:2"} {
		if _, _, err := a.StepLog(context.Background(), wfP, 30433650, id, 0); !errors.Is(err, ci.ErrNoSuchStep) {
			t.Errorf("%s: %v", id, err)
		}
	}
	for _, r := range *asked {
		if strings.HasSuffix(r.uri, "/logs") {
			t.Errorf("asked for a log: %s", r.uri)
		}
	}
}

func TestStepLogLeavesOutTheRestOfTheJob(t *testing.T) {
	blob := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte(fixture(t, "job-log-steps.txt")))
	}))
	t.Cleanup(blob.Close)
	job, err := json.Marshal(wireJob{ID: 77, RunID: 30433650, Name: "guards", Status: "completed", Conclusion: strp("failure"), Steps: measuredSteps})
	if err != nil {
		t.Fatal(err)
	}
	a, _ := serve(t, func(h http.Header, p, _ string) (int, string) {
		switch p {
		case repoPath + "/actions/jobs/77":
			return 200, string(job)
		case repoPath + "/actions/jobs/77/logs":
			h.Set("Location", blob.URL+"/logs")
			return 302, ""
		}
		return 404, `{"message":"Not Found"}`
	})
	text, _, err := a.StepLog(context.Background(), wfP, 30433650, "77:4", 40)
	if err != nil || !strings.HasPrefix(text, "2026-12-09T12:53:45.1000000Z ##[group]Run set -euo pipefail") ||
		!strings.HasSuffix(text, "##[error]Process completed with exit code 1.\n") {
		t.Errorf("%v\n%s", err, text)
	}
	// The job alone is still its whole log.
	if text, _, err := a.StepLog(context.Background(), wfP, 30433650, "77", 0); err != nil || text != fixture(t, "job-log-steps.txt") {
		t.Errorf("job: %v\n%s", err, text)
	}
}
