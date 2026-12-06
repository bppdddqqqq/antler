package bitbucketv1

import (
	"context"
	"net/url"
	"strconv"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

// commitPage is the one page Commits asks for. Bitbucket's own ceiling is
// higher, but a pull request past a hundred commits is one whose list nobody
// reads line by line, and the rest are a second page away.
const commitPage = 100

// Commits lists a pull request's commits, oldest first.
//
// GET .../pull-requests/{id}/commits answers newest first (measured
// 2026-10-12), so the page is reversed. isLastPage is the server's own
// answer to whether there is more.
func (a *Adapter) Commits(ctx context.Context, repo forge.RepoRef, id string) ([]forge.Commit, bool, error) {
	base, err := a.base(repo)
	if err != nil {
		return nil, false, err
	}
	q := url.Values{"limit": {strconv.Itoa(commitPage)}}
	var page struct {
		Values     []map[string]any `json:"values"`
		IsLastPage *bool            `json:"isLastPage"`
	}
	if _, _, err := a.c.JSONRaw(ctx, base+"/pull-requests/"+id+"/commits", q, &page); err != nil {
		return nil, false, err
	}
	out := make([]forge.Commit, len(page.Values))
	for i, c := range page.Values {
		out[len(out)-1-i] = forge.Commit{
			ID:      str(c["id"]),
			Display: str(c["displayId"]),
			Author:  a.decodeUser(mapOf(c["author"])),
			When:    epochMS(c["authorTimestamp"]),
			Message: str(c["message"]),
		}
	}
	more := page.IsLastPage != nil && !*page.IsLastPage
	return out, more, nil
}
