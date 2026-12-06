package githubv3

// GitHub stores no test results this role can read, so the adapter has no
// ci.TestReader: `ci build` shows no failing-tests section, which is how the
// command treats a server without the capability.

import (
	"context"
	"fmt"
	"strconv"

	"github.com/bppdddqqqq/antler/internal/ci"
)

// toStage maps a job (spec D4) into the stage-view vocabulary the command
// reads. A conclusion outside the table is no status rather than a guess. The
// Error is built with %q because a step name is server text; FailedStepID is
// the job's own id, and only for a failed job, because a job is the smallest
// unit GitHub keeps a log for.
func toStage(j wireJob) ci.Stage {
	id := strconv.FormatInt(j.ID, 10)
	s := ci.Stage{ID: id, Name: j.Name}
	if j.Status != "completed" {
		s.Status = "IN_PROGRESS"
		return s
	}
	if start, end := rfc3339(j.StartedAt), rfc3339(j.CompletedAt); !start.IsZero() && end.After(start) {
		s.Duration = end.Sub(start)
	}
	if j.Conclusion == nil {
		return s
	}
	switch *j.Conclusion {
	case "failure", "timed_out":
		s.Status = "FAILED"
		s.FailedStepID = id
		for _, st := range j.Steps {
			if st.Conclusion != nil && *st.Conclusion == "failure" {
				s.Error = fmt.Sprintf("step %q failed", st.Name)
				break
			}
		}
	case "cancelled":
		s.Status = "ABORTED"
	case "success":
		s.Status = "SUCCESS"
	case "skipped":
		s.Status = "NOT_EXECUTED"
	}
	return s
}

// Stages is a run's jobs, in GitHub's order, as stages.
func (a *Adapter) Stages(ctx context.Context, p ci.JobPath, number int) ([]ci.Stage, error) {
	if err := needWorkflow(p); err != nil {
		return nil, err
	}
	jobs, err := a.runJobs(ctx, p, number)
	if err != nil {
		return nil, err
	}
	stages := make([]ci.Stage, 0, len(jobs))
	for _, j := range jobs {
		stages = append(stages, toStage(j))
	}
	return stages, nil
}

// StepLog is one job's log tail. The job is read first and refused unless it
// belongs to run number: a job id is unique per repository, and another run's
// log must not print as this build's. A refused job's log is never requested.
func (a *Adapter) StepLog(ctx context.Context, p ci.JobPath, number int, stepID string, tailLines int) (string, bool, error) {
	if err := needWorkflow(p); err != nil {
		return "", false, err
	}
	id, err := strconv.ParseUint(stepID, 10, 63)
	if err != nil {
		return "", false, fmt.Errorf("%w: %q is not a GitHub job id", ci.ErrNoSuchStep, stepID)
	}
	var j wireJob
	if _, err := a.get(ctx, repoURL(p)+"/actions/jobs/"+strconv.FormatUint(id, 10), nil, &j); err != nil {
		return "", false, missing(err, ci.ErrNoSuchStep, "job "+stepID+" of "+shown(p[:2]))
	}
	if j.RunID != int64(number) {
		return "", false, fmt.Errorf("%w: job %s is a job of run %d, not of run %d", ci.ErrNoSuchStep, stepID, j.RunID, number)
	}
	text, capped, err := a.jobLog(ctx, p, j)
	if err != nil {
		return "", false, err
	}
	text, cut := tail(text, tailLines)
	return text, cut || capped, nil
}

var _ ci.StageReader = (*Adapter)(nil)
