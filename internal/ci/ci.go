// Package ci is the continuous-integration abstraction: one read interface,
// with a per-kind implementation, the arrangement pkg/wiki and
// pkg/forge already have.
//
// What joins a code-host repository to its builds -- which job builds its
// pull requests, which its branches -- is the server's own arrangement, and
// lives behind the optional RepoBuilds capability rather than in the CLI: a
// command asks for "the builds of pull request 12 of repo R" and the adapter
// decides where they are.
//
// It writes exactly three things, and through a separate interface: Writer
// re-queues a build with the parameters it ran with, starts a job with
// parameters resolved and shown in full before anything is sent, and stops a
// build that is running. A Writer is built with a Sender, which is the CLI's
// write gate; a CI is built without one, so nothing on the read path can
// reach a request that is not a GET. Replay, enabling or disabling a job and
// deleting a build are not offered, and a Writer has no method that could be
// mistaken for one.
package ci

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// JobPath is a job's address as decoded segments, never as a URL path: the
// adapter encodes each segment exactly once, which is what keeps a branch such
// as "feature/KEY-123-x" from being encoded twice on the wire.
type JobPath []string

// JobState is whether a job will build.
type JobState string

const (
	StateEnabled  JobState = "enabled"
	StateDisabled JobState = "disabled"
	// StateOrphaned is a branch job whose branch no longer exists in source
	// control. Jenkins keeps it around, so it is neither enabled nor disabled.
	StateOrphaned JobState = "orphaned"
)

// Job is a node in the job tree: a folder, a multibranch project, a pipeline.
type Job struct {
	Path      JobPath  `json:"path"`
	Kind      string   `json:"kind"` // pipeline|multibranch|folder|freestyle|other
	State     JobState `json:"state"`
	Buildable bool     `json:"buildable"`
	Last      *Build   `json:"last,omitempty"`
	URL       string   `json:"url,omitempty"`
}

// Build is one run of a job. Result and Running are separate fields because a
// build in progress has no result yet, and showing its previous colour as one
// reads a running build as a success.
type Build struct {
	Job      JobPath       `json:"job"`
	Number   int           `json:"number"`
	Result   string        `json:"result"` // success|failure|unstable|aborted|not_built|""
	Running  bool          `json:"running"`
	Started  time.Time     `json:"started,omitzero"`
	Duration time.Duration `json:"-"` // written as durationMs by MarshalJSON
	Cause    string        `json:"cause,omitempty"`
	Commit   string        `json:"commit,omitempty"`
	Branch   string        `json:"branch,omitempty"`
	PR       string        `json:"pr,omitempty"`
	URL      string        `json:"url,omitempty"`
}

// MarshalJSON writes Duration as whole milliseconds. A time.Duration encodes
// as nanoseconds, which no reader of this output would guess.
func (b Build) MarshalJSON() ([]byte, error) {
	type plain Build
	return json.Marshal(struct {
		plain
		DurationMs int64 `json:"durationMs"`
	}{plain(b), b.Duration.Milliseconds()})
}

// Stage is one stage of a pipeline run, from the stage view.
type Stage struct {
	ID           string        `json:"id"`
	Name         string        `json:"name"`
	Status       string        `json:"status"`
	Duration     time.Duration `json:"-"` // written as durationMs by MarshalJSON
	Error        string        `json:"error,omitempty"`
	FailedStepID string        `json:"failedStepId,omitempty"`
}

// MarshalJSON writes Duration as whole milliseconds, as Build does.
func (s Stage) MarshalJSON() ([]byte, error) {
	type plain Stage
	return json.Marshal(struct {
		plain
		DurationMs int64 `json:"durationMs"`
	}{plain(s), s.Duration.Milliseconds()})
}

// TestFailure is one failing test case from a JUnit report.
type TestFailure struct {
	Class   string `json:"class"`
	Name    string `json:"name"`
	Message string `json:"message,omitempty"`
}

// LogCap is the most of one log a read keeps: a full console, or one job's or
// step's log. A log longer than that is cut there, and the read reports it
// truncated rather than ending as if the log ended there.
const LogCap = 64 << 20

// CI is what every continuous-integration server can be asked.
type CI interface {
	// Jobs lists the direct children of under; an empty path is the root.
	Jobs(ctx context.Context, under JobPath) ([]Job, error)
	Job(ctx context.Context, p JobPath) (*Job, error)
	// Builds is newest first.
	Builds(ctx context.Context, p JobPath, limit int) ([]Build, error)
	// Build with number 0 is the last one.
	Build(ctx context.Context, p JobPath, number int) (*Build, error)
	// Console returns the log, or its last tailLines lines (0 = all).
	// truncated is true when lines before the tail were left out, or when
	// all of it was asked for and LogCap cut it.
	Console(ctx context.Context, p JobPath, number, tailLines int) (text string, truncated bool, err error)
}

// StageReader is an optional capability: a server without the stage view
// cannot answer it, and is asked by type assertion rather than approximated.
type StageReader interface {
	Stages(ctx context.Context, p JobPath, number int) ([]Stage, error)
	StepLog(ctx context.Context, p JobPath, number int, stepID string, tailLines int) (string, bool, error)
}

// RepoJoin is how one code-host repository is joined to a CI server's jobs:
// whether it has a job building its branches (and so its commits), and one
// building its pull requests. Either may be missing while the repository is
// still joined.
type RepoJoin struct {
	Branches, PullRequests bool
}

// RepoBuilds is an optional capability: the builds of one code-host
// repository's pull requests, branches and commits. Which jobs a repository's
// builds live in is the server's own arrangement -- on Jenkins, the
// jenkins.repos mapping the adapter is handed at construction -- so the
// caller names a repository and a pull request or a branch, never a job, and
// a second CI server can answer the same questions in its own way. A server
// without it is asked by type assertion and refused by name.
//
// repo is the code role's repository, "PROJECT/slug" or "slug"; a server
// keys on whatever part of it identifies the repository to it.
//
// Join, PRJob, BranchJob, IsPRBuild and IsBranchBuild answer from
// configuration alone: they send no request and need no client, so the CLI
// asks them of an adapter built without one, to decide whether a repository
// has CI at all before any credential is read. Every other method reads the
// server, and is asked only of an adapter that has a client.
type RepoBuilds interface {
	// Join is how repo is joined to this server's jobs. An error, wrapping
	// ErrNotJoined and worded for the person, says it is not joined at all.
	Join(repo string) (RepoJoin, error)
	// PRJob is the job pull request id of repo builds in, or nil -- also
	// while Join says joined, when this server keeps a pull request's builds
	// in no single job; on GitHub Actions each workflow is its own. A build
	// of that pull request carries it as Build.Job. Ask Join whether a
	// repository has pull-request builds, and IsPRBuild whether a build is
	// one pull request's.
	PRJob(repo string, id int64) JobPath
	// BranchJob is the same for branch, as git spells it: nil also while
	// joined, when this server keeps a branch's builds in no single job.
	// Ask IsBranchBuild whether a build is one branch's.
	BranchJob(repo, branch string) JobPath
	// IsPRBuild is whether b, one of RecentPRBuilds' answers for repo, is a
	// build of pull request id. It answers from configuration and b alone.
	IsPRBuild(repo string, id int64, b Build) bool
	// IsBranchBuild is whether b, one of RecentBranchBuilds' answers for
	// repo, is a build of branch as git spells it. Configuration and b alone.
	IsBranchBuild(repo, branch string, b Build) bool
	// PRBuilds is the newest limit builds of each job of pull request id of
	// repo: ErrNoSuchJob when the server has no job for it (never indexed
	// yet, or removed after the pull request closed), and an error wrapping
	// ErrNotJoined when repo has no pull-request job. Each job's limit, not
	// the whole answer's, so that a job is never missed because others were
	// newer.
	PRBuilds(ctx context.Context, repo string, id int64, limit int) ([]Build, error)
	// BranchBuilds is the same for branch, as git spells it: the newest
	// limit builds of each job.
	BranchBuilds(ctx context.Context, repo, branch string, limit int) ([]Build, error)
	// Branches is the branches repo has a job for, as git spells them.
	// ErrNoSuchJob when the server lacks the job that holds them.
	Branches(ctx context.Context, repo string) ([]string, error)
	// RecentPRBuilds is the newest perJob builds of every pull request of
	// repo, read at a bounded cost however many pull requests there are --
	// on Jenkins one request. ErrNoSuchJob when the server lacks the job
	// that holds them; an error wrapping ErrNotJoined when repo has none.
	RecentPRBuilds(ctx context.Context, repo string, perJob int) ([]Build, error)
	// RecentBranchBuilds is the same for every branch of repo.
	RecentBranchBuilds(ctx context.Context, repo string, perJob int) ([]Build, error)
}

// TestReader is an optional capability: it needs the server to hold JUnit
// results.
type TestReader interface {
	FailedTests(ctx context.Context, p JobPath, number, limit int) (shown []TestFailure, total int, err error)
}

// Sender performs one mutating request, and is how a Writer reaches the
// CLI's write gate (internal/write) without importing it -- forge.Sender's
// arrangement. It returns the status and Location because a CI server answers
// a write there: Jenkins queues a build with 201 and the queue item in
// Location, and stops one with a redirect.
//
// sent is false when the gate printed the request and sent nothing
// (--dry-run); the writer must then stop, reporting nothing done.
type Sender interface {
	SendReply(ctx context.Context, method, path string, q url.Values, body any) (reply Reply, sent bool, err error)
}

// Reply is what a mutating request was answered with.
type Reply struct {
	Status   int
	Location string
	Body     []byte
}

// Param is one parameter a build ran with, as a value that can be sent back.
type Param struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	// Class is the server's own type for it, kept for the confirmation and
	// the refusal; it is not sent.
	Class string `json:"class"`
}

// RebuildPlan is what a rebuild will send: the build it copies, resolved to a
// number, and the parameters that build ran with. A plan exists only when
// every parameter round-trips; the planner refuses otherwise, so a plan
// cannot drop or change one.
type RebuildPlan struct {
	Build  Build   `json:"build"`
	Params []Param `json:"parameters"`
	// Note, when set, is what the server itself carries into the rebuild
	// that antler does not send: a GitHub re-run uses the same commit, ref
	// and event payload, and secrets and variables are read again. The
	// confirmation prints it in place of the parameter sentence, which would
	// otherwise claim the build had none.
	Note string `json:"-"`
}

// Queued is a rebuild the server accepted: QueueURL is its queue item, which
// becomes a build once an executor takes it. Empty when the server named none.
type Queued struct {
	QueueURL string `json:"queueUrl"`
}

// Writer is everything a command can change on a CI server: re-queue a build
// with the parameters it ran with, start a job with chosen parameters, and
// stop a running build. It embeds CI because every write reads first -- the
// parameters, the job, and whether the build is still running -- and those
// reads are the read adapter's, GET only.
type Writer interface {
	CI
	// PlanRun reads job p, its parameter definitions and, when from is not
	// 0, the values build from ran with, and resolves every parameter (see
	// ResolveRun). It sends nothing, and refuses by name what it cannot send.
	PlanRun(ctx context.Context, p JobPath, from int, overrides []Override) (*RunPlan, error)
	// Run queues the plan. It returns nil and no error under --dry-run.
	Run(ctx context.Context, plan *RunPlan) (*Queued, error)
	// PlanRebuild reads build number of p (0 = the last) and the parameters
	// it ran with, refusing by name any it cannot send back unchanged.
	PlanRebuild(ctx context.Context, p JobPath, number int) (*RebuildPlan, error)
	// Rebuild queues the plan. It returns nil and no error under --dry-run.
	Rebuild(ctx context.Context, plan *RebuildPlan) (*Queued, error)
	// Abort asks the server to stop build number of p, which must be a real
	// number: the caller has read the build and seen it running. It returns
	// false and no error under --dry-run.
	Abort(ctx context.Context, p JobPath, number int) (sent bool, err error)
}

// ErrNotRoundTrippable marks a build whose parameters cannot all be sent back
// as they were, so a rebuild of it would silently change what ran.
var ErrNotRoundTrippable = errors.New("a parameter cannot be sent back as it ran")

// UnsendableParam is one parameter a rebuild cannot send back, and why.
type UnsendableParam struct {
	Name, Class, Why string
}

// RebuildRefused names every parameter that stops a rebuild, with its type,
// so the person can see what a rebuild would have had to drop or guess.
// Names and classes are server text, so they are quoted with %q, which
// escapes anything that could drive a terminal.
type RebuildRefused struct {
	Job    JobPath
	Number int
	Params []UnsendableParam
}

func (e *RebuildRefused) Error() string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "refusing to rebuild %q #%d: a rebuild sends every parameter back exactly as it ran, or not at all, "+
		"and never substitutes a default.", strings.Join(e.Job, "/"), e.Number)
	for _, p := range e.Params {
		fmt.Fprintf(&sb, "\n  parameter %q is a %q: %s", p.Name, p.Class, p.Why)
	}
	sb.WriteString("\n  Rebuild it from the CI server's web UI, where the values can be entered again.")
	return sb.String()
}

func (e *RebuildRefused) Unwrap() error { return ErrNotRoundTrippable }

var (
	ErrNoSuchJob   = errors.New("no such job")
	ErrNoSuchBuild = errors.New("no such build")
	// ErrNoStageView means the server has no stage view for this job, as
	// distinct from a stage view that failed.
	ErrNoStageView = errors.New("no pipeline stage view")
	// ErrNoTestReport means the build published no JUnit report.
	ErrNoTestReport = errors.New("no test report")
	// ErrNoSuchStep means the build has no step node with that id.
	ErrNoSuchStep = errors.New("no such step")
	// ErrNotJoined means a repository has no job of the kind asked for on
	// this server: configuration with no CI link, not a server fault.
	ErrNotJoined = errors.New("repository not joined to a job")
	// ErrNoHeadRepository means a pull request's builds cannot be told from
	// others' because its source repository is gone (GitHub: a deleted
	// fork). Not a missing job: nothing was removed, and nothing can be
	// matched. A search over several repositories passes over it.
	ErrNoHeadRepository = errors.New("the pull request's head repository is gone")
)
