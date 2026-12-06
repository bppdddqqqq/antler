package githubv3

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"time"

	bbshared "github.com/bppdddqqqq/antler/internal/bitbucket"
	"github.com/bppdddqqqq/antler/pkg/forge"
)

type wireUser struct {
	Login string `json:"login"`
	Name  string `json:"name"`
}

func (u *wireUser) toUser(source string) forge.User {
	if u == nil {
		return forge.User{}
	}
	display := u.Name
	if display == "" {
		display = u.Login
	}
	// Source travels beside the login because a login is source-local: two
	// servers can each have a "bppdddqqqq" and they are not the same person.
	return forge.User{Name: u.Login, DisplayName: display, Source: source}
}

type wireRef struct {
	Ref string `json:"ref"`
	SHA string `json:"sha"`
}

type wirePR struct {
	Number int64  `json:"number"`
	Title  string `json:"title"`
	Body   string `json:"body"`
	State  string `json:"state"`
	Draft  bool   `json:"draft"`
	Merged bool   `json:"merged"`
	// MergedAt is what a LISTING carries. GET /pulls sends "merged": null for
	// every row -- the boolean exists only on the single-PR endpoint -- so
	// Merged alone read every merged pull request in a list as declined.
	MergedAt  *string    `json:"merged_at"`
	User      *wireUser  `json:"user"`
	Head      wireRef    `json:"head"`
	Base      wireRef    `json:"base"`
	UpdatedAt time.Time  `json:"updated_at"`
	Reviewers []wireUser `json:"requested_reviewers"`
	Mergeable *bool      `json:"mergeable"`
	// ChangedFiles is the single-PR read's count of the files it changes,
	// which the files listing cannot be past its 3,000-file cap (diff.go).
	ChangedFiles int `json:"changed_files"`
}

// state normalises GitHub's onto the model's open/merged/declined.
//
// GitHub says "open" or "closed" and carries `merged` separately, so a merged
// pull request is closed-and-merged. Reading `state` alone reports every
// merged pull request as declined, which is wrong in the direction that
// matters: it is the difference between "this shipped" and "this was rejected".
func state(w wirePR) string {
	switch {
	case w.Merged, w.MergedAt != nil && *w.MergedAt != "":
		// Either spelling: the boolean from a single-PR read, merged_at from
		// a listing. Checking one alone is wrong on the other endpoint.
		return "merged"
	case w.State == "closed":
		return "declined"
	default:
		return "open"
	}
}

func (a *Adapter) toPR(repo forge.RepoRef, w wirePR) forge.PullRequest {
	// Reviewers is initialised before the loop, never left nil: it is a
	// contract field and encoding/json marshals a nil slice as null, which is
	// a different contract than [] to anything consuming --json.
	reviewers := make([]forge.Reviewer, 0, len(w.Reviewers))
	for i := range w.Reviewers {
		reviewers = append(reviewers, forge.Reviewer{User: w.Reviewers[i].toUser(a.source)})
	}
	return forge.PullRequest{
		ID:          w.Number,
		Title:       w.Title,
		Description: w.Body,
		State:       state(w),
		Draft:       w.Draft,
		Author:      w.User.toUser(a.source),
		// Commit as well as ID: ID has carried the head sha since this
		// adapter was written, but Ref.Commit is where every caller looks
		// for it -- the commit checks are read against it.
		Source:    forge.Ref{Display: w.Head.Ref, ID: w.Head.SHA, Commit: w.Head.SHA},
		Target:    forge.Ref{Display: w.Base.Ref, ID: w.Base.SHA},
		Updated:   w.UpdatedAt,
		Reviewers: reviewers,
		URL:       a.webURL(repo, w.Number),
	}
}

func (a *Adapter) PR(ctx context.Context, repo forge.RepoRef, id string, withMergeCheck bool) (*forge.PullRequest, *forge.MergeCheck, error) {
	base, err := a.base(repo)
	if err != nil {
		return nil, nil, err
	}
	var w wirePR
	raw, _, err := a.c.JSONRaw(ctx, base+"/pulls/"+url.PathEscape(id), nil, &w)
	if err != nil {
		return nil, nil, a.notFound(repo, err)
	}
	a.lastRaw = raw
	pr := a.toPR(repo, w)
	// State as well as the flag, which is the gate Bitbucket's adapter has
	// always had. A pull request that is not open has no meaningful
	// mergeability -- GitHub returns null -- and building a MergeCheck from
	// that printed "mergeable=false" on a MERGED pull request, which reads
	// as "this cannot be merged" about something that already was.
	if !withMergeCheck || pr.State != "open" {
		return &pr, nil, nil
	}
	// `mergeable` is null while GitHub is still computing it, and null is not
	// false: reporting "cannot merge" for "not yet known" is the same class of
	// error as reading a missing total as zero.
	mc := &forge.MergeCheck{Vetoes: []forge.Veto{}}
	if w.Mergeable != nil {
		mc.CanMerge = *w.Mergeable
		mc.Conflicted = !*w.Mergeable
	} else {
		mc.Pending = true
	}
	return &pr, mc, nil
}

// ghMaxPerPage is GitHub's hard cap on per_page. Asking for more is not an
// error -- the extra is ignored -- which is what made the shortfall silent.
const ghMaxPerPage = 100

func (a *Adapter) PRs(ctx context.Context, repo forge.RepoRef, f forge.PRFilter) ([]forge.PullRequest, error) {
	prs, b, err := a.PagedPRs(ctx, repo, f)
	// Set by this call alone, for forge.ListTruncation's caller.
	a.listTruncated = b.Truncated
	return prs, err
}

var _ forge.PRPager = (*Adapter)(nil)

// PagedPRs is PRs with whether the limit stopped it, satisfying
// forge.PRPager.
func (a *Adapter) PagedPRs(ctx context.Context, repo forge.RepoRef, f forge.PRFilter) ([]forge.PullRequest, forge.Bound, error) {
	prs, truncated, err := a.listPRs(ctx, repo, f)
	return prs, forge.Bound{Truncated: truncated, NewestFirst: true}, err
}

// listPRs is the listing, and whether the limit stopped it.
func (a *Adapter) listPRs(ctx context.Context, repo forge.RepoRef, f forge.PRFilter) (out []forge.PullRequest, truncated bool, err error) {
	// Two different people, refused before the state lookup and before any
	// identity lookup: it needs nothing but the filter.
	if f.Reviewer != "" && f.ReviewerMine {
		return nil, false, &forge.ConflictingReviewerFiltersError{Reviewer: f.Reviewer}
	}
	// The vocabulary is internal/bitbucket's state table, looked up rather than
	// matched name by name. A `default:` used to send any other name to GitHub
	// verbatim -- state=draft, state=all-open -- which are not values its
	// listing documents, and nothing filtered drafts at all: `open` listed
	// them and `draft` listed everything (#144). Refused before base(), which
	// is where a request could first be spent. An empty state is open, as it
	// always has been here.
	name := f.State
	if name == "" {
		name = "open"
	}
	st, ok := bbshared.LookupState(name)
	if !ok {
		return nil, false, fmt.Errorf("unknown state %q; try one of %v", f.State, bbshared.StateNames())
	}
	// GitHub's pull-request LISTING carries no participant filter at all: a
	// ?reviewer= answers 200 and every open pull request, the silent ignore
	// itself (#150). Filtering this listing client-side is not a fallback
	// either -- after a bounded fetch it under-reports with no error, which is
	// what the author filter here did until #131. So a "who" filter takes the
	// one route that expresses it, the repository-scoped search; see search.go.
	if f.AuthorMine || f.WantsReviewer() {
		return a.searchPRs(ctx, repo, f, st)
	}
	base, err := a.base(repo)
	if err != nil {
		return nil, false, err
	}
	v := url.Values{}
	switch st.API {
	case "OPEN":
		// open, draft, draft+open, open+draft, all-open. GitHub carries a
		// draft as a field on an open pull request, as Bitbucket and GitLab
		// do, so the filter below is client-side and Limit is what to FETCH.
		v.Set("state", "open")
	case "MERGED", "DECLINED", bbshared.Closed:
		// GitHub has no "merged" list state; merged pull requests are closed
		// ones carrying a merge. Asking for closed and filtering is the only
		// way, and it is why Limit is documented as what to FETCH.
		v.Set("state", "closed")
	case "ALL":
		v.Set("state", "all")
	default:
		// Unreachable while the table holds only the API values above; a new
		// one must be mapped here deliberately, and the contract walk in
		// internal/cli fails the build until it is.
		return nil, false, fmt.Errorf("state %q has no GitHub equivalent in this build", f.State)
	}
	// GitHub CAPS per_page at 100 and ignores anything larger, silently.
	// Setting it to the whole limit and reading one page therefore made
	// `-n 300` fetch 100 -- and because the state filter below runs
	// client-side over whatever was fetched, `--state merged` answered 0 on
	// a repository that has merged pull requests, with nothing saying the
	// window was the reason. Pages are walked instead.
	perPage := f.Limit
	if perPage <= 0 || perPage > ghMaxPerPage {
		perPage = ghMaxPerPage
	}
	v.Set("per_page", strconv.Itoa(perPage))

	var wires []wirePR
	for page := 1; ; page++ {
		v.Set("page", strconv.Itoa(page))
		var batch []wirePR
		raw, _, err := a.c.JSONRaw(ctx, base+"/pulls", v, &batch)
		if err != nil {
			return nil, false, a.notFound(repo, err)
		}
		// The FIRST page is what --json-raw hands back. A concatenation
		// would be a document GitHub never sent, and the promise that flag
		// makes is the output as it was, not a reassembly -- so a paged read
		// shows the first page and says so here rather than inventing one.
		if page == 1 {
			a.lastRaw = raw
		}
		wires = append(wires, batch...)
		if len(batch) < perPage {
			break // a short page is the last page: the server ran out
		}
		if f.Limit > 0 && len(wires) >= f.Limit {
			// Stopped because the caller said so, not because the list
			// ended. A full page exactly at the limit is indistinguishable
			// from one with more behind it, so this is "there may be more"
			// -- confirming would cost a request to answer something the
			// caller can settle by raising the limit.
			truncated = true
			break
		}
	}
	if f.Limit > 0 && len(wires) > f.Limit {
		wires = wires[:f.Limit]
	}

	out = make([]forge.PullRequest, 0, len(wires))
	for _, w := range wires {
		pr := a.toPR(repo, w)
		if st.API == "MERGED" && pr.State != "merged" {
			continue
		}
		if st.API == "DECLINED" && pr.State != "declined" {
			continue
		}
		if st.Draft != nil && pr.Draft != *st.Draft {
			continue
		}
		out = append(out, pr)
	}
	return out, truncated, nil
}

func (a *Adapter) Me(ctx context.Context) (forge.User, error) {
	a.meMu.Lock()
	defer a.meMu.Unlock()
	if a.me != nil {
		return *a.me, nil
	}
	var w wireUser
	if _, _, err := a.c.JSONRaw(ctx, "/user", nil, &w); err != nil {
		return forge.User{}, err
	}
	u := w.toUser(a.source)
	a.me = &u
	return u, nil
}
