package githubv3

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

// checkPage is GitHub's largest page for both endpoints CommitChecks reads,
// and checkPages how many of each it reads before refusing (see
// forge.CommitChecksReader): a thousand of either is far past any commit a
// person reads the checks of.
const (
	checkPage  = 100
	checkPages = 10
)

type wireStatus struct {
	Context     string `json:"context"`
	State       string `json:"state"`
	Description string `json:"description"`
	TargetURL   string `json:"target_url"`
	UpdatedAt   string `json:"updated_at"`
}

type wireCheckRun struct {
	ID          int64   `json:"id"`
	Name        string  `json:"name"`
	Status      string  `json:"status"`
	Conclusion  *string `json:"conclusion"`
	HTMLURL     string  `json:"html_url"`
	DetailsURL  string  `json:"details_url"`
	StartedAt   string  `json:"started_at"`
	CompletedAt string  `json:"completed_at"`
	Output      struct {
		Title *string `json:"title"`
	} `json:"output"`
}

var _ forge.CommitChecksReader = (*Adapter)(nil)

// CommitChecks reads GitHub's two kinds of report on a commit and returns
// both: the combined commit statuses (GET commits/{sha}/status, the latest
// status per context -- what an external CI server such as Jenkins posts)
// and the check runs (GET commits/{sha}/check-runs, whose default filter is
// the latest run per name -- what GitHub Actions reports through). Either
// alone misses a whole class of CI, which is why it is two requests and not
// one. Statuses come first, then check runs, each in the server's order.
//
// "Latest per name" is per check SUITE: measured on this repository's own
// pull requests (2026-11-13), a workflow triggered by both push and
// pull_request runs twice on the head commit, and every job came back twice
// under one name, doubling the summary's count. So a name seen again keeps
// only its newest run (the higher id), in the place the name first appeared
// -- the reading a later report replacing an earlier one gives on every
// other host.
//
// It deliberately leaves lastRaw alone: there are two payloads, and neither
// is "the" server answer --json-raw could stand for.
func (a *Adapter) CommitChecks(ctx context.Context, repo forge.RepoRef, commit string) ([]forge.Check, error) {
	base, err := a.base(repo)
	if err != nil {
		return nil, err
	}
	prefix := base + "/commits/" + url.PathEscape(commit)
	out := []forge.Check{}
	for page := 1; ; page++ {
		if page > checkPages {
			return nil, &forge.TooManyChecksError{Limit: checkPage * checkPages}
		}
		var w struct {
			Statuses []wireStatus `json:"statuses"`
		}
		_, hdr, err := a.c.JSONRaw(ctx, prefix+"/status", checkQuery(page), &w)
		if err != nil {
			return nil, err
		}
		for _, s := range w.Statuses {
			out = append(out, forge.Check{
				Key: s.Context, Name: s.Context, Kind: "status",
				State: statusState(s.State), RawState: s.State,
				URL: s.TargetURL, Description: s.Description,
				Updated: rfc3339(s.UpdatedAt),
			})
		}
		if !hasNext(hdr.Get("Link")) {
			break
		}
	}
	runAt := map[string]int{}   // name -> index in out
	runID := map[string]int64{} // name -> id of the run kept
	for page := 1; ; page++ {
		if page > checkPages {
			return nil, &forge.TooManyChecksError{Limit: checkPage * checkPages}
		}
		var w struct {
			CheckRuns []wireCheckRun `json:"check_runs"`
		}
		_, hdr, err := a.c.JSONRaw(ctx, prefix+"/check-runs", checkQuery(page), &w)
		if err != nil {
			return nil, err
		}
		for _, r := range w.CheckRuns {
			c := checkRun(r)
			if i, seen := runAt[c.Key]; seen {
				if r.ID > runID[c.Key] {
					out[i], runID[c.Key] = c, r.ID
				}
				continue
			}
			runAt[c.Key], runID[c.Key] = len(out), r.ID
			out = append(out, c)
		}
		if !hasNext(hdr.Get("Link")) {
			break
		}
	}
	return out, nil
}

func checkQuery(page int) url.Values {
	v := url.Values{"per_page": {strconv.Itoa(checkPage)}}
	if page > 1 {
		v.Set("page", strconv.Itoa(page))
	}
	return v
}

func hasNext(link string) bool { return strings.Contains(link, `rel="next"`) }

func checkRun(r wireCheckRun) forge.Check {
	c := forge.Check{Key: r.Name, Name: r.Name, Kind: "check-run", URL: r.HTMLURL}
	if c.URL == "" {
		c.URL = r.DetailsURL
	}
	if r.Output.Title != nil {
		c.Description = *r.Output.Title
	}
	conclusion := ""
	if r.Conclusion != nil {
		conclusion = *r.Conclusion
	}
	c.State, c.RawState = checkRunState(r.Status, conclusion)
	c.Updated = rfc3339(r.CompletedAt)
	if c.Updated.IsZero() {
		c.Updated = rfc3339(r.StartedAt)
	}
	return c
}

// statusState normalises a commit status. GitHub has four: error and failure
// both mean the CI server reported a failure. pending is everything before a
// verdict, and a status cannot say whether that is queued or running, so it
// stays pending rather than guessing which.
func statusState(s string) string {
	switch s {
	case "success":
		return forge.CheckSuccess
	case "failure", "error":
		return forge.CheckFailure
	case "pending":
		return forge.CheckPending
	}
	return forge.CheckUnknown
}

// checkRunState normalises a check run, which carries a status (where it is
// in its life) and, only once completed, a conclusion (its verdict). A run
// that is not completed has no verdict whatever its conclusion field says, so
// status decides first -- that is what keeps a run in progress from reading
// as passed. The raw state is the conclusion once completed, the status
// before.
//
// neutral is a completed run that chose not to pass or fail; GitHub's branch
// protection lets it through, but it is not a pass, so it reads as skipped.
// action_required is a run waiting on a person, which blocks a merge: it
// reads as failure. stale is a run GitHub gave up waiting for, with no
// verdict: unknown.
func checkRunState(status, conclusion string) (state, raw string) {
	switch status {
	case "completed":
	case "in_progress":
		return forge.CheckRunning, status
	case "queued", "requested", "waiting", "pending":
		return forge.CheckPending, status
	default:
		return forge.CheckUnknown, status
	}
	switch conclusion {
	case "success":
		return forge.CheckSuccess, conclusion
	case "failure", "timed_out", "startup_failure", "action_required":
		return forge.CheckFailure, conclusion
	case "cancelled":
		return forge.CheckCancelled, conclusion
	case "skipped", "neutral":
		return forge.CheckSkipped, conclusion
	case "":
		return forge.CheckUnknown, status
	}
	return forge.CheckUnknown, conclusion
}

func rfc3339(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}
	}
	return t
}
