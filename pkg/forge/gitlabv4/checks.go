package gitlabv4

import (
	"context"
	"fmt"
	"net/url"
	"strconv"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

// checkPage is GitLab's largest page, and checkPages how many CommitChecks
// reads before refusing (see forge.CommitChecksReader).
const (
	checkPage  = 100
	checkPages = 10
)

var (
	_ forge.CommitChecksReader = (*Adapter)(nil)
	_ forge.PRChecksReader     = (*Adapter)(nil)
)

// CommitChecks reads GET .../repository/commits/{sha}/statuses: what external
// CI servers posted against the commit AND GitLab's own pipeline jobs, which
// GitLab reports through the same list. Without `all` the server answers only
// the latest status per name (and ref), which is the reading a summary wants;
// a retried job does not count twice. X-Next-Page is GitLab's word on whether
// there is more, as in Commits.
func (a *Adapter) CommitChecks(ctx context.Context, repo forge.RepoRef, commit string) ([]forge.Check, error) {
	return a.statuses(ctx, a.base(repo), commit)
}

// statuses is CommitChecks for a project addressed by its API prefix, which
// PRChecks also needs for a project addressed by id.
//
// "Per name and ref" leaves one case that would count a job twice: the same
// commit built by a branch pipeline and a detached merge-request pipeline,
// whose refs differ. So a name seen again keeps only its newest status (the
// higher id), in the place the name first appeared.
func (a *Adapter) statuses(ctx context.Context, project, commit string) ([]forge.Check, error) {
	out := []forge.Check{}
	at := map[string]int{}       // name -> index in out
	newest := map[string]int64{} // name -> id of the status kept
	for page := 1; ; page++ {
		if page > checkPages {
			return nil, &forge.TooManyChecksError{Limit: checkPage * checkPages}
		}
		q := url.Values{"per_page": {strconv.Itoa(checkPage)}}
		if page > 1 {
			q.Set("page", strconv.Itoa(page))
		}
		var list []map[string]any
		_, hdr, err := a.c.JSONRaw(ctx, project+"/repository/commits/"+url.PathEscape(commit)+"/statuses", q, &list)
		if err != nil {
			return nil, err
		}
		for _, s := range list {
			raw := str(s["status"])
			c := forge.Check{
				Key: str(s["name"]), Name: str(s["name"]),
				State: statusState(raw), RawState: raw,
				URL: str(s["target_url"]), Description: str(s["description"]),
			}
			for _, k := range []string{"finished_at", "started_at", "created_at"} {
				if t := iso(str(s[k])); !t.IsZero() {
					c.Updated = t
					break
				}
			}
			id := int64(num(s["id"]))
			if i, seen := at[c.Key]; seen {
				if id > newest[c.Key] {
					out[i], newest[c.Key] = c, id
				}
				continue
			}
			at[c.Key], newest[c.Key] = len(out), id
			out = append(out, c)
		}
		if hdr.Get("X-Next-Page") == "" {
			break
		}
	}
	return out, nil
}

// mrPipeline is what a merge request says about where its checks run: its
// head pipeline's project and commit (empty when it has none yet), and the
// source and target projects, which differ for a fork's merge request.
type mrPipeline struct {
	project, sha   string
	source, target string
}

func pipelineKey(repo forge.RepoRef, id string) string { return repo.String() + "!" + id }

func idString(v any) string {
	if n := num(v); n > 0 {
		return strconv.FormatInt(int64(n), 10)
	}
	return ""
}

// rememberPipeline keeps what PRChecks needs from a merge request PR has
// already read, so asking for the checks costs no second read of it.
func (a *Adapter) rememberPipeline(repo forge.RepoRef, id string, d map[string]any) {
	p := mrPipeline{source: idString(d["source_project_id"]), target: idString(d["target_project_id"])}
	if hp := mapOf(d["head_pipeline"]); hp != nil {
		p.project, p.sha = idString(hp["project_id"]), str(hp["sha"])
	}
	a.pipelinesMu.Lock()
	defer a.pipelinesMu.Unlock()
	if a.pipelines == nil {
		a.pipelines = map[string]mrPipeline{}
	}
	a.pipelines[pipelineKey(repo, id)] = p
}

// PRChecks is the head commit's statuses in the target project, joined by
// those of the merge request's head pipeline when that ran somewhere else:
// on a merge commit GitLab made for a merged-results pipeline, or in a fork
// (see forge.PRChecksReader). A fork's merge request with no pipeline yet
// reads its head commit in the source project too, since that is where one
// will report. Where a name is reported in both, the pipeline's entry wins:
// it is the one GitLab judges the merge request by.
func (a *Adapter) PRChecks(ctx context.Context, repo forge.RepoRef, pr *forge.PullRequest) ([]forge.Check, error) {
	head := pr.Source.Commit
	if head == "" {
		return nil, fmt.Errorf("GitLab did not say what merge request !%d's head commit is", pr.ID)
	}
	id := strconv.FormatInt(pr.ID, 10)
	a.pipelinesMu.Lock()
	p, ok := a.pipelines[pipelineKey(repo, id)]
	a.pipelinesMu.Unlock()
	if !ok {
		if _, _, err := a.PR(ctx, repo, id, false); err != nil {
			return nil, err
		}
		a.pipelinesMu.Lock()
		p = a.pipelines[pipelineKey(repo, id)]
		a.pipelinesMu.Unlock()
	}
	own, err := a.CommitChecks(ctx, repo, head)
	if err != nil {
		return nil, err
	}
	project, sha := p.project, p.sha
	if sha == "" && p.source != "" && p.source != p.target {
		project, sha = p.source, head
	}
	if sha == "" || (sha == head && (project == "" || project == p.target)) {
		return own, nil
	}
	if project == "" {
		project = p.target
	}
	other, err := a.statuses(ctx, "/api/v4/projects/"+url.PathEscape(project), sha)
	if err != nil {
		return nil, err
	}
	out := make([]forge.Check, 0, len(other)+len(own))
	seen := map[string]bool{}
	for _, c := range other {
		if sha != head {
			c.Commit = sha
		}
		seen[c.Key] = true
		out = append(out, c)
	}
	for _, c := range own {
		if !seen[c.Key] {
			out = append(out, c)
		}
	}
	return out, nil
}

// statusState normalises a GitLab commit status, whose vocabulary is a
// pipeline job's. Everything waiting to start is pending; canceling is not
// finished but will not produce a verdict, so it reads as cancelled. manual
// is a job that runs only if a person starts it -- by default it does not
// block the pipeline -- so it reads as skipped rather than as pending work
// that is coming.
func statusState(s string) string {
	switch s {
	case "success":
		return forge.CheckSuccess
	case "failed":
		return forge.CheckFailure
	case "running":
		return forge.CheckRunning
	case "pending", "created", "waiting_for_resource", "preparing", "scheduled", "waiting_for_callback":
		return forge.CheckPending
	case "canceled", "canceling":
		return forge.CheckCancelled
	case "skipped", "manual":
		return forge.CheckSkipped
	}
	return forge.CheckUnknown
}
