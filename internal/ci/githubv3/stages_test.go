package githubv3

import (
	"context"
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
			Error: `step "Run tests" failed`, FailedStepID: "399444497"},
		{ID: "399444498", Name: "deploy", Status: "NOT_EXECUTED"},
		{ID: "399444499", Name: "integration", Status: "ABORTED", Duration: 30 * time.Second},
		{ID: "399444500", Name: "publish", Status: "IN_PROGRESS"},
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
		s := toStage(wireJob{ID: 1, Name: "j", Status: c.status, Conclusion: c.concl})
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
