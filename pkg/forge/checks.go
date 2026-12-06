package forge

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// The normalised states of a commit check. Each host has its own vocabulary
// -- Bitbucket's INPROGRESS, GitLab's running and manual, GitHub's split of a
// check run into status and conclusion -- and a reader of three hosts needs
// one. The words are chosen so that only CheckSuccess reads as passed: a check
// that has not finished is never success, whatever the host calls it, because
// a running check read as passed is the failure this vocabulary exists to
// prevent.
const (
	CheckSuccess   = "success"
	CheckFailure   = "failure"
	CheckRunning   = "running"
	CheckPending   = "pending"
	CheckCancelled = "cancelled"
	CheckSkipped   = "skipped"
	// CheckUnknown is a state the adapter does not recognise. It is not
	// folded into any other word, so a host that adds a state is visible
	// rather than silently read as one of ours.
	CheckUnknown = "unknown"
)

// CheckStates is every normalised state, in the order a summary lists them.
var CheckStates = []string{CheckSuccess, CheckFailure, CheckRunning, CheckPending, CheckCancelled, CheckSkipped, CheckUnknown}

// Check is one status a CI server reported against a commit: a Bitbucket
// build status, a GitLab commit status (which is also how GitLab reports its
// own pipeline's jobs), or a GitHub commit status or check run.
//
// Field declaration order is the --json key order.
type Check struct {
	// Key is what the host keys the report on -- Bitbucket's build key, a
	// GitLab status's name, a GitHub status's context or check run's name.
	// A later report under the same key replaces the earlier one on every
	// host, so this is what tells two reports apart.
	Key string `json:"key"`
	// Name is what a person reads; it falls back to Key where the host has
	// no separate display name.
	Name string `json:"name"`
	// Kind says which of a host's two report types this came from where it
	// has two: GitHub's "status" and "check-run", which share no namespace,
	// so a status context and a check run may carry the same Key. Empty on a
	// host with one.
	Kind string `json:"kind,omitempty"`
	// State is one of CheckStates.
	State string `json:"state"`
	// RawState is the host's own word, kept beside State because the
	// normalisation folds several into one -- GitHub's timed_out and
	// startup_failure both read as failure -- and a reader deciding what to
	// do about a failure may need the difference. On a GitHub check run it
	// is the conclusion once completed and the status before.
	RawState    string `json:"rawState"`
	URL         string `json:"url,omitempty"`
	Description string `json:"description,omitempty"`
	// Updated is when the host last changed this report, or the zero time
	// (omitted) when it did not say.
	Updated time.Time `json:"updated,omitzero"`
	// Commit is the commit this was reported on, set only when that is not
	// the commit that was asked about: a GitLab merge request's pipeline can
	// run on a merge commit GitLab made for it rather than on its head (see
	// PRChecksReader). Empty means the commit asked about.
	Commit string `json:"commit,omitempty"`
}

// PRChecksReader reads the checks a pull request's head is judged by, on a
// host where that is not simply what was reported on its head commit.
//
// GitLab is that host, measured on gitlab.com 2026-11-13: a merged-results
// pipeline runs on refs/merge-requests/{iid}/merge, a commit GitLab makes
// that is not the head, and a fork's merge request runs its pipeline in the
// fork -- both left the head commit's own statuses in the target project
// EMPTY while a pipeline was running, which read as "none reported". The
// merge request names its head pipeline, project and commit both, and this
// is the interface that lets an adapter use it. A caller asks for it first
// and falls back to CommitChecksReader on the head commit.
type PRChecksReader interface {
	PRChecks(ctx context.Context, repo RepoRef, pr *PullRequest) ([]Check, error)
}

// CommitChecksReader reads the checks reported against one commit.
//
// Optional, and asked for by type assertion, for ActivityReader's reason: a
// host added later without it is refused by name rather than answering with
// an empty list -- because an empty list here MEANS something ("no CI server
// reported anything on this commit"), and must not be what "this host cannot
// say" looks like. For the same reason an implementation returns a non-nil
// empty slice when the server reported nothing, and an error, never an empty
// slice, when it could not be read.
//
// It reads every page the server has, within a bound: a summary computed
// over part of a commit's checks is a wrong answer with no error, so a commit
// with more than an adapter's bound is an error rather than a partial list.
type CommitChecksReader interface {
	CommitChecks(ctx context.Context, repo RepoRef, commit string) ([]Check, error)
}

// TooManyChecksError is the bound above, reached.
type TooManyChecksError struct{ Limit int }

func (e *TooManyChecksError) Error() string {
	return fmt.Sprintf("the commit has more than %d reported checks; antler reads no further rather than summarise part of them", e.Limit)
}

// CheckCounts counts checks by normalised state. A state outside CheckStates
// -- which no adapter produces -- counts as unknown, so the counts always add
// up to the number of checks.
func CheckCounts(checks []Check) map[string]int {
	out := map[string]int{}
	for _, c := range checks {
		s := c.State
		if !isCheckState(s) {
			s = CheckUnknown
		}
		out[s]++
	}
	return out
}

func isCheckState(s string) bool {
	for _, k := range CheckStates {
		if s == k {
			return true
		}
	}
	return false
}

// checkSummaryWords is how a summary names each state's count.
var checkSummaryWords = map[string]string{
	CheckSuccess:   "passed",
	CheckFailure:   "failed",
	CheckRunning:   "running",
	CheckPending:   "pending",
	CheckCancelled: "cancelled",
	CheckSkipped:   "skipped",
	CheckUnknown:   "unknown",
}

// CheckSummary is "3 passed, 1 failed, 1 running": every non-zero count, in
// CheckStates order, and "none reported" for an empty list -- which is an
// answer from the server, not a failure to get one.
func CheckSummary(checks []Check) string {
	if len(checks) == 0 {
		return "none reported"
	}
	counts := CheckCounts(checks)
	var parts []string
	for _, s := range CheckStates {
		if n := counts[s]; n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, checkSummaryWords[s]))
		}
	}
	return strings.Join(parts, ", ")
}
