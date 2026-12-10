package githubv3

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/bppdddqqqq/antler/internal/ci"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// Writer is the github-actions-saas-v3 contract's ci.Writer: re-run, dispatch
// and cancel (spec D7). It is a separate type from Adapter on purpose, as
// jenkinsv2's is: Adapter is built without a Sender and sends GET only
// (TestTheAdapterSendsOnlyGET), and the only way to a POST is through a
// Writer, which the CLI builds per command with its write gate as the Sender.
// Every mutating request goes through s; the embedded Adapter's client is
// read with and never written with.
type Writer struct {
	*Adapter
	s ci.Sender
	// now is the clock the 30-day re-run window is judged by; a test sets it.
	now func() time.Time
}

// NewWriter wraps an authenticated client, github.repos and the gate's Sender.
func NewWriter(c *transport.Client, repos []string, s ci.Sender) *Writer {
	return &Writer{Adapter: New(c, repos), s: s, now: time.Now}
}

// rerunWindow is GitHub's documented limit on re-running a run, counted from
// its creation.
const rerunWindow = 30 * 24 * time.Hour

// PlanRebuild reads the run (0 = the workflow's or branch's newest) and
// refuses, before anyone is asked, what GitHub would refuse: a run that has
// not finished, and one created more than 30 days ago. A re-run sends no
// parameter -- GitHub carries the run's commit, ref and event payload over
// itself -- so nothing can be dropped or changed in transit, and the plan
// says so in Note rather than claiming the run had no inputs.
func (w *Writer) PlanRebuild(ctx context.Context, p ci.JobPath, number int) (*ci.RebuildPlan, error) {
	if err := needWorkflow(p); err != nil {
		return nil, err
	}
	if number <= 0 {
		b, err := w.Build(ctx, p, 0)
		if err != nil {
			return nil, err
		}
		number = b.Number
	}
	r, err := w.runOn(ctx, p, number)
	if err != nil {
		return nil, err
	}
	if r.Status != "completed" {
		return nil, fmt.Errorf("refusing to re-run run %d of %s: GitHub re-runs only a finished run, and this one is %q",
			number, shown(p[:3]), r.Status)
	}
	created := rfc3339(r.CreatedAt)
	if created.IsZero() {
		return nil, fmt.Errorf("refusing to re-run run %d of %s: GitHub re-runs a run only within 30 days of its creation, "+
			"and it gave no creation time (%q) to judge that by", number, shown(p[:3]), r.CreatedAt)
	}
	if w.now().Sub(created) > rerunWindow {
		return nil, fmt.Errorf("refusing to re-run run %d of %s: GitHub re-runs a run only within 30 days of its creation, "+
			"and this one was created %s", number, shown(p[:3]), created.UTC().Format(time.RFC3339))
	}
	return &ci.RebuildPlan{
		Build:  toBuild(p[:3], r),
		Params: []ci.Param{},
		Note: fmt.Sprintf("re-runs every job of run #%d as its next attempt, on the same commit, ref and event payload; "+
			"secrets and variables are read again, and antler sends no parameters", number),
	}, nil
}

// Rebuild re-runs EVERY job of the run (/rerun), not only the failed ones
// (/rerun-failed-jobs): "rebuild" means the whole build on Jenkins, and
// failed-only is a different action that would need its own flag and words.
// No body is sent -- not even enable_debug_logging -- so what runs is the run
// that was shown. GitHub answers 201; the new attempt appears on the run's
// own page.
func (w *Writer) Rebuild(ctx context.Context, plan *ci.RebuildPlan) (*ci.Queued, error) {
	if plan.Build.Number <= 0 {
		return nil, errors.New("internal: a re-run needs the id of a run that was read")
	}
	r, sent, err := w.s.SendReply(ctx, "POST", runURL(plan.Build.Job, plan.Build.Number)+"/rerun", nil, nil)
	if err != nil {
		return nil, refusal(err, ci.ErrNoSuchBuild, fmt.Sprintf("run %d of %s", plan.Build.Number, shown(plan.Build.Job[:2])))
	}
	if !sent {
		return nil, nil
	}
	if r.Status == http.StatusCreated {
		return &ci.Queued{QueueURL: plan.Build.URL}, nil
	}
	return nil, unexpected(r, "re-running the run")
}

// Abort cancels the run. Force-cancel is never offered: it skips the
// workflow's always() steps, which is the wrong default for a command whose
// Jenkins twin stops at the next point it can interrupt. GitHub answers 202
// and stops the run after it has answered; a 409 is a run that finished in
// between.
func (w *Writer) Abort(ctx context.Context, p ci.JobPath, number int) (bool, error) {
	if number <= 0 {
		return false, errors.New("internal: abort needs the id of a run that was read")
	}
	if err := needWorkflow(p); err != nil {
		return false, err
	}
	r, sent, err := w.s.SendReply(ctx, "POST", runURL(p, number)+"/cancel", nil, nil)
	if transport.StatusOf(err) == http.StatusConflict {
		return false, errors.New("GitHub says the run can no longer be cancelled; it may have just finished -- check with antler ci build")
	}
	if err != nil {
		return false, refusal(err, ci.ErrNoSuchBuild, fmt.Sprintf("run %d of %s", number, shown(p[:2])))
	}
	if !sent {
		return false, nil
	}
	if r.Status == http.StatusAccepted {
		return true, nil
	}
	return false, unexpected(r, "cancelling the run")
}

// branchRef is the branch of a branch view as a fully-qualified ref. Both the
// dispatch and the read of the inputs it shows use it: GitHub resolves a bare
// name as a branch or a tag, and a tag that shares the branch's name must not
// be what either one reaches.
func branchRef(p ci.JobPath) string { return "refs/heads/" + p[3] }

// PlanRun plans a workflow_dispatch. GitHub runs a dispatch on a ref and
// antler does not pick one, so the path must name the branch. --from is
// refused: GitHub's run object does not report the inputs a run was
// dispatched with, so carrying them over would be a guess. The workflow must
// be active, and its file at that branch must have a workflow_dispatch
// trigger; its inputs are then resolved by ci.ResolveRun exactly as a Jenkins
// job's parameters are. Nothing is sent.
func (w *Writer) PlanRun(ctx context.Context, p ci.JobPath, from int, overrides []ci.Override) (*ci.RunPlan, error) {
	if len(p) == 3 {
		return nil, fmt.Errorf("refusing to run %s: GitHub runs a workflow on a branch, and antler does not pick one; "+
			"name the branch to run on: %s/<branch>", shown(p), shown(p))
	}
	if err := needWorkflow(p); err != nil {
		return nil, err
	}
	if from != 0 {
		return nil, fmt.Errorf("refusing to run %s from #%d: GitHub does not report the inputs a run was dispatched with, "+
			"so antler cannot carry them over; give each with --param instead", shown(p), from)
	}
	wf, err := w.workflow(ctx, p)
	if err != nil {
		return nil, err
	}
	if wf.State != "active" {
		return nil, fmt.Errorf("refusing to run %s: the workflow is %q, and GitHub dispatches only an active workflow",
			shown(p), wf.State)
	}
	defs, err := w.params(ctx, p, wf)
	if err != nil {
		return nil, err
	}
	plan, err := ci.ResolveRun(p, defs, nil, nil, overrides)
	if err != nil {
		return nil, err
	}
	plan.JobURL = fileAtBranch(wf, p[3])
	return plan, nil
}

// fileAtBranch is the page of workflow w's file at branch: GitHub's html_url
// names it at the default branch, but the inputs a dispatch shows are read at
// its branch, and the link beside them showed another file (measured). When
// html_url is not the /blob/<branch>/<path> shape, it is kept as it is.
func fileAtBranch(w wireWorkflow, branch string) string {
	repo, rest, ok := strings.Cut(w.HTMLURL, "/blob/")
	if !ok || !strings.HasSuffix(rest, "/"+w.Path) || w.Path == "" {
		return w.HTMLURL
	}
	parts := strings.Split(branch, "/")
	for i, s := range parts {
		parts[i] = url.PathEscape(s)
	}
	return repo + "/blob/" + strings.Join(parts, "/") + "/" + w.Path
}

// dispatch is the dispatch's JSON body. Every input is sent, defaults
// included, so what runs is what the confirmation showed rather than whatever
// GitHub fills in for an input left out; and every value is a string, which
// is how GitHub documents inputs (a boolean as "true" or "false").
type dispatch struct {
	Ref    string            `json:"ref"`
	Inputs map[string]string `json:"inputs"`
}

// Run dispatches the plan. GitHub answers 204 and names no run, so the CLI
// says where the run will appear; a 200 whose body carries the run's page is
// used when GitHub gives one. return_run_details is not sent: how the server
// treats it is not measured.
func (w *Writer) Run(ctx context.Context, plan *ci.RunPlan) (*ci.Queued, error) {
	if len(plan.Job) != 4 {
		return nil, errors.New("internal: a dispatch needs a branch, which PlanRun requires")
	}
	body := dispatch{Ref: branchRef(plan.Job), Inputs: map[string]string{}}
	for _, p := range plan.Params {
		body.Inputs[p.Name] = p.Value
	}
	r, sent, err := w.s.SendReply(ctx, "POST", workflowURL(plan.Job)+"/dispatches", nil, body)
	if err != nil {
		return nil, refusal(err, ci.ErrNoSuchJob, "workflow "+shown(plan.Job[:3]))
	}
	if !sent {
		return nil, nil
	}
	switch r.Status {
	case http.StatusNoContent:
		return &ci.Queued{}, nil
	case http.StatusOK:
		var out struct {
			HTMLURL string `json:"html_url"`
		}
		if json.Unmarshal(r.Body, &out) == nil {
			return &ci.Queued{QueueURL: out.HTMLURL}, nil
		}
	}
	return nil, unexpected(r, "dispatching the workflow")
}

// refusal translates what a write can meet: a 404 is the typed missing job or
// run, worded as the reader words it; a rate-limit 403 is worded and was not
// retried; anything else is the transport's error, GitHub's message in it.
func refusal(err, typed error, what string) error {
	if errors.Is(err, transport.ErrNotFound) {
		return missing(err, typed, what)
	}
	return rateLimited(err)
}

// unexpected is a reply that is neither GitHub's documented success nor an
// error status. The request did reach the server, so it says so rather than
// "nothing changed": a 200 from a portal leaves the outcome unknown.
func unexpected(r ci.Reply, doing string) error {
	what := fmt.Sprintf("GitHub answered %d", r.Status)
	if bytes.HasPrefix(bytes.TrimSpace(r.Body), []byte("<")) {
		what += " with an HTML page, not the API (an SSO portal?)"
	}
	return fmt.Errorf("%s, which is not its answer to %s. The request reached the server, so it may have "+
		"taken effect: check with antler ci builds before running this again", what, doing)
}

var _ ci.Writer = (*Writer)(nil)
