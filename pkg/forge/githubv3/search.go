package githubv3

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	bbshared "github.com/bppdddqqqq/antler/internal/bitbucket"
	"github.com/bppdddqqqq/antler/pkg/forge"
)

// wireSearch is one page of GET /search/issues.
type wireSearch struct {
	TotalCount int `json:"total_count"`
	Items      []struct {
		Number int64 `json:"number"`
	} `json:"items"`
}

// ghLogin is what a GitHub login can be: letters, digits and single hyphens.
// Checked because a login is interpolated into a search query, where a space
// or a colon would add a qualifier nobody asked for and narrow the answer to
// something else with no error.
var ghLogin = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?$`)

// searchPRs answers a "who" filter through the repository-scoped issue search,
// the one GitHub route that can express it.
//
// Measured on api.github.com before it was trusted (#150 and since,
// tests/fixtures/prfilter/cases.json): `author:<login>` and
// `review-requested:<login>` each narrow to exactly the set the unfiltered
// listing's own fields predict, and the two together are ANDed. An unknown
// qualifier is read as text and narrows to nothing rather than being dropped,
// so a misspelt one is an empty list, never every pull request.
//
// review-requested means a PENDING request: GitHub takes a reviewer off
// requested_reviewers once they submit a review, so "Review" on GitHub is
// "waiting on my review", where Bitbucket's reviewer role also keeps the pull
// requests already reviewed.
//
// The two "mine" filters fill the same qualifiers from this adapter's own
// memoised Me(), which is what the measurement covers, rather than @me.
//
// A search hit is an ISSUE: it carries no branches and no requested
// reviewers. Each one is therefore completed with the pull-request read PR
// uses, because the TUI files every listed row as that row's detail -- a pull
// request rendered from the hit alone would be one with no source branch and
// nobody reviewing it, a wrong answer that looks complete. That is a request
// per row on top of the search, bounded by Limit; a "who" filter is narrow by
// construction, which is what makes the trade acceptable.
func (a *Adapter) searchPRs(ctx context.Context, repo forge.RepoRef, f forge.PRFilter, st bbshared.State) (out []forge.PullRequest, truncated bool, err error) {
	base, err := a.base(repo)
	if err != nil {
		return nil, false, err
	}
	q := []string{"repo:" + repo.String(), "is:pr"}
	switch st.API {
	case "OPEN":
		q = append(q, "is:open")
	case "MERGED", "DECLINED", bbshared.Closed:
		// Closed, and merged-or-declined decided from each completed pull
		// request below, exactly as the listing decides it -- one reading of
		// "merged" rather than a second one in search's vocabulary.
		q = append(q, "is:closed")
	case "ALL":
	default:
		return nil, false, fmt.Errorf("state %q has no GitHub equivalent in this build", f.State)
	}
	if f.Reviewer != "" {
		if !ghLogin.MatchString(f.Reviewer) {
			return nil, false, fmt.Errorf("%q is not a GitHub login; a login is letters, digits and hyphens", f.Reviewer)
		}
		q = append(q, "review-requested:"+f.Reviewer)
	}
	if f.AuthorMine || f.ReviewerMine {
		me, err := a.Me(ctx)
		if err != nil {
			return nil, false, err
		}
		if !ghLogin.MatchString(me.Name) {
			return nil, false, fmt.Errorf("GitHub did not say which account this token belongs to (got %q from /user)", me.Name)
		}
		if f.AuthorMine {
			q = append(q, "author:"+me.Name)
		}
		if f.ReviewerMine {
			q = append(q, "review-requested:"+me.Name)
		}
	}

	perPage := f.Limit
	if perPage <= 0 || perPage > ghMaxPerPage {
		perPage = ghMaxPerPage
	}
	v := url.Values{}
	v.Set("q", strings.Join(q, " "))
	// Newest first, which is the listing's own default order, so a filtered
	// list and an unfiltered one read the same way.
	v.Set("sort", "created")
	v.Set("order", "desc")
	v.Set("per_page", strconv.Itoa(perPage))

	var numbers []int64
	for page := 1; ; page++ {
		v.Set("page", strconv.Itoa(page))
		var w wireSearch
		raw, _, err := a.c.JSONRaw(ctx, "/search/issues", v, &w)
		if err != nil {
			return nil, false, a.notFound(repo, err)
		}
		// The first page is what --json-raw hands back, for the listing's
		// reason: a concatenation would be a document GitHub never sent.
		if page == 1 {
			a.lastRaw = raw
		}
		for _, it := range w.Items {
			numbers = append(numbers, it.Number)
		}
		if f.Limit > 0 && len(numbers) >= f.Limit {
			truncated = w.TotalCount > f.Limit
			numbers = numbers[:f.Limit]
			break
		}
		if len(w.Items) < perPage || len(numbers) >= w.TotalCount {
			break
		}
	}

	out = make([]forge.PullRequest, 0, len(numbers))
	for _, n := range numbers {
		var w wirePR
		if _, _, err := a.c.JSONRaw(ctx, base+"/pulls/"+strconv.FormatInt(n, 10), nil, &w); err != nil {
			return nil, false, a.notFound(repo, err)
		}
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
