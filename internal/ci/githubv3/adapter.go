// Package githubv3 reads GitHub Actions through GitHub's REST API (v3), GET
// only: the github-actions-saas-v3 contract's ci.CI.
//
// What it maps (spec 2026-11-18-ci-github-actions, D2-D4): a job path is
// [owner] (a folder, answered from nothing), [owner, repo] (a folder),
// [owner, repo, workflow] (a multibranch job; the workflow's file name, or
// its numeric id when it has none) and [owner, repo, workflow, branch] (a
// pipeline: that workflow's runs on one branch, pull-request runs and runs
// from another repository left out). A build is a workflow run, numbered by
// its run id, which every endpoint for one run takes -- not run_number, which
// none does. A run is read as its latest attempt. Its log is its jobs' logs,
// one after another.
//
// The reader has no Sender and sends nothing that is not a GET
// (TestTheAdapterSendsOnlyGET). It reads no configuration package: it is
// handed github.repos, as Deps.Projects, by internal/cli.
package githubv3

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/bppdddqqqq/antler/internal/ci"
	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// Adapter is the github-actions-saas-v3 contract's ci.CI.
type Adapter struct {
	c *transport.Client
	// repos is github.repos, owner/name entries: what a bare repository name
	// is resolved against when a pull request's builds are asked for.
	repos []string
	// now is the clock a job still running is timed against.
	now func() time.Time
	// lastRaw is the bytes of the last listing's first page or the last run
	// read, for --json-raw.
	lastRaw []byte
}

// New wraps an already-authenticated client for the source's host. repos is
// github.repos.
func New(c *transport.Client, repos []string) *Adapter {
	return &Adapter{c: c, repos: repos, now: time.Now}
}

// LastRaw is GitHub's own bytes for the last read --json-raw can show: a
// workflow listing's or a run listing's first page, or one run.
func (a *Adapter) LastRaw() []byte { return a.lastRaw }

// errNoRoot refuses a listing of everything: every repository a token can see
// is unbounded, and an owner's repositories a search nobody asked for.
var errNoRoot = errors.New("GitHub has no job root; name a repository, owner/repo")

// get is the one JSON read: through the client's JSON path, which dies on an
// HTML portal, with a rate-limit 403 worded.
func (a *Adapter) get(ctx context.Context, path string, q url.Values, out any) (http.Header, error) {
	_, hdr, err := a.c.JSONRaw(ctx, path, q, out)
	return hdr, rateLimited(err)
}

// repoURL and the paths below encode each decoded segment exactly once.
func repoURL(p ci.JobPath) string {
	return "/repos/" + url.PathEscape(p[0]) + "/" + url.PathEscape(p[1])
}

func workflowURL(p ci.JobPath) string {
	return repoURL(p) + "/actions/workflows/" + url.PathEscape(p[2])
}

// branchURL keeps a branch's "/" as a path separator and escapes each part
// between them once, the way GitHub documents /branches/{branch} for a name
// such as feature/x. Whether it also takes %2F is measured in Task 11 of the
// plan; this is the documented form.
func branchURL(p ci.JobPath) string {
	parts := strings.Split(p[3], "/")
	for i, s := range parts {
		parts[i] = url.PathEscape(s)
	}
	return repoURL(p) + "/branches/" + strings.Join(parts, "/")
}

func runURL(p ci.JobPath, id int) string {
	return repoURL(p) + "/actions/runs/" + strconv.Itoa(id)
}

func shown(p ci.JobPath) string { return strings.Join(p, "/") }

// tooDeep is a path longer than a branch view, which walkJob never builds: a
// branch's own "/" is already one segment.
func tooDeep(p ci.JobPath) error {
	return fmt.Errorf("%w: %s: a GitHub job path is owner/repo/workflow/branch at most", ci.ErrNoSuchJob, shown(p))
}

// needWorkflow refuses a path with no workflow in it, where builds are asked
// for: a repository holds workflows, and its runs are theirs.
func needWorkflow(p ci.JobPath) error {
	switch {
	case len(p) < 3:
		return fmt.Errorf("%s is not a workflow; name a workflow: owner/repo/<workflow file> (antler ci jobs owner/repo lists them)", shown(p))
	case len(p) > 4:
		return tooDeep(p)
	}
	return nil
}

func (a *Adapter) workflow(ctx context.Context, p ci.JobPath) (wireWorkflow, error) {
	var w wireWorkflow
	if _, err := a.get(ctx, workflowURL(p), nil, &w); err != nil {
		return w, missing(err, ci.ErrNoSuchJob, "workflow "+shown(p[:3]))
	}
	return w, nil
}

func (a *Adapter) Job(ctx context.Context, p ci.JobPath) (*ci.Job, error) {
	switch len(p) {
	case 0:
		return nil, errNoRoot
	case 1:
		// An owner costs no request: GitHub has no cheap endpoint to verify
		// one, and a wrong owner fails a step later, at its repository.
		return &ci.Job{Path: p, Kind: "folder", State: ci.StateEnabled}, nil
	case 2:
		var w wireRepo
		if _, err := a.get(ctx, repoURL(p), nil, &w); err != nil {
			return nil, missing(err, ci.ErrNoSuchJob, "repository "+shown(p))
		}
		return &ci.Job{Path: p, Kind: "folder", State: ci.StateEnabled, URL: w.HTMLURL}, nil
	case 3:
		w, err := a.workflow(ctx, p)
		if err != nil {
			return nil, err
		}
		j := toWorkflowJob(p, "multibranch", w)
		return &j, nil
	case 4:
		w, err := a.workflow(ctx, p)
		if err != nil {
			return nil, err
		}
		// Asked so that a branch that does not exist is a missing job here,
		// as on Jenkins, rather than an empty list of builds later.
		if _, err := a.get(ctx, branchURL(p), nil, nil); err != nil {
			return nil, missing(err, ci.ErrNoSuchJob, fmt.Sprintf("branch %q of %s", p[3], shown(p[:2])))
		}
		j := toWorkflowJob(p, "pipeline", w)
		return &j, nil
	}
	return nil, tooDeep(p)
}

// Jobs lists a repository's workflows, each with its newest run as Last. A
// workflow and its branch view have no children; an empty path and an owner
// are refused (errNoRoot).
//
// Last costs one request more, whatever the number of workflows: the
// repository's newest page of runs, of every workflow, newest first, from
// which each workflow takes its first. The listing was first built without
// it (spec D2), and measured live it read as a column of "-" beside
// workflows that had run that morning. A workflow with no run on that page
// keeps Last nil, as does every workflow when the page cannot be read: Last
// is never a reason to fail the listing.
func (a *Adapter) Jobs(ctx context.Context, under ci.JobPath) ([]ci.Job, error) {
	if len(under) < 2 {
		return nil, errNoRoot
	}
	if len(under) > 2 {
		return []ci.Job{}, nil
	}
	jobs := []ci.Job{}
	var ids []int64
	var first []byte
	capped, err := eachPage(ctx, a, repoURL(under)+"/actions/workflows", url.Values{"per_page": {strconv.Itoa(perPage)}},
		workflowPages, &first, func(pg wireWorkflows) bool {
			for _, w := range pg.Workflows {
				p := append(append(ci.JobPath{}, under...), workflowSegment(w))
				jobs = append(jobs, toWorkflowJob(p, "multibranch", w))
				ids = append(ids, w.ID)
			}
			return true
		})
	if err != nil {
		return nil, missing(err, ci.ErrNoSuchJob, "repository "+shown(under))
	}
	if capped {
		return nil, fmt.Errorf("%s has more than %d pages of %d workflows; antler does not list part of them as though it were all",
			shown(under), workflowPages, perPage)
	}
	a.fillLast(ctx, under, jobs, ids)
	a.lastRaw = first
	return jobs, nil
}

// fillLast sets each job's Last from repository p's newest page of runs,
// jobs[i] being workflow ids[i].
func (a *Adapter) fillLast(ctx context.Context, p ci.JobPath, jobs []ci.Job, ids []int64) {
	var runs wireRuns
	if _, err := a.get(ctx, repoURL(p)+"/actions/runs", url.Values{"per_page": {strconv.Itoa(perPage)}}, &runs); err != nil {
		return
	}
	newest := map[int64]wireRun{}
	for _, r := range runs.WorkflowRuns {
		if _, ok := newest[r.WorkflowID]; !ok {
			newest[r.WorkflowID] = r
		}
	}
	for i := range jobs {
		if r, ok := newest[ids[i]]; ok {
			b := toBuild(jobs[i].Path, r)
			jobs[i].Last = &b
		}
	}
}

// onBranch is the branch view's rule, one definition for Builds and Build:
// a run of branch p[3] from this repository itself, not a pull request's.
// GitHub counts a pull request's run under its head branch, and a fork's
// same-named branch under the base repository; neither is the branch's own
// build, as no pull-request build is in a Jenkins branch job. GitHub's owner
// and repository names are case-insensitive, so the comparison is too.
func onBranch(p ci.JobPath, r wireRun) bool {
	return r.HeadBranch == p[3] && !isPullRequestEvent(r.Event) &&
		r.HeadRepository != nil && strings.EqualFold(r.HeadRepository.FullName, p[0]+"/"+p[1])
}

// workflowOf is the run's workflow as a path segment would name it.
func workflowOf(r wireRun) string { return path.Base(r.Path) }

// isWorkflow is whether run r is of workflow seg: by workflow_id when seg is
// all digits (a dynamic workflow's segment), otherwise by the base name of the
// run's path, exactly and case-sensitively, as GitHub's file names are.
func isWorkflow(seg string, r wireRun) bool {
	if _, err := strconv.ParseUint(seg, 10, 64); err == nil {
		return strconv.FormatInt(r.WorkflowID, 10) == seg
	}
	return workflowOf(r) == seg
}

func (a *Adapter) Builds(ctx context.Context, p ci.JobPath, limit int) ([]ci.Build, error) {
	builds, _, err := a.buildsRaw(ctx, p, limit, &a.lastRaw)
	return builds, err
}

// builds is Builds, and whether its search stopped at the page cap with more
// runs still linked, so that a caller who found nothing can say the search was
// bounded rather than that there is nothing.
func (a *Adapter) builds(ctx context.Context, p ci.JobPath, limit int) ([]ci.Build, bool, error) {
	return a.buildsRaw(ctx, p, limit, nil)
}

// buildsRaw is builds, handing the first page's bytes to first when it is not
// nil.
func (a *Adapter) buildsRaw(ctx context.Context, p ci.JobPath, limit int, first *[]byte) (_ []ci.Build, capped bool, _ error) {
	if err := needWorkflow(p); err != nil {
		return nil, false, err
	}
	if limit <= 0 {
		limit = 20
	}
	q := url.Values{"per_page": {strconv.Itoa(min(limit, perPage))}}
	keep := func(wireRun) bool { return true }
	if len(p) == 4 {
		// GitHub filters by branch name alone; the rest of the branch view's
		// rule is applied here, so a full page is asked for to find limit.
		q.Set("branch", p[3])
		q.Set("per_page", strconv.Itoa(perPage))
		keep = func(r wireRun) bool { return onBranch(p, r) }
	}
	builds := []ci.Build{}
	capped, err := eachPage(ctx, a, workflowURL(p)+"/runs", q, runPages, first, func(pg wireRuns) bool {
		for _, r := range pg.WorkflowRuns {
			if !keep(r) {
				continue
			}
			builds = append(builds, toBuild(p[:3], r))
			if len(builds) == limit {
				return false
			}
		}
		return true
	})
	if err != nil {
		return nil, false, missing(err, ci.ErrNoSuchJob, "workflow "+shown(p[:3]))
	}
	return builds, capped, nil
}

// Build reads run number, and answers it only when it is a run on p: a run id
// is unique per repository, not per workflow, and a lint.yml run must not
// show under a ci.yml heading.
func (a *Adapter) Build(ctx context.Context, p ci.JobPath, number int) (*ci.Build, error) {
	if err := needWorkflow(p); err != nil {
		return nil, err
	}
	if number <= 0 {
		builds, capped, err := a.builds(ctx, p, 1)
		if err != nil {
			return nil, err
		}
		if len(builds) == 0 {
			if capped && len(p) == 4 {
				// A bounded search is never presented as a complete one.
				return nil, fmt.Errorf("%w: no run of branch %q among the newest %d runs of %s",
					ci.ErrNoSuchBuild, p[3], runPages*perPage, shown(p[:3]))
			}
			if capped {
				// A workflow keeps every run, so only pages GitHub linked yet
				// left empty reach here; a workflow path has no branch to name.
				return nil, fmt.Errorf("%w: no run among the first %d pages of runs of %s",
					ci.ErrNoSuchBuild, runPages, shown(p))
			}
			return nil, fmt.Errorf("%w: %s has no runs", ci.ErrNoSuchBuild, shown(p))
		}
		return &builds[0], nil
	}
	r, err := a.runOn(ctx, p, number)
	if err != nil {
		return nil, err
	}
	b := toBuild(p[:3], r)
	return &b, nil
}

// runOn reads run number, a real id, as the wire has it, refusing one that is
// not a run on p. The writer reads what ci.Build does not carry (when the run
// was created) through it, so its refusals are Build's.
func (a *Adapter) runOn(ctx context.Context, p ci.JobPath, number int) (wireRun, error) {
	var r wireRun
	raw, _, err := a.c.JSONRaw(ctx, runURL(p, number), nil, &r)
	if err != nil {
		return r, missing(rateLimited(err), ci.ErrNoSuchBuild, fmt.Sprintf("run %d of %s", number, shown(p[:2])))
	}
	a.lastRaw = raw
	if !isWorkflow(p[2], r) {
		return r, fmt.Errorf("%w: run %d of %s is a run of workflow %q, not %q",
			ci.ErrNoSuchBuild, number, shown(p[:2]), workflowOf(r), p[2])
	}
	if len(p) == 4 && !onBranch(p, r) {
		return r, fmt.Errorf("%w: run %d of %s is not a run of branch %q in %s itself (its branch is %q, its event %q)",
			ci.ErrNoSuchBuild, number, shown(p[:3]), p[3], shown(p[:2]), r.HeadBranch, r.Event)
	}
	return r, nil
}

// runJobs is the jobs of run id's latest attempt (GitHub's default filter),
// in GitHub's order.
func (a *Adapter) runJobs(ctx context.Context, p ci.JobPath, id int) ([]wireJob, error) {
	var jobs []wireJob
	capped, err := eachPage(ctx, a, runURL(p, id)+"/jobs", url.Values{"per_page": {strconv.Itoa(perPage)}},
		jobPages, nil, func(pg wireJobs) bool {
			jobs = append(jobs, pg.Jobs...)
			return true
		})
	if err != nil {
		return nil, missing(err, ci.ErrNoSuchBuild, fmt.Sprintf("run %d of %s", id, shown(p[:2])))
	}
	if capped {
		return nil, fmt.Errorf("run %d of %s has more than %d pages of %d jobs; antler does not show part of its log as though it were all",
			id, shown(p[:2]), jobPages, perPage)
	}
	return jobs, nil
}

// jobLog is one job's log text, with its line endings made "\n".
//
// GitHub answers the logs endpoint with a 302 to a short-lived signed URL on
// another host (documented, not measured). It is read through c.Do -- the
// bytes path, because a log is text and the JSON path rightly dies on
// anything that is not JSON -- and Do follows the redirect and drops every
// auth header on the cross-host hop, so the token never reaches the blob
// host. That rail is the transport's, proven by
// TestARedirectToAnotherHostDropsEveryAuthHeader in pkg/transport; this
// package's tests swap in httptest's client and cannot see it.
//
// A skipped job ran nothing and is not asked for. A job still running may
// have no log yet, so its 404 is an empty log; a finished job's 404 or 410 is
// a log GitHub no longer keeps (or one this token cannot read).
func (a *Adapter) jobLog(ctx context.Context, p ci.JobPath, j wireJob) (text string, cut bool, err error) {
	if j.Conclusion != nil && *j.Conclusion == "skipped" {
		return "", false, nil
	}
	resp, err := a.c.Do(ctx, "GET", repoURL(p)+"/actions/jobs/"+strconv.FormatInt(j.ID, 10)+"/logs", nil, nil, "*/*")
	if err != nil {
		if errors.Is(err, transport.ErrNotFound) || transport.StatusOf(err) == http.StatusGone {
			if j.Status != "completed" {
				return "", false, nil
			}
			return "", false, fmt.Errorf("the log of job %q is no longer kept, or this token cannot read it (it needs Actions (read))", j.Name)
		}
		return "", false, rateLimited(err)
	}
	body, cut, err := readText(resp)
	if err != nil {
		return "", false, err
	}
	text = strings.ReplaceAll(string(body), "\r\n", "\n")
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	return text, cut, nil
}

// jobHeader opens a job's part of a run's log. The name is server text and a
// matrix job's carries its values, so it is held to one line; the guard every
// text output passes through deals with the rest.
func jobHeader(j wireJob) string { return "=== " + render.Line(j.Name) + " ===\n" }

// Console is every job's log in the jobs' order, each under its name. With a
// tail it reads from the last job backwards only until it has tailLines
// lines, so the common `ci log` costs one or two job logs rather than all of
// them; the header of every job it shows is kept, and only log lines count.
// When no job it read has a line yet -- GitHub serves none while a job runs
// -- it is empty rather than headers alone, so the caller can say so.
func (a *Adapter) Console(ctx context.Context, p ci.JobPath, number, tailLines int) (string, bool, error) {
	text, cut, lines, err := a.console(ctx, p, number, tailLines)
	if err == nil && lines == 0 {
		return "", cut, nil
	}
	return text, cut, err
}

// console is Console, and how many log lines it read.
func (a *Adapter) console(ctx context.Context, p ci.JobPath, number, tailLines int) (string, bool, int, error) {
	// Read first so that a run of another workflow is refused, and number 0
	// resolved, before any log is.
	b, err := a.Build(ctx, p, number)
	if err != nil {
		return "", false, 0, err
	}
	jobs, err := a.runJobs(ctx, p, b.Number)
	if err != nil {
		return "", false, 0, err
	}
	if tailLines <= 0 {
		var sb strings.Builder
		truncated, lines := false, 0
		for _, j := range jobs {
			text, cut, err := a.jobLog(ctx, p, j)
			if err != nil {
				return "", false, 0, err
			}
			truncated = truncated || cut
			lines += lineCount(text)
			sb.WriteString(jobHeader(j) + text)
		}
		return sb.String(), truncated, lines, nil
	}
	var parts []string
	need, truncated := tailLines, false
	i := len(jobs) - 1
	for ; i >= 0 && need > 0; i-- {
		text, capped, err := a.jobLog(ctx, p, jobs[i])
		if err != nil {
			return "", false, 0, err
		}
		text, cut := tail(text, need)
		truncated = truncated || cut || capped
		need -= lineCount(text)
		parts = append(parts, jobHeader(jobs[i])+text)
	}
	if i >= 0 {
		truncated = true
	}
	var sb strings.Builder
	for k := len(parts) - 1; k >= 0; k-- {
		sb.WriteString(parts[k])
	}
	return sb.String(), truncated, tailLines - need, nil
}

// readText reads and closes a plain-text body, capped at ci.LogCap, as
// jenkinsv2's does; cut says the cap is where it stopped.
func readText(resp *http.Response) (b []byte, cut bool, err error) {
	defer resp.Body.Close()
	b, err = io.ReadAll(io.LimitReader(resp.Body, ci.LogCap+1))
	if err != nil {
		return nil, false, err
	}
	if len(b) > ci.LogCap {
		return b[:ci.LogCap], true, nil
	}
	return b, false, nil
}

// tail keeps the last n lines; n <= 0 keeps everything. jenkinsv2's, copied
// rather than exported across adapters.
func tail(text string, n int) (string, bool) {
	if n <= 0 {
		return text, false
	}
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if len(lines) <= n {
		return text, false
	}
	return strings.Join(lines[len(lines)-n:], "\n") + "\n", true
}

func lineCount(text string) int {
	if text == "" {
		return 0
	}
	return strings.Count(strings.TrimSuffix(text, "\n"), "\n") + 1
}

var _ ci.CI = (*Adapter)(nil)
