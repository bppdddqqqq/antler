package githubv3

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/bppdddqqqq/antler/internal/ci"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// RepoBuilds on GitHub (spec 2026-11-18-ci-github-actions, D5). Every
// repository on the host has Actions, so the join is identity: no mapping, and
// no job holds one pull request's or one branch's builds -- each workflow is
// its own job, [owner, repo, workflow], and a build carries it.
//
// Limitations the spec records, each bounding a read rather than guessing:
//
//   - Every view reads one page of the repository's run listing, the newest
//     100 runs (PRBuilds and BranchBuilds narrowed to one branch first). An
//     older run, or a workflow quiet for a hundred runs of the others, is not
//     seen; that is the bounded cost RepoBuilds promises.
//   - A fork's pull_request run has an empty pull_requests on GitHub: in the
//     recent view it is kept with no PR, so no pull request claims it, and a
//     fork's pull request has builds only through PRBuilds, which matches its
//     head repository and branch instead.
//   - pull_request_target runs are left out of every pull-request view: they
//     run the base branch's workflow in the base's trust context and GitHub
//     reports them under the base branch, so counting them as the pull
//     request's builds would be a guess. The branch views leave them out too,
//     with pull_request runs, as no pull-request build is in a Jenkins branch
//     job.

// notJoined answers errors.Is for ci.ErrNotJoined, in words the person can
// act on.
type notJoined struct{ msg string }

func (e *notJoined) Error() string { return e.msg }
func (e *notJoined) Unwrap() error { return ci.ErrNotJoined }

// headGone answers errors.Is for ci.ErrNoHeadRepository in words of its own,
// so antler pr's line reads as the sentence, not the sentinel.
type headGone struct{ msg string }

func (e *headGone) Error() string { return e.msg }
func (e *headGone) Unwrap() error { return ci.ErrNoHeadRepository }

// branchPages caps Branches: past it the list is refused, never cut short.
const branchPages = 10

// ownerRepo is repo as GitHub's owner and name: an owner/name is itself, and a
// bare name the one github.repos entry ending in it. GitHub's names are
// case-insensitive, so the match is too. It reads configuration alone.
func (a *Adapter) ownerRepo(repo string) (owner, name string, err error) {
	parts := strings.Split(repo, "/")
	switch {
	case len(parts) == 2 && parts[0] != "" && parts[1] != "":
		return parts[0], parts[1], nil
	case len(parts) != 1 || repo == "":
		return "", "", &notJoined{fmt.Sprintf("repo %q is not a GitHub repository; name it owner/name", repo)}
	}
	var found []string
	for _, e := range a.repos {
		if i := strings.LastIndex(e, "/"); i > 0 && strings.EqualFold(e[i+1:], repo) {
			found = append(found, e)
		}
	}
	switch len(found) {
	case 1:
		o, n, _ := strings.Cut(found[0], "/")
		return o, n, nil
	case 0:
		return "", "", &notJoined{fmt.Sprintf("repo %q is in no github.repos entry, so its owner is unknown; name it owner/%s", repo, repo)}
	}
	return "", "", &notJoined{fmt.Sprintf("repo %q is in more than one github.repos entry (%s); name it owner/%s",
		repo, strings.Join(found, ", "), repo)}
}

// Join is identity: an owner/name is joined both ways with no mapping, and a
// bare name when github.repos holds it once. It sends no request, so it works
// on an adapter with no client.
func (a *Adapter) Join(repo string) (ci.RepoJoin, error) {
	if _, _, err := a.ownerRepo(repo); err != nil {
		return ci.RepoJoin{}, err
	}
	return ci.RepoJoin{Branches: true, PullRequests: true}, nil
}

// PRJob is nil: on GitHub Actions a pull request's builds are in as many jobs
// as it has workflows.
func (a *Adapter) PRJob(string, int64) ci.JobPath { return nil }

// BranchJob is nil for the same reason.
func (a *Adapter) BranchJob(string, string) ci.JobPath { return nil }

// IsPRBuild is whether b carries pull request id. An unattributed fork run
// carries none, and is no pull request's.
func (a *Adapter) IsPRBuild(_ string, id int64, b ci.Build) bool {
	return b.PR != "" && b.PR == strconv.FormatInt(id, 10)
}

// IsBranchBuild is whether b ran on branch: the branch views already hold no
// pull-request or fork run, so the run's head branch is enough.
func (a *Adapter) IsBranchBuild(_ string, branch string, b ci.Build) bool {
	return b.Branch == branch
}

type wirePull struct {
	Head struct {
		Ref  string `json:"ref"`
		Repo *struct {
			FullName string `json:"full_name"`
		} `json:"repo"`
	} `json:"head"`
}

type wireBranch struct {
	Name string `json:"name"`
}

// runBuild is run r as a build of its workflow, the job a person would name.
func runBuild(owner, name string, r wireRun) ci.Build {
	seg := workflowSegment(wireWorkflow{ID: r.WorkflowID, Path: r.Path})
	return toBuild(ci.JobPath{owner, name, seg}, r)
}

// fromRepo is whether run r's head is repository full itself.
func fromRepo(r wireRun, full string) bool {
	return r.HeadRepository != nil && strings.EqualFold(r.HeadRepository.FullName, full)
}

// runs reads one page of the repository's run listing, newest first.
func (a *Adapter) runs(ctx context.Context, owner, name string, q url.Values) ([]wireRun, error) {
	q.Set("per_page", strconv.Itoa(perPage))
	var page wireRuns
	p := ci.JobPath{owner, name}
	if _, err := a.get(ctx, repoURL(p)+"/actions/runs", q, &page); err != nil {
		return nil, missing(err, ci.ErrNoSuchJob, "repository "+shown(p))
	}
	return page.WorkflowRuns, nil
}

// perKey keeps, in the listing's newest-first order, at most limit runs per
// key; limit <= 0 keeps one, as the CLI never asks for none.
func perKey(owner, name string, runs []wireRun, limit int, key func(wireRun) (string, bool)) []ci.Build {
	limit = max(limit, 1)
	seen := map[string]int{}
	builds := []ci.Build{}
	for _, r := range runs {
		k, ok := key(r)
		if !ok || seen[k] >= limit {
			continue
		}
		seen[k]++
		b := runBuild(owner, name, r)
		builds = append(builds, b)
	}
	return builds
}

// PRBuilds reads the pull request for its head, then the pull_request runs of
// that head branch, keeping those whose head repository is the pull request's:
// a fork's same-named branch is another pull request's. Each build carries id,
// since a fork's run has no pull_requests to say so.
func (a *Adapter) PRBuilds(ctx context.Context, repo string, id int64, limit int) ([]ci.Build, error) {
	owner, name, err := a.ownerRepo(repo)
	if err != nil {
		return nil, err
	}
	full := owner + "/" + name
	var pr wirePull
	if _, err := a.get(ctx, repoURL(ci.JobPath{owner, name})+"/pulls/"+strconv.FormatInt(id, 10), nil, &pr); err != nil {
		if errors.Is(err, transport.ErrNotFound) {
			return nil, fmt.Errorf("%w: pull request %d of %s does not exist, or this token cannot see it "+
				"(a fine-grained token needs Pull requests (read))", ci.ErrNoSuchJob, id, full)
		}
		return nil, err
	}
	if pr.Head.Repo == nil {
		// The fork it came from is deleted: no run can be told to be its.
		// An empty list would read as "not built yet", and ErrNoSuchJob as
		// a job removed after a merge; neither is true, so say what is.
		return nil, &headGone{fmt.Sprintf("the pull request's fork was deleted, so GitHub names no head repository "+
			"its runs could be matched to (pull request %d of %s)", id, full)}
	}
	head := pr.Head.Repo.FullName
	runs, err := a.runs(ctx, owner, name, url.Values{"event": {"pull_request"}, "branch": {pr.Head.Ref}})
	if err != nil {
		return nil, err
	}
	builds := perKey(owner, name, runs, limit, func(r wireRun) (string, bool) {
		return strconv.FormatInt(r.WorkflowID, 10),
			r.Event == "pull_request" && r.HeadBranch == pr.Head.Ref && fromRepo(r, head)
	})
	for i := range builds {
		builds[i].PR = strconv.FormatInt(id, 10)
	}
	return builds, nil
}

// BranchBuilds is branch's own runs: from this repository, by no pull-request
// event, at most limit per workflow.
func (a *Adapter) BranchBuilds(ctx context.Context, repo, branch string, limit int) ([]ci.Build, error) {
	owner, name, err := a.ownerRepo(repo)
	if err != nil {
		return nil, err
	}
	runs, err := a.runs(ctx, owner, name, url.Values{"branch": {branch}})
	if err != nil {
		return nil, err
	}
	full := owner + "/" + name
	return perKey(owner, name, runs, limit, func(r wireRun) (string, bool) {
		return strconv.FormatInt(r.WorkflowID, 10),
			r.HeadBranch == branch && !isPullRequestEvent(r.Event) && fromRepo(r, full)
	}), nil
}

// Branches is the repository's branches, paged; past branchPages pages it
// refuses rather than present part of them as all.
func (a *Adapter) Branches(ctx context.Context, repo string) ([]string, error) {
	owner, name, err := a.ownerRepo(repo)
	if err != nil {
		return nil, err
	}
	p := ci.JobPath{owner, name}
	names := []string{}
	capped, err := eachPage(ctx, a, repoURL(p)+"/branches", url.Values{"per_page": {strconv.Itoa(perPage)}},
		branchPages, nil, func(pg []wireBranch) bool {
			for _, b := range pg {
				names = append(names, b.Name)
			}
			return true
		})
	if err != nil {
		return nil, missing(err, ci.ErrNoSuchJob, "repository "+shown(p))
	}
	if capped {
		return nil, fmt.Errorf("%s has more than %d branches; antler does not search part of them as though it were all -- name the branch with --branch",
			shown(p), branchPages*perPage)
	}
	return names, nil
}

// RecentPRBuilds is one request: the newest pull_request runs, at most perJob
// per (pull request, workflow). A fork's run names no pull request, so it is
// kept with none, grouped by its head repository and branch instead.
func (a *Adapter) RecentPRBuilds(ctx context.Context, repo string, perJob int) ([]ci.Build, error) {
	owner, name, err := a.ownerRepo(repo)
	if err != nil {
		return nil, err
	}
	runs, err := a.runs(ctx, owner, name, url.Values{"event": {"pull_request"}})
	if err != nil {
		return nil, err
	}
	return perKey(owner, name, runs, perJob, func(r wireRun) (string, bool) {
		wf := strconv.FormatInt(r.WorkflowID, 10)
		if r.Event != "pull_request" {
			return "", false
		}
		if len(r.PullRequests) > 0 {
			return "pr " + strconv.FormatInt(r.PullRequests[0].Number, 10) + " " + wf, true
		}
		head := ""
		if r.HeadRepository != nil {
			head = r.HeadRepository.FullName
		}
		return "head " + head + " " + r.HeadBranch + " " + wf, true
	}), nil
}

// RecentBranchBuilds is one request: the newest runs of this repository's own
// branches, by no pull-request event, at most perJob per (branch, workflow).
func (a *Adapter) RecentBranchBuilds(ctx context.Context, repo string, perJob int) ([]ci.Build, error) {
	owner, name, err := a.ownerRepo(repo)
	if err != nil {
		return nil, err
	}
	runs, err := a.runs(ctx, owner, name, url.Values{})
	if err != nil {
		return nil, err
	}
	full := owner + "/" + name
	return perKey(owner, name, runs, perJob, func(r wireRun) (string, bool) {
		return r.HeadBranch + " " + strconv.FormatInt(r.WorkflowID, 10),
			!isPullRequestEvent(r.Event) && fromRepo(r, full)
	}), nil
}

var _ ci.RepoBuilds = (*Adapter)(nil)
