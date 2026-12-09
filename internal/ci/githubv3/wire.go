package githubv3

import (
	"strconv"
	"strings"
	"time"

	"github.com/bppdddqqqq/antler/internal/ci"
)

// The wire structs carry only what the mapping reads. Their shape is GitHub's
// documented REST v3 one, not yet measured (tests/fixtures/github-actions).

type wireRepo struct {
	HTMLURL string `json:"html_url"`
}

type wireWorkflow struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Path    string `json:"path"`
	State   string `json:"state"`
	HTMLURL string `json:"html_url"`
}

type wireWorkflows struct {
	Workflows []wireWorkflow `json:"workflows"`
}

type wireRun struct {
	ID              int64   `json:"id"`
	Path            string  `json:"path"`
	WorkflowID      int64   `json:"workflow_id"`
	Event           string  `json:"event"`
	Status          string  `json:"status"`
	Conclusion      *string `json:"conclusion"`
	HeadBranch      string  `json:"head_branch"`
	HeadSHA         string  `json:"head_sha"`
	HTMLURL         string  `json:"html_url"`
	CreatedAt       string  `json:"created_at"`
	UpdatedAt       string  `json:"updated_at"`
	RunStartedAt    string  `json:"run_started_at"`
	TriggeringActor *struct {
		Login string `json:"login"`
	} `json:"triggering_actor"`
	HeadRepository *struct {
		FullName string `json:"full_name"`
	} `json:"head_repository"`
	PullRequests []struct {
		Number int64 `json:"number"`
	} `json:"pull_requests"`
}

type wireRuns struct {
	WorkflowRuns []wireRun `json:"workflow_runs"`
}

// wireJob is one job of a run: what a log is kept for, and a stage.
type wireJob struct {
	ID          int64      `json:"id"`
	RunID       int64      `json:"run_id"`
	Name        string     `json:"name"`
	Status      string     `json:"status"`
	Conclusion  *string    `json:"conclusion"`
	StartedAt   string     `json:"started_at"`
	CompletedAt string     `json:"completed_at"`
	Steps       []wireStep `json:"steps"`
}

// wireStep is one step of a job. Its timestamps are whole seconds and a
// step's end is the next one's start, so they cannot cut a log apart; its
// number is how StepLog names it.
type wireStep struct {
	Number     int     `json:"number"`
	Name       string  `json:"name"`
	Conclusion *string `json:"conclusion"`
}

type wireJobs struct {
	Jobs []wireJob `json:"jobs"`
}

// workflowSegment is a workflow's segment in a job path: its file name, which
// is what a person types and what GitHub's workflow endpoints accept, or its
// numeric id when it is not a file under .github/workflows/ -- a dynamic
// workflow such as Dependabot's has no file name to type.
func workflowSegment(w wireWorkflow) string {
	if name, ok := fileName(w); ok {
		return name
	}
	return strconv.FormatInt(w.ID, 10)
}

// fileName is the workflow's file name under .github/workflows/, and whether
// it has one.
func fileName(w wireWorkflow) (string, bool) {
	name, ok := strings.CutPrefix(w.Path, ".github/workflows/")
	return name, ok && name != "" && !strings.Contains(name, "/")
}

// isDynamic is whether w is one of GitHub's own workflows -- Dependabot's,
// Pages', CodeQL's default setup -- which GitHub lists with a path such as
// dynamic/dependabot/update-graph (measured): no file in the repository,
// nothing to read its inputs from, and no workflow_dispatch to run it by.
func isDynamic(w wireWorkflow) bool {
	_, ok := fileName(w)
	return !ok
}

// stateOf maps a workflow's state: only active builds; disabled_manually,
// disabled_inactivity, disabled_fork and anything new are disabled.
func stateOf(state string) ci.JobState {
	if state == "active" {
		return ci.StateEnabled
	}
	return ci.StateDisabled
}

// toWorkflowJob is a workflow (or its view on one branch) as a ci.Job. Last
// is left to Jobs, which fills it for a listing; one job walked to is read
// with ci build. A dynamic workflow is never buildable: nobody can run it.
func toWorkflowJob(p ci.JobPath, kind string, w wireWorkflow) ci.Job {
	return ci.Job{Path: p, Kind: kind, State: stateOf(w.State), Buildable: w.State == "active" && !isDynamic(w), URL: w.HTMLURL}
}

func rfc3339(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}
	}
	return t
}

// resultOf maps a completed run's conclusion into the closed vocabulary
// ci.Build documents, which ciStatus, the judge and the TUI read. Anything
// not in the table -- action_required, or a value GitHub adds later -- is no
// result rather than a guess.
func resultOf(conclusion *string) string {
	if conclusion == nil {
		return ""
	}
	switch *conclusion {
	case "success":
		return "success"
	case "failure", "timed_out", "startup_failure":
		return "failure"
	case "cancelled":
		return "aborted"
	case "skipped", "neutral", "stale":
		return "not_built"
	}
	return ""
}

func isPullRequestEvent(event string) bool {
	return event == "pull_request" || event == "pull_request_target"
}

// toBuild maps a run (spec D4). Job is always the workflow, never a branch
// view: the judge groups a head commit's builds by it. A run that is not
// completed is running and has no result, whatever its conclusion field
// holds. The run object carries no duration, so a completed run's is
// derived, as GitHub's own run page shows it: from its start to its last
// update.
func toBuild(workflow ci.JobPath, r wireRun) ci.Build {
	b := ci.Build{
		Job:     append(ci.JobPath(nil), workflow...),
		Number:  int(r.ID),
		Running: r.Status != "completed",
		Started: rfc3339(r.RunStartedAt),
		Cause:   r.Event,
		Commit:  r.HeadSHA,
		Branch:  r.HeadBranch,
		URL:     r.HTMLURL,
	}
	if b.Started.IsZero() {
		b.Started = rfc3339(r.CreatedAt)
	}
	if !b.Running {
		b.Result = resultOf(r.Conclusion)
		if end := rfc3339(r.UpdatedAt); !b.Started.IsZero() && end.After(b.Started) {
			b.Duration = end.Sub(b.Started)
		}
	}
	if r.TriggeringActor != nil && r.TriggeringActor.Login != "" {
		b.Cause += " by " + r.TriggeringActor.Login
	}
	if isPullRequestEvent(r.Event) && len(r.PullRequests) > 0 {
		b.PR = strconv.FormatInt(r.PullRequests[0].Number, 10)
	}
	return b
}
