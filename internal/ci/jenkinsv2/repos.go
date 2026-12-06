package jenkinsv2

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/bppdddqqqq/antler/internal/ci"
)

// Repo is one jenkins.repos entry: the two multibranch projects that join a
// repository to its builds, as job paths below the server root. Branches
// builds branches and commits, one child job per branch; PullRequests builds
// pull requests, one child job per pull request, named PR-<id>. Either may be
// empty.
type Repo struct {
	Branches, PullRequests string
}

// notJoined is a repository with no job of the kind asked for, in words the
// person can act on, answering errors.Is for ci.ErrNotJoined.
type notJoined struct{ msg string }

func (e *notJoined) Error() string { return e.msg }
func (e *notJoined) Unwrap() error { return ci.ErrNotJoined }

// project is a jenkins.repos job path as segments.
func project(path string) ci.JobPath {
	var p ci.JobPath
	for _, seg := range strings.Split(path, "/") {
		if seg != "" {
			p = append(p, seg)
		}
	}
	return p
}

// entry is repo's jenkins.repos entry, keyed by its slug: the code role names
// a repository "PROJECT/slug" or "slug", and jenkins.repos keys on the slug.
func (a *Adapter) entry(repo string) (Repo, bool) {
	m, ok := a.repos[repo[strings.LastIndex(repo, "/")+1:]]
	return m, ok
}

// projects is repo's two projects, branches first; nil for one its entry
// does not name.
func (a *Adapter) projects(repo string) (branches, prs ci.JobPath, err error) {
	m, ok := a.entry(repo)
	if !ok {
		return nil, nil, &notJoined{fmt.Sprintf("repo %q has no jenkins.repos entry, so there is no job to look in", repo)}
	}
	return project(m.Branches), project(m.PullRequests), nil
}

func (a *Adapter) branchProject(repo string) (ci.JobPath, error) {
	branches, _, err := a.projects(repo)
	if err == nil && len(branches) == 0 {
		err = &notJoined{fmt.Sprintf("repo %q has a jenkins.repos entry with no branches project", repo)}
	}
	return branches, err
}

func (a *Adapter) prProject(repo string) (ci.JobPath, error) {
	_, prs, err := a.projects(repo)
	if err == nil && len(prs) == 0 {
		err = &notJoined{fmt.Sprintf("repo %q has a jenkins.repos entry with no pullRequests project", repo)}
	}
	return prs, err
}

// Join reads the mapping alone, so it works on an adapter with no client.
func (a *Adapter) Join(repo string) (ci.RepoJoin, error) {
	branches, prs, err := a.projects(repo)
	if err != nil {
		return ci.RepoJoin{}, err
	}
	return ci.RepoJoin{Branches: len(branches) > 0, PullRequests: len(prs) > 0}, nil
}

// PRJob is the PR-<id> child of repo's pull-request project. It reads the
// mapping alone, so it works on an adapter with no client.
func (a *Adapter) PRJob(repo string, id int64) ci.JobPath {
	prs, err := a.prProject(repo)
	if err != nil {
		return nil
	}
	return child(prs, "PR-"+strconv.FormatInt(id, 10))
}

// BranchJob is branch's child of repo's branch project. It reads the
// mapping alone, so it works on an adapter with no client.
func (a *Adapter) BranchJob(repo, branch string) ci.JobPath {
	branches, err := a.branchProject(repo)
	if err != nil {
		return nil
	}
	return child(branches, branch)
}

// IsPRBuild is whether b's job is pull request id's PR-<id> job: on Jenkins
// a pull request's builds are exactly one job's. It reads the mapping alone.
func (a *Adapter) IsPRBuild(repo string, id int64, b ci.Build) bool {
	job := a.PRJob(repo, id)
	return job != nil && slices.Equal(b.Job, job)
}

// IsBranchBuild is whether the last segment of b's job names branch. Jenkins
// puts the branch into the job's URL, so release/1.0 is "release%2F1.0"
// there: compared as it stands, a branch with a slash in its name would never
// be found. A segment that does not unescape is compared as it stands. It
// reads b alone.
func (a *Adapter) IsBranchBuild(repo, branch string, b ci.Build) bool {
	if len(b.Job) == 0 {
		return false
	}
	seg := b.Job[len(b.Job)-1]
	if name, err := url.PathUnescape(seg); err == nil {
		seg = name
	}
	return seg == branch
}

func (a *Adapter) PRBuilds(ctx context.Context, repo string, id int64, limit int) ([]ci.Build, error) {
	job := a.PRJob(repo, id)
	if job == nil {
		_, err := a.prProject(repo)
		return nil, err
	}
	return a.Builds(ctx, job, limit)
}

func (a *Adapter) BranchBuilds(ctx context.Context, repo, branch string, limit int) ([]ci.Build, error) {
	job := a.BranchJob(repo, branch)
	if job == nil {
		_, err := a.branchProject(repo)
		return nil, err
	}
	return a.Builds(ctx, job, limit)
}

// Branches is the branch project's children, one request; their names are
// already decoded to git's spelling (decodeName).
func (a *Adapter) Branches(ctx context.Context, repo string) ([]string, error) {
	branches, err := a.branchProject(repo)
	if err != nil {
		return nil, err
	}
	kids, err := a.Jobs(ctx, branches)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(kids))
	for _, k := range kids {
		names = append(names, k.Path[len(k.Path)-1])
	}
	return names, nil
}

// RecentPRBuilds is one ChildBuilds request on the pull-request project.
func (a *Adapter) RecentPRBuilds(ctx context.Context, repo string, perJob int) ([]ci.Build, error) {
	prs, err := a.prProject(repo)
	if err != nil {
		return nil, err
	}
	return a.ChildBuilds(ctx, prs, perJob)
}

// RecentBranchBuilds is one ChildBuilds request on the branch project.
func (a *Adapter) RecentBranchBuilds(ctx context.Context, repo string, perJob int) ([]ci.Build, error) {
	branches, err := a.branchProject(repo)
	if err != nil {
		return nil, err
	}
	return a.ChildBuilds(ctx, branches, perJob)
}

var _ ci.RepoBuilds = (*Adapter)(nil)
