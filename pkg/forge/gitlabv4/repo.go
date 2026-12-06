package gitlabv4

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"

	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// Branches lists a repository's branches, filtered by an optional substring
// and bounded by limit. q.Base and q.OrderBy are Bitbucket-specific controls
// (see forge.BranchQuery's own doc) that GitLab's branch list has no
// equivalent for, so both are silently ignored here.
//
// GitLab's branch object already carries its own latest commit (author,
// short id, timestamp) with no extra flag needed to ask for it, unlike
// Bitbucket's details=true -- so Commit is populated for every branch.
// GitLab has nothing analogous to Bitbucket's outgoing-pull-request-metadata
// on this endpoint (an open merge request from a branch is a separate,
// unbounded query this method does not make), so OutgoingPR is always nil,
// and AheadBehind likewise -- GitLab's branch list carries no divergence
// count at all.
func (a *Adapter) Branches(ctx context.Context, repo forge.RepoRef, q forge.BranchQuery) ([]forge.Branch, error) {
	query := url.Values{}
	if q.Match != "" {
		query.Set("search", q.Match)
	}
	if q.Limit > 0 {
		query.Set("per_page", strconv.Itoa(q.Limit))
	}
	var list []map[string]any
	if _, _, err := a.c.JSONRaw(ctx, a.base(repo)+"/repository/branches", query, &list); err != nil {
		return nil, err
	}
	out := make([]forge.Branch, 0, len(list))
	for _, d := range list {
		out = append(out, decodeBranch(d))
	}
	return out, nil
}

var _ forge.BranchFinder = (*Adapter)(nil)

// HasBranch asks for the one branch by name, satisfying forge.BranchFinder.
// `search` is a substring match capped at a page, which is what lost a short
// name among longer ones (#252); the single-branch endpoint is exact. The
// name is escaped whole, slashes included, as GitLab requires for an id
// carried in one path segment.
func (a *Adapter) HasBranch(ctx context.Context, repo forge.RepoRef, name string) (bool, error) {
	var d map[string]any
	if _, _, err := a.c.JSONRaw(ctx, a.base(repo)+"/repository/branches/"+url.PathEscape(name), nil, &d); err != nil {
		if errors.Is(err, transport.ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	return str(d["name"]) == name, nil
}

func decodeBranch(d map[string]any) forge.Branch {
	name := str(d["name"])
	b := forge.Branch{Ref: forge.Ref{
		Display: name, ID: "refs/heads/" + name, Default: boolOf(d["default"]),
	}}
	if c := mapOf(d["commit"]); len(c) > 0 {
		b.Commit = &forge.Commit{
			ID:      str(c["id"]),
			Display: str(c["short_id"]),
			Author:  forge.User{Name: str(c["author_name"]), DisplayName: str(c["author_name"]), Email: str(c["author_email"])},
			When:    iso(str(c["authored_date"])),
		}
	}
	return b
}

// Reviewers lists the accounts GitLab will let be assigned to review a
// merge request in this project: its own project-users endpoint, which
// needs no per-login lookup the way Bitbucket's reviewer groups do -- every
// entry already carries the state field a listing needs, in the one
// response.
//
// GitLab has no counterpart to Bitbucket's reviewer *groups*; a config-local
// reviewer tag, extraLogins here, is resolved the same way Bitbucket
// resolves one outside any group -- one call per login this project's own
// listing did not already cover, via resolveUser below -- so a name in
// extraLogins gets an accurate state rather than "not covered, so unknown".
func (a *Adapter) Reviewers(ctx context.Context, repo forge.RepoRef, extraLogins []string) ([]forge.User, error) {
	var list []map[string]any
	if _, _, err := a.c.JSONRaw(ctx, a.base(repo)+"/users", nil, &list); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	out := make([]forge.User, 0, len(list)+len(extraLogins))
	for _, u := range list {
		n := str(u["username"])
		seen[n] = true
		out = append(out, forge.User{
			Name:        n,
			DisplayName: str(u["name"]),
			Active:      str(u["state"]) == "active",
		})
	}
	for _, n := range extraLogins {
		if n == "" || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, a.resolveUser(ctx, n))
	}
	return out, nil
}

// resolveUser is GitLab's own per-login lookup for a name the project's own
// user listing did not already cover -- GET /api/v4/users?username=<login>,
// an exact-match global directory search that returns at most one entry. A
// login the directory will not confirm at all (an empty result, or the
// request failing) is not an error: it comes back as a forge.User carrying
// only its Name, everything else at its zero value, matching Bitbucket's
// own "not found" signal (pkg/forge/bitbucket/repo.go's resolveUser)
// so the CLI layer's "unknown" reads the same way regardless of forge.
func (a *Adapter) resolveUser(ctx context.Context, name string) forge.User {
	var list []map[string]any
	q := url.Values{}
	q.Set("username", name)
	if _, _, err := a.c.JSONRaw(ctx, "/api/v4/users", q, &list); err != nil || len(list) == 0 {
		return forge.User{Name: name}
	}
	u := list[0]
	return forge.User{
		Name:        str(u["username"]),
		DisplayName: str(u["name"]),
		Active:      str(u["state"]) == "active",
	}
}

// Repos lists the projects under a group.
//
// GitLab's /groups/:id/projects is the analogue of Bitbucket's project repo
// list, and it takes the same URL-encoded path a project id does, because a
// group can nest too.
func (a *Adapter) Repos(ctx context.Context, project string, limit int) ([]forge.Repo, error) {
	q := url.Values{}
	if limit > 0 {
		q.Set("per_page", strconv.Itoa(limit))
	}
	var list []map[string]any
	if _, _, err := a.c.JSONRaw(ctx, "/api/v4/groups/"+url.PathEscape(project)+"/projects", q, &list); err != nil {
		return nil, err
	}
	out := make([]forge.Repo, 0, len(list))
	for _, d := range list {
		out = append(out, forge.Repo{
			Ref:  forge.ParseRepoRef(str(d["path_with_namespace"])),
			Name: str(d["name"]),
			Slug: str(d["path"]),
		})
	}
	return out, nil
}

// Me is the account the token belongs to.
//
// GitLab answers this directly, unlike Bitbucket Data Center, which has no
// such endpoint and reports the login in a response header instead. Memoised
// the same way: one run is one process.
func (a *Adapter) Me(ctx context.Context) (forge.User, error) {
	a.meMu.Lock()
	defer a.meMu.Unlock()
	if a.me != nil {
		return *a.me, nil
	}
	var d map[string]any
	if _, _, err := a.c.JSONRaw(ctx, "/api/v4/user", nil, &d); err != nil {
		return forge.User{}, err
	}
	name := str(d["username"])
	if name == "" {
		return forge.User{}, fmt.Errorf("could not determine the GitLab user for this token")
	}
	// Source, because a login means nothing without the server it belongs to
	// -- the rule forge.User carries. Me is one of two places that builds a
	// User outside decodeUser, so it is one of two that has to remember.
	u := forge.User{
		Name:        name,
		DisplayName: str(d["name"]),
		Email:       str(d["email"]),
		Active:      str(d["state"]) == "active",
		Source:      a.source,
	}
	a.me = &u
	return u, nil
}

// DefaultBranch is the project's `default_branch`, which is what `pr create`
// targets when no --to is given (#89).
func (a *Adapter) DefaultBranch(ctx context.Context, repo forge.RepoRef) (string, error) {
	var d map[string]any
	if _, _, err := a.c.JSONRaw(ctx, a.base(repo), nil, &d); err != nil {
		return "", err
	}
	return str(d["default_branch"]), nil
}
