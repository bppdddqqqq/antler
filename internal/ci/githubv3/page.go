package githubv3

import (
	"context"
	"net/url"
	"strconv"
	"strings"
)

// perPage is GitHub's largest page, asked for wherever a listing is walked.
const perPage = 100

// The page caps, one per call site (spec D9). A listing that would run past
// its cap is refused by name where showing a part as the whole would mislead
// (workflows, a run's jobs); a run listing is newest first, so stopping is
// only fewer of the oldest.
const (
	workflowPages = 10
	jobPages      = 10
	runPages      = 5
)

// hasNext is whether GitHub's Link header names a next page -- the code
// role's rule (pkg/forge/githubv3's hasNext).
func hasNext(link string) bool { return strings.Contains(link, `rel="next"`) }

// eachPage reads path a page at a time, decoding each into a fresh T and
// handing it to take, which answers whether to read on. It stops when take
// says so, when no next page is linked, or at maxPages; capped is true only
// in the last case with a next page still linked. q is never modified. When
// first is not nil it receives the first page's bytes, for --json-raw: a
// concatenation of pages would be a document GitHub never sent, so the code
// role's listings keep the first page too (pkg/forge/githubv3's comment.go).
func eachPage[T any](ctx context.Context, a *Adapter, path string, q url.Values, maxPages int, first *[]byte, take func(T) bool) (capped bool, err error) {
	for page := 1; ; page++ {
		pq := url.Values{}
		for k, v := range q {
			pq[k] = v
		}
		if page > 1 {
			pq.Set("page", strconv.Itoa(page))
		}
		var v T
		raw, hdr, err := a.c.JSONRaw(ctx, path, pq, &v)
		if err != nil {
			return false, rateLimited(err)
		}
		if page == 1 && first != nil {
			*first = raw
		}
		if !take(v) || !hasNext(hdr.Get("Link")) {
			return false, nil
		}
		if page >= maxPages {
			return true, nil
		}
	}
}
