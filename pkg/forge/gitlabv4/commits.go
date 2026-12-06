package gitlabv4

import (
	"context"
	"net/url"
	"strconv"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

// commitPage is the one page Commits asks for: GitLab's largest.
const commitPage = 100

// Commits lists a merge request's commits, oldest first.
//
// GET .../merge_requests/{iid}/commits answers newest first (measured on
// gitlab.com 2026-10-12), so the page is reversed. X-Next-Page is GitLab's
// own word on whether there is more; it is empty on the last page.
//
// The author is the commit's git identity, not an account: GitLab sends a
// name and an email and no login, so Name is left empty rather than filled
// with a display name that would then be read as one.
func (a *Adapter) Commits(ctx context.Context, repo forge.RepoRef, id string) ([]forge.Commit, bool, error) {
	q := url.Values{"per_page": {strconv.Itoa(commitPage)}}
	var list []map[string]any
	_, hdr, err := a.c.JSONRaw(ctx, a.base(repo)+"/merge_requests/"+id+"/commits", q, &list)
	if err != nil {
		return nil, false, err
	}
	out := make([]forge.Commit, len(list))
	for i, c := range list {
		out[len(out)-1-i] = forge.Commit{
			ID:      str(c["id"]),
			Display: str(c["short_id"]),
			Author: forge.User{
				DisplayName: str(c["author_name"]),
				Email:       str(c["author_email"]),
				Source:      a.source,
			},
			When:    iso(str(c["authored_date"])),
			Message: str(c["message"]),
		}
	}
	return out, hdr.Get("X-Next-Page") != "", nil
}
