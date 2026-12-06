package bitbucketv1

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

// The three lookups `pr create` makes before it asks anything. They lived in
// internal/cli, reaching Bitbucket through its own client, which is why the
// command refused every other code host outright (#89). Moved here, request
// for request, so the CLI can ask for each by type assertion and a host
// without one contributes nothing -- or is refused by name -- instead.

// DefaultBranch is the repository's own default, `displayId` of
// /branches/default.
func (a *Adapter) DefaultBranch(ctx context.Context, repo forge.RepoRef) (string, error) {
	base, err := a.base(repo)
	if err != nil {
		return "", err
	}
	var d map[string]any
	if _, _, err := a.c.JSONRaw(ctx, base+"/branches/default", nil, &d); err != nil {
		return "", err
	}
	return str(d["displayId"]), nil
}

// ReviewerGroups lists /settings/reviewer-groups in the server's order.
//
// The response has been seen as a bare array and as a paged {"values": ...}
// object, and both are read -- the parse internal/cli has always done, moved
// rather than rewritten. A listing the caller may not read is an empty result
// and no error: the endpoint needs permissions not everyone has, and `pr
// create` is still useful without it.
func (a *Adapter) ReviewerGroups(ctx context.Context, repo forge.RepoRef) ([]forge.ReviewerGroup, error) {
	base, err := a.base(repo)
	if err != nil {
		return nil, err
	}
	raw, _, err := a.c.JSONRaw(ctx, base+"/settings/reviewer-groups", nil, nil)
	if err != nil {
		return nil, nil
	}
	var groups []map[string]any
	if json.Unmarshal(raw, &groups) != nil {
		groups = nil
		var obj map[string]any
		if json.Unmarshal(raw, &obj) == nil {
			vals, _ := obj["values"].([]any)
			for _, g := range vals {
				groups = append(groups, mapOf(g))
			}
		}
	}
	var out []forge.ReviewerGroup
	for _, g := range groups {
		members := []string{}
		users, _ := g["users"].([]any)
		for _, u := range users {
			members = append(members, str(mapOf(u)["name"]))
		}
		out = append(out, forge.ReviewerGroup{Name: str(g["name"]), Members: members})
	}
	return out, nil
}

// DefaultReviewers are the reviewers Bitbucket's default-reviewers plugin
// would add to a pull request from source to target. It needs the
// repository's numeric id, so it is two requests: the repository, then the
// plugin's own endpoint. Any failure is no default reviewers and no error, as
// it always was -- a pull request without them is still a pull request.
func (a *Adapter) DefaultReviewers(ctx context.Context, repo forge.RepoRef, source, target string) ([]string, error) {
	base, err := a.base(repo)
	if err != nil {
		return nil, err
	}
	var meta map[string]any
	if _, _, err := a.c.JSONRaw(ctx, base, nil, &meta); err != nil {
		return nil, nil
	}
	rid := strconv.FormatInt(int64(num(meta["id"])), 10)
	seg := repo.Segments()
	q := url.Values{}
	q.Set("sourceRepoId", rid)
	q.Set("targetRepoId", rid)
	q.Set("sourceRefId", source)
	q.Set("targetRefId", target)
	var users []map[string]any
	if _, _, err := a.c.JSONRaw(ctx,
		"/rest/default-reviewers/1.0/projects/"+seg[0]+"/repos/"+seg[1]+"/reviewers", q, &users); err != nil {
		return nil, nil
	}
	var out []string
	for _, u := range users {
		if n := str(u["name"]); n != "" {
			out = append(out, n)
		}
	}
	return out, nil
}
