package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/bppdddqqqq/antler/internal/ci"
	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
)

// prBuildsScanned is how many of a PR job's newest builds are searched for one
// of the PR's head. A PR pushed more than this many times since its head was
// last built reads as stale, which is the honest answer for it.
const prBuildsScanned = 5

// prBuild is one build line of `antler pr`: the build of a commit, and what is
// known of it. State says how far to trust it:
//
//	current      a finished build of the commit; Result is its verdict
//	running      a build of the commit is in progress; there is no verdict yet
//	stale        no build of the commit exists; Last is the newest build there
//	             is, of an older commit, and Result stays empty: nothing in the
//	             top-level fields is a verdict on Head
//	gone         the PR's job was removed (Jenkins does so after a merge)
//	unknown      this cannot be looked up; Reason says why
//	unavailable  the CI server could not be asked; Reason says why
type prBuild struct {
	State  string `json:"state"`
	Number int    `json:"number,omitempty"`
	Result string `json:"result,omitempty"`
	// Commit is the commit this build was of.
	Commit string `json:"commit,omitempty"`
	// Head is the commit the line is about, so a stale line names both.
	Head   string `json:"head,omitempty"`
	Stage  string `json:"stage,omitempty"`
	URL    string `json:"url,omitempty"`
	Reason string `json:"reason,omitempty"`
	// Last is the newest build when none is of Head (state "stale"): an older
	// commit's build, kept out of Result so that field only ever means a
	// verdict on Head.
	Last *prBuildLast `json:"last,omitempty"`
}

// prBuildLast is the older build a stale line names. Result is empty while it
// runs, and Running says so, so "no result" is never mistaken for "finished".
type prBuildLast struct {
	Number  int    `json:"number"`
	Result  string `json:"result,omitempty"`
	Commit  string `json:"commit,omitempty"`
	Running bool   `json:"running,omitempty"`
	URL     string `json:"url,omitempty"`
}

const prMergeCommitUnknown = "the pull request, as antler reads it, carries no merge commit, " +
	"so the merge build cannot be told from any other build of the target branch"

// prBuilds is the build line for pr's head and, for a merged one, the merge
// build. Both are nil when this organisation has no ci role or the ci source
// joins the repository to no pull-request builds: that is a configuration
// with no CI link, not a failure. Where those builds are is the source's to
// say (ci.RepoBuilds), asked from configuration before any credential is read.
// Nothing here returns an error -- a CI server that is down is an
// "unavailable" line, and one that cannot look a pull request's builds up an
// "unknown" one, because enrichment never fails a read.
func (e *Env) prBuilds(ctx context.Context, repo forge.RepoRef, pr *forge.PullRequest) (build, mergeBuild *prBuild) {
	slug := pr.Repository.Slug
	if slug == "" {
		slug = repo.String()
		slug = slug[strings.LastIndex(slug, "/")+1:]
	}
	if _, err := e.source(config.RoleCI); err != nil {
		return nil, nil
	}
	join, err := e.ciJoin()
	switch {
	case errors.Is(err, errNoRepoBuilds):
		return &prBuild{State: "unknown", Reason: render.Line(err.Error())}, nil
	case err != nil:
		return &prBuild{State: "unavailable", Reason: render.Line(err.Error())}, nil
	}
	repoArg := ciRepoArg(repo, slug)
	// Join, not PRJob: a server that keeps a pull request's builds in no
	// single job answers PRJob nil while the repository is joined.
	if j, err := join.Join(repoArg); err != nil || !j.PullRequests {
		return nil, nil
	}
	c, rb, err := e.ciRepoBuilds()
	if err != nil {
		b := &prBuild{State: "unavailable", Reason: render.Line(err.Error())}
		return b, nil
	}
	build = prHeadBuild(ctx, c, rb, repoArg, pr)
	if pr.State == "merged" {
		mergeBuild = &prBuild{State: "unknown", Reason: prMergeCommitUnknown}
	}
	return build, mergeBuild
}

// ciRepoArg is the repository a ci.RepoBuilds question names for a pull
// request of repo whose slug is slug: repo's owner or project prefix joined to
// the slug, or the slug alone when repo has none. The slug alone cannot tell
// octo-org/repo-one from other-org/repo-one, which a server keyed on the
// owner must; Jenkins keys on the last segment, which is still the slug.
func ciRepoArg(repo forge.RepoRef, slug string) string {
	s := repo.String()
	if i := strings.LastIndex(s, "/"); i >= 0 {
		return s[:i] + "/" + slug
	}
	return slug
}

// prHeadBuild is the build line for pr's head, from the builds of the pull
// request that repo's ci source reports, judged by judgeBuilds.
func prHeadBuild(ctx context.Context, c ci.CI, rb ci.RepoBuilds, repo string, pr *forge.PullRequest) *prBuild {
	head := pr.Source.Commit
	if head == "" {
		return &prBuild{State: "unknown", Reason: "the code host did not say what the pull request's head commit is"}
	}
	builds, err := rb.PRBuilds(ctx, repo, pr.ID, prBuildsScanned)
	switch {
	case errors.Is(err, ci.ErrNoSuchJob):
		switch pr.State {
		case "merged":
			return &prBuild{State: "gone", Head: head, Reason: "the PR job was removed after the merge"}
		case "declined":
			return &prBuild{State: "gone", Head: head, Reason: "the PR job was removed after the pull request was declined"}
		}
		// An open PR Jenkins has not indexed yet has simply not been built.
		return &prBuild{State: "stale", Head: head}
	case err != nil:
		return &prBuild{State: "unavailable", Head: head, Reason: render.Line(err.Error())}
	}
	return judgeBuilds(ctx, c, builds, head)
}

// judgeBuilds says how the builds (newest first) stand against commit. Of
// the builds OF that commit, each job's newest is that job's verdict, and the
// worst of those decides (judgedBuild) -- whatever newer builds of other
// commits exist. No build of it is stale, never the newest build's result.
//
// A server may keep a pull request's builds in several jobs (GitHub Actions
// runs each workflow as its own): a pull request whose lint failed while its
// tests passed has failed, whichever finished last. With one job, which is
// every pull request on Jenkins, "each job's newest" is the newest, so the
// rule is the one this function always had.
func judgeBuilds(ctx context.Context, c ci.CI, builds []ci.Build, commit string) *prBuild {
	var ofCommit []ci.Build
	for _, b := range builds {
		if b.Commit != "" && strings.EqualFold(b.Commit, commit) {
			ofCommit = append(ofCommit, b)
		}
	}
	if b, ok := judgedBuild(ofCommit); ok {
		out := &prBuild{State: "current", Number: b.Number, Commit: b.Commit, Head: commit, URL: b.URL}
		if b.Running {
			out.State = "running"
			return out
		}
		out.Result = b.Result
		if b.Result == "failure" || b.Result == "unstable" {
			out.Stage = failedStageName(ctx, c, b.Job, b.Number)
		}
		return out
	}
	out := &prBuild{State: "stale", Head: commit}
	if len(builds) > 0 {
		b := builds[0]
		out.Last = &prBuildLast{Number: b.Number, Result: b.Result, Commit: b.Commit, Running: b.Running, URL: b.URL}
		if b.Running {
			out.Last.Result = ""
		}
	}
	return out
}

// judgedBuild is the build that speaks for builds (newest first): each
// job's newest, then the worst of those by judgeRank, ties to the newer.
// false when there are none.
func judgedBuild(builds []ci.Build) (ci.Build, bool) {
	seen := map[string]bool{}
	var best ci.Build
	found := false
	for _, b := range builds {
		job := strings.Join(b.Job, "\x00")
		if seen[job] {
			continue
		}
		seen[job] = true
		if !found || judgeRank(b) > judgeRank(best) {
			best, found = b, true
		}
	}
	return best, found
}

// judgeRank orders one job's verdict from worst to best for judgedBuild:
// failure, unstable, running, aborted, success, then not_built and no result
// at all. Skipped and resultless rank BELOW success because GitHub counts a
// skipped or neutral workflow as not failing: one path-filtered workflow
// that skipped must not turn a green pull request grey. Only when nothing
// passed, failed or ran is one of them the verdict.
func judgeRank(b ci.Build) int {
	if b.Running {
		return 4
	}
	switch b.Result {
	case "failure":
		return 6
	case "unstable":
		return 5
	case "aborted":
		return 3
	case "success":
		return 2
	case "not_built":
		return 1
	}
	return 0
}

// failedStageName is the first failed stage's name, or "" when the server has
// no stage view or it cannot be read: the line is still worth printing.
func failedStageName(ctx context.Context, c ci.CI, job ci.JobPath, number int) string {
	sr, ok := c.(ci.StageReader)
	if !ok {
		return ""
	}
	stages, err := sr.Stages(ctx, job, number)
	if err != nil {
		return ""
	}
	for _, s := range stages {
		if ciStageFailed(s) {
			return s.Name
		}
	}
	return ""
}

func short7(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

// prBuildLine is the text of one build line, label being "build" or
// "merge build".
func prBuildLine(label string, b *prBuild) string {
	switch b.State {
	case "current":
		s := fmt.Sprintf("%s: %s #%d", label, render.Line(b.Result), b.Number)
		if b.Result == "" {
			s = fmt.Sprintf("%s: no result #%d", label, b.Number)
		}
		if b.Stage != "" {
			s += fmt.Sprintf(" (%s failed)", render.Line(b.Stage))
		}
		return s + prBuildURL(b)
	case "running":
		return fmt.Sprintf("%s: running #%d", label, b.Number) + prBuildURL(b)
	case "stale":
		s := fmt.Sprintf("%s: none for %s yet", label, short7(b.Head))
		if l := b.Last; l != nil {
			switch {
			case l.Running && l.Commit == "":
				s += fmt.Sprintf("; last was #%d running (revision not yet known)", l.Number)
			default:
				s += fmt.Sprintf("; last was #%d %s for %s", l.Number, ciStatus(ci.Build{Result: l.Result, Running: l.Running}), short7(l.Commit))
			}
		}
		return s
	}
	// gone, unknown, unavailable
	return fmt.Sprintf("%s: %s (%s)", label, b.State, render.Line(b.Reason))
}

func prBuildURL(b *prBuild) string {
	if b.URL == "" {
		return ""
	}
	return " " + render.Line(b.URL)
}
