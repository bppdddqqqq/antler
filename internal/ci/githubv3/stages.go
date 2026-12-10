package githubv3

// GitHub stores no test results this role can read, so the adapter has no
// ci.TestReader: `ci build` shows no failing-tests section, which is how the
// command treats a server without the capability.

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/bppdddqqqq/antler/internal/ci"
)

// toStage maps a job (spec D4) into the stage-view vocabulary the command
// reads. A conclusion outside the table is no status rather than a guess. The
// Error is built with %q because a step name is server text. A job still
// running is timed from its start to now, as ci abort times a run.
//
// FailedStepID is set only for a failed job: <job id>:<step number> when a
// step failed, which StepLog cuts out of the job's log, else the job's id. A
// job is the smallest unit GitHub keeps a log for, so naming only the job
// printed its whole log as the failing step's, and the error was pushed out
// of the tail by the post-job cleanup after it (measured).
func toStage(j wireJob, now time.Time) ci.Stage {
	id := strconv.FormatInt(j.ID, 10)
	s := ci.Stage{ID: id, Name: j.Name}
	if j.Status != "completed" {
		s.Status = "IN_PROGRESS"
		if start := rfc3339(j.StartedAt); !start.IsZero() && now.After(start) {
			s.Duration = now.Sub(start)
		}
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
				if st.Number > 0 {
					s.FailedStepID = id + ":" + strconv.Itoa(st.Number)
				}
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
		stages = append(stages, toStage(j, a.now()))
	}
	return stages, nil
}

// StepLog is the log tail of one job, <job id>, or of one step of it,
// <job id>:<step number>. The job is read first and refused unless it belongs
// to run number: a job id is unique per repository, and another run's log
// must not print as this build's. A refused job's log is never requested.
func (a *Adapter) StepLog(ctx context.Context, p ci.JobPath, number int, stepID string, tailLines int) (string, bool, error) {
	if err := needWorkflow(p); err != nil {
		return "", false, err
	}
	jobPart, stepPart, hasStep := strings.Cut(stepID, ":")
	id, err := strconv.ParseUint(jobPart, 10, 63)
	if err != nil {
		return "", false, fmt.Errorf("%w: %q is not a GitHub job id, or <job id>:<step number>", ci.ErrNoSuchStep, stepID)
	}
	step := 0
	if hasStep {
		if step, err = strconv.Atoi(stepPart); err != nil || step <= 0 {
			return "", false, fmt.Errorf("%w: %q is not a GitHub job id, or <job id>:<step number>", ci.ErrNoSuchStep, stepID)
		}
	}
	var j wireJob
	if _, err := a.get(ctx, repoURL(p)+"/actions/jobs/"+strconv.FormatUint(id, 10), nil, &j); err != nil {
		return "", false, missing(err, ci.ErrNoSuchStep, "job "+stepID+" of "+shown(p[:2]))
	}
	if j.RunID != int64(number) {
		return "", false, fmt.Errorf("%w: job %s is a job of run %d, not of run %d", ci.ErrNoSuchStep, stepID, j.RunID, number)
	}
	if hasStep && !hasStepNumber(j, step) {
		return "", false, fmt.Errorf("%w: job %s has no step %d", ci.ErrNoSuchStep, jobPart, step)
	}
	text, capped, err := a.jobLog(ctx, p, j)
	if err != nil {
		return "", false, err
	}
	if hasStep {
		text = stepSection(text, j.Steps, step)
	}
	text, cut := tail(text, tailLines)
	return text, cut || capped, nil
}

func hasStepNumber(j wireJob, n int) bool {
	for _, st := range j.Steps {
		if st.Number == n {
			return true
		}
	}
	return false
}

// logMessage is a job log line without the timestamp GitHub opens each with.
func logMessage(line string) string {
	ts, msg, ok := strings.Cut(line, " ")
	if ok && len(ts) >= 20 && ts[4] == '-' && strings.Contains(ts, "T") && strings.HasSuffix(ts, "Z") {
		return msg
	}
	return line
}

// stepSection cuts step n's part out of a job's log.
//
// A job log marks no step by name. What it has (measured) is one
// "##[group]Run <action or first command>" line opening each step the
// workflow declares, in order, between "Set up job" -- the log's opening,
// with no such line -- and "Post job cleanup.", which opens the post steps,
// or, in a job with none, "Cleaning up orphan processes", which opens
// Complete job.
// So when the "Run" lines and the steps that ran between those two pair up
// one to one, step n's part runs from its line to the next. When they do not
// -- a composite action prints a "Run" line per inner step, and a step named
// with "Post " is ambiguous -- no pairing is guessed: the log is cut after
// its last "##[error]" line instead, which is where the failure is, so that
// at least the cleanup after it cannot push it out of the tail. Without an
// error line the whole log is kept.
func stepSection(text string, steps []wireStep, n int) string {
	lines := strings.SplitAfter(text, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	end := len(lines)
	var heads []int
	for i, l := range lines {
		msg := strings.TrimRight(logMessage(l), "\n")
		if msg == "Post job cleanup." || msg == "Cleaning up orphan processes" {
			end = i
			break
		}
		if strings.HasPrefix(msg, "##[group]Run ") {
			heads = append(heads, i)
		}
	}
	var declared []int
	for i, st := range steps {
		ran := st.Conclusion != nil && *st.Conclusion != "skipped"
		if i == 0 || !ran || st.Name == "Complete job" || strings.HasPrefix(st.Name, "Post ") {
			continue
		}
		declared = append(declared, st.Number)
	}
	if len(heads) == len(declared) {
		for k, num := range declared {
			if num != n {
				continue
			}
			stop := end
			if k+1 < len(heads) {
				stop = heads[k+1]
			}
			return strings.Join(lines[heads[k]:stop], "")
		}
	}
	for i := end - 1; i >= 0; i-- {
		if strings.Contains(lines[i], "##[error]") {
			return strings.Join(lines[:i+1], "")
		}
	}
	return text
}

var _ ci.StageReader = (*Adapter)(nil)
