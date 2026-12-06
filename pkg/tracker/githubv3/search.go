package githubv3

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// TotalUnknown is what Search reports when the server did not say how many
// issues match. The value and the reasoning are GitLab's, reused deliberately:
// a second spelling of "we do not know" is a second thing every caller has to
// learn. GitHub's list endpoint sends no count at all -- pagination is in a
// Link header -- so this is the normal case here rather than the exception.
const TotalUnknown = -1

// DefaultProject is what a search naming no repository searches, when it is
// one: the one configured, or a refusal by name when there is none. Several
// configured is not a refusal any more (#162) -- Search then asks each of
// them -- so the answer is the first, and antler tui, which asks this at load
// through tracker.ProjectDefaulter, only needs to know it is not an error.
func (a *Adapter) DefaultProject() (string, error) {
	if len(a.repos) == 0 {
		return "", &tracker.NoDefaultProjectError{Msg: fmt.Sprintf("no repository was named and source %q has none configured", a.source)}
	}
	return a.repos[0], nil
}

var _ tracker.ProjectDefaulter = (*Adapter)(nil)

// Search lists issues.
//
// Query.Raw is GitHub's search syntax and goes to /search/issues verbatim.
// Otherwise it is one repository's listing: the one named, or with none
// named, every configured repository, merged (tracker.SearchEach).
//
// Two things about the listing are not obvious and both come from D8.2.
//
// First, every pull request is dropped. GET /issues returns them too, and
// measured against this toolchain's own repository 54 of 68 items were pull
// requests. Filtering after the fetch rather than before is forced: the list
// endpoint has no "issues only" parameter, which is exactly why the trap
// exists.
//
// Second, limit is a count of ISSUES, not of items, so the listing walks
// pages until it has that many or the server runs out (#267). It used to send
// limit as per_page and read one page, which made `-n 1` answer "showing 0"
// whenever the newest item was a pull request -- an empty list on a
// repository with open issues, and nothing saying the window was the reason.
func (a *Adapter) Search(ctx context.Context, q tracker.Query, limit int) ([]tracker.Issue, int, error) {
	if q.Raw != "" {
		return a.searchQuery(ctx, q.Raw, limit)
	}
	if !orderable(q.OrderBy) {
		return nil, 0, fmt.Errorf("GitHub cannot order issues by %q. Available: created, updated", q.OrderBy)
	}
	if q.Sprint {
		// Refused by name rather than ignored (#145). Nothing here used to
		// read the field, so --sprint sent the same request as no flag and
		// printed the whole list under a title claiming it was narrowed.
		// GitHub has milestones, not sprints, and treating one as the other
		// would be a false equivalence -- GitLab's adapter refuses the same
		// way, for the same kind of reason.
		return nil, 0, fmt.Errorf("this tracker has no sprint: GitHub has milestones, and a milestone is not a sprint")
	}
	if q.Project == "" && len(a.repos) == 0 {
		// The refusal comes before Mine's login lookup below, as
		// ProjectDefaulter promises: a search with nowhere to look sends
		// nothing, not a request whose answer it then throws away.
		_, err := a.DefaultProject()
		return nil, 0, err
	}
	if q.Mine {
		// Resolved to a login once, here, rather than sent as `@me`: the
		// per-repository listing refuses `assignee=@me` with a 422 --
		// measured on this toolchain's own repository, and only the search
		// endpoint's `assignee:@me` qualifier knows the word. Once also
		// means once for every repository a merged listing asks.
		w, err := a.me(ctx)
		if err != nil {
			return nil, 0, err
		}
		q.Mine, q.Assignee = false, w.Login
	}
	repo := q.Project
	if repo == "" && len(a.repos) > 1 {
		raws := make([][]byte, len(a.repos))
		index := map[string]int{}
		for i, r := range a.repos {
			index[r] = i
		}
		out, total, err := tracker.SearchEach(ctx, a.repos, q.OrderBy, limit,
			func(ctx context.Context, r string) ([]tracker.Issue, int, error) {
				iss, total, raw, err := a.searchRepo(ctx, q, r, limit)
				raws[index[r]] = raw
				return iss, total, err
			})
		a.lastRaw = tracker.JoinRaw(raws)
		return out, total, err
	}
	if repo == "" {
		r, err := a.DefaultProject()
		if err != nil {
			return nil, 0, err
		}
		repo = r
	}
	iss, total, raw, err := a.searchRepo(ctx, q, repo, limit)
	if err != nil {
		return nil, 0, err
	}
	a.lastRaw = raw
	return iss, total, nil
}

// ghMaxPerPage is GitHub's ceiling on per_page; anything larger is silently
// read as 100. forge/githubv3 learned it the same way.
const ghMaxPerPage = 100

// issuePageCap bounds the walk. A repository whose issues sit behind
// thousands of pull requests would otherwise cost a request per hundred of
// them to answer a listing; ten pages is a thousand items, past which the
// listing reports what it found rather than spending the host's budget.
const issuePageCap = 10

// searchRepo is one repository's listing. It returns the first page's bytes
// rather than setting lastRaw, because SearchEach calls it concurrently.
//
// The page size is always the largest GitHub allows, not limit: pull
// requests are filtered out after the fetch, so asking for `limit` items
// would need another request for every pull request among them.
func (a *Adapter) searchRepo(ctx context.Context, q tracker.Query, repo string, limit int) ([]tracker.Issue, int, []byte, error) {
	v := url.Values{"per_page": {strconv.Itoa(ghMaxPerPage)}}
	switch {
	case q.Unassigned:
		v.Set("assignee", "none")
	case q.Assignee != "":
		v.Set("assignee", q.Assignee)
	}
	if q.Status != "" {
		v.Set("state", q.Status)
	}
	// Told, because GitHub's own default is creation order: a limited
	// "newest first" listing would otherwise walk the oldest-created window
	// and drop the issue updated most recently -- the silently wrong list
	// #177 was for GitLab's merge requests. "created" and "updated" are
	// mapped, the two SearchEach can also merge by; any
	// other name is refused in Search, before any request.
	if q.OrderBy != "" {
		v.Set("sort", q.OrderBy)
		v.Set("direction", "desc")
	}
	owner, name, ok := strings.Cut(repo, "/")
	if !ok || owner == "" || name == "" {
		return nil, 0, nil, fmt.Errorf("repo %q is not addressable on GitHub, which needs exactly owner/repo", repo)
	}
	var first []byte
	out := []tracker.Issue{}
	for page := 1; page <= issuePageCap; page++ {
		v.Set("page", strconv.Itoa(page))
		var batch []wireIssue
		raw, _, err := a.c.JSONRaw(ctx, "/repos/"+owner+"/"+name+"/issues", v, &batch)
		if err != nil {
			return nil, 0, nil, a.notFound(owner+"/"+name, err)
		}
		// The first page is what --json-raw hands back, as for the pull
		// request listing: a concatenation is a document GitHub never sent.
		if page == 1 {
			first = raw
		}
		for _, w := range batch {
			if w.isPullRequest() {
				continue
			}
			out = append(out, *w.toIssue(a.source, repo))
			if limit > 0 && len(out) == limit {
				return out, TotalUnknown, first, nil
			}
		}
		if len(batch) < ghMaxPerPage {
			break // a short page is the last page: the server ran out
		}
	}
	// No total: GitHub paginates with a Link header rather than a count, so
	// reporting len(out) would print "5 matching; showing 5" on a repository
	// with hundreds. That is the number that looks right and is wrong exactly
	// when the answer matters.
	return out, TotalUnknown, first, nil
}

// wireSearch is GET /search/issues. Items are the same issue shape the list
// endpoint returns, except that they name their repository only by URL.
type wireSearch struct {
	TotalCount *int `json:"total_count"`
	Items      []struct {
		wireIssue
		RepositoryURL string `json:"repository_url"`
	} `json:"items"`
}

// searchQuery sends GitHub search syntax VERBATIM (#162), with
// advanced_search -- the default since GitHub retired the old parser, and
// stated so a server that has not changed its default answers the same way.
// Nothing here checks the query: the server's 422 ("The search query
// contains invalid syntax") is the answer.
//
// Pull requests are NOT dropped, unlike the listing above: there the endpoint
// gives no way to ask for issues alone, and here `is:issue` does, so the
// query says what it wants. Measured on this repository: the same query
// without `is:issue` counted 40 against 39 with it, the difference being the
// open pull request.
func (a *Adapter) searchQuery(ctx context.Context, query string, limit int) ([]tracker.Issue, int, error) {
	v := url.Values{"q": {query}, "advanced_search": {"true"}}
	if limit > 0 {
		v.Set("per_page", strconv.Itoa(limit))
	}
	var w wireSearch
	raw, _, err := a.c.JSONRaw(ctx, "/search/issues", v, &w)
	if err != nil {
		return nil, 0, err
	}
	a.lastRaw = raw
	out := make([]tracker.Issue, 0, len(w.Items))
	for i := range w.Items {
		it := &w.Items[i]
		repo := it.RepositoryURL
		if j := strings.Index(repo, "/repos/"); j >= 0 {
			repo = repo[j+len("/repos/"):]
		}
		out = append(out, *it.wireIssue.toIssue(a.source, repo))
	}
	total := TotalUnknown
	if w.TotalCount != nil {
		total = *w.TotalCount
	}
	return out, total, nil
}

// orderable reports whether GitHub's issues endpoint can be asked for a sort
// name. It also sorts by comment count, which is left out because SearchEach
// cannot merge several repositories by it, and a listing claiming an order
// only one of its two paths honours is the silence this refusal ends. The
// other names the CLI offers (priority, key, summary, assignee, status) have
// no GitHub counterpart; GitLab's adapter refuses the same way.
func orderable(name string) bool {
	return name == "" || name == "updated" || name == "created"
}
