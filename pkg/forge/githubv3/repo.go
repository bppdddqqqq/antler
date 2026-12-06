package githubv3

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

type wireBranch struct {
	Name   string `json:"name"`
	Commit struct {
		SHA string `json:"sha"`
	} `json:"commit"`
}

// Branches lists a repository's branches.
//
// GitHub's branch listing carries no ahead/behind and no outgoing pull
// request. Both are optional on the model and stay nil rather than being
// computed here: ahead/behind is a compare request per branch, which turns one
// listing into fifty, and the model's own omitempty says absent rather than
// zero. Zero would read as "in step with the base", which is a different and
// wrong claim.
func (a *Adapter) Branches(ctx context.Context, repo forge.RepoRef, q forge.BranchQuery) ([]forge.Branch, error) {
	base, err := a.base(repo)
	if err != nil {
		return nil, err
	}
	v := url.Values{}
	if q.Limit > 0 {
		v.Set("per_page", strconv.Itoa(q.Limit))
	}
	var page []wireBranch
	raw, _, err := a.c.JSONRaw(ctx, base+"/branches", v, &page)
	if err != nil {
		return nil, err
	}
	a.lastRaw = raw
	// The default branch is a repository property rather than a branch one, so
	// it takes a second read. Without it every branch reports Default false,
	// which is a claim rather than an absence.
	def := a.defaultBranch(ctx, base)
	out := make([]forge.Branch, 0, len(page))
	for _, w := range page {
		if q.Match != "" && !contains(w.Name, q.Match) {
			continue
		}
		out = append(out, forge.Branch{
			Ref: forge.Ref{Display: w.Name, ID: w.Commit.SHA, Default: w.Name == def},
		})
	}
	return out, nil
}

var _ forge.BranchFinder = (*Adapter)(nil)

// HasBranch asks for the one branch by name, satisfying forge.BranchFinder.
// The listing has no server-side filter, so finding a branch there means
// reading every page; GET /branches/{name} is one request whatever the
// repository holds. Each segment is escaped and the slashes kept, because a
// branch name's slashes are part of the path GitHub reads.
func (a *Adapter) HasBranch(ctx context.Context, repo forge.RepoRef, name string) (bool, error) {
	base, err := a.base(repo)
	if err != nil {
		return false, err
	}
	seg := strings.Split(name, "/")
	for i := range seg {
		seg[i] = url.PathEscape(seg[i])
	}
	var w wireBranch
	if _, _, err := a.c.JSONRaw(ctx, base+"/branches/"+strings.Join(seg, "/"), nil, &w); err != nil {
		if errors.Is(err, transport.ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	return w.Name == name, nil
}

func contains(s, sub string) bool {
	return sub == "" || len(sub) <= len(s) && (func() bool {
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				return true
			}
		}
		return false
	})()
}

func (a *Adapter) defaultBranch(ctx context.Context, base string) string {
	var d struct {
		DefaultBranch string `json:"default_branch"`
	}
	if _, _, err := a.c.JSONRaw(ctx, base, nil, &d); err != nil {
		// A failure here costs a `default` marker, never the listing itself:
		// bookkeeping must not fail a read.
		return ""
	}
	return d.DefaultBranch
}

type wireRepo struct {
	Name     string `json:"name"`
	FullName string `json:"full_name"`
}

// Repos lists an owner's repositories. `project` is the owner -- a user or an
// organisation -- which is the nearest thing GitHub has to Bitbucket's project
// and GitLab's group.
//
// Which endpoint answers depends on who the owner is (#269), because
// /users/{owner}/repos lists only PUBLIC repositories whatever the credential
// can see -- the credential's own account listed without its private ones,
// which is a listing that looks complete and is not:
//
//   - the credential's own account: /user/repos?affiliation=owner, the one
//     listing that shows its private repositories;
//   - an organisation: /orgs/{org}/repos, which includes the private ones the
//     credential can read;
//   - anybody else: /users/{owner}/repos, since no endpoint shows another
//     person's private repositories by owner.
//
// That costs up to two reads before the listing -- Me is memoised, and the
// owner's type is one small request -- which is the price of an answer that
// is not silently short.
func (a *Adapter) Repos(ctx context.Context, project string, limit int) ([]forge.Repo, error) {
	if project == "" {
		// Refused by name, the way an issue listing with no project is
		// (#83). It used to interpolate the empty string and print the
		// server's 404 for /users//repos.
		return nil, fmt.Errorf("repos needs an owner: none is configured for the code role, and --project was not passed.\n" +
			"  pass --project <owner>, a GitHub user or organisation")
	}
	path, v, err := a.reposListing(ctx, project)
	if err != nil {
		return nil, err
	}
	if limit > 0 {
		v.Set("per_page", strconv.Itoa(limit))
	}
	var page []wireRepo
	raw, _, err := a.c.JSONRaw(ctx, path, v, &page)
	if err != nil {
		return nil, err
	}
	a.lastRaw = raw
	out := make([]forge.Repo, 0, len(page))
	for _, w := range page {
		out = append(out, forge.Repo{
			Ref:  forge.ParseRepoRef(w.FullName),
			Name: w.Name,
			Slug: w.Name,
		})
	}
	return out, nil
}

// reposListing picks the endpoint Repos reads, as its doc comment describes.
func (a *Adapter) reposListing(ctx context.Context, owner string) (string, url.Values, error) {
	if me, err := a.Me(ctx); err == nil && strings.EqualFold(me.Name, owner) {
		return "/user/repos", url.Values{"affiliation": {"owner"}}, nil
	}
	var w struct {
		Type string `json:"type"`
	}
	if _, _, err := a.c.JSONRaw(ctx, "/users/"+url.PathEscape(owner), nil, &w); err != nil {
		return "", nil, err
	}
	if w.Type == "Organization" {
		return "/orgs/" + url.PathEscape(owner) + "/repos", url.Values{}, nil
	}
	return "/users/" + url.PathEscape(owner) + "/repos", url.Values{}, nil
}

// collaboratorPages bounds Reviewers' walk: two thousand collaborators is past
// any repository this has met, and reaching it is refused rather than answered
// with the part that was read.
const collaboratorPages = 20

// Reviewers lists who could review, which on GitHub is who can be requested:
// the repository's collaborators. extraLogins are confirmed against the user
// directory so a login nobody recognises is reported rather than silently
// dropped -- the same contract bitbucketv1.Reviewers keeps.
//
// Every page of collaborators is read. It was the first page alone, thirty
// with no per_page, so a larger repository's candidates were cut with nothing
// to say so (D7); Reviewers has no way to say a list is partial, so a listing
// past collaboratorPages is an error.
func (a *Adapter) Reviewers(ctx context.Context, repo forge.RepoRef, extraLogins []string) ([]forge.User, error) {
	base, err := a.base(repo)
	if err != nil {
		return nil, err
	}
	var all []wireUser
	for page := 1; ; page++ {
		if page > collaboratorPages {
			return nil, fmt.Errorf("%s has more than %d collaborators; refusing to list the reviewer candidates in part",
				repo, collaboratorPages*ghMaxPerPage)
		}
		v := url.Values{"per_page": {strconv.Itoa(ghMaxPerPage)}}
		if page > 1 {
			v.Set("page", strconv.Itoa(page))
		}
		var batch []wireUser
		raw, hdr, err := a.c.JSONRaw(ctx, base+"/collaborators", v, &batch)
		if err != nil {
			return nil, err
		}
		// The first page, for --json-raw, for the listing's reason (pr.go).
		if page == 1 {
			a.lastRaw = raw
		}
		all = append(all, batch...)
		if !hasNext(hdr.Get("Link")) {
			break
		}
	}
	seen := map[string]bool{}
	out := make([]forge.User, 0, len(all))
	for i := range all {
		u := all[i].toUser(a.source)
		seen[u.Name] = true
		out = append(out, u)
	}
	for _, login := range extraLogins {
		if seen[login] {
			continue
		}
		var w wireUser
		if _, _, err := a.c.JSONRaw(ctx, "/users/"+url.PathEscape(login), nil, &w); err != nil {
			// Found-and-dead versus the directory refusing to confirm at all
			// is a distinction the caller renders; an empty DisplayName is how
			// it travels, exactly as it does for Bitbucket.
			out = append(out, forge.User{Name: login, Source: a.source})
			continue
		}
		out = append(out, w.toUser(a.source))
	}
	return out, nil
}

// DefaultBranch is the repository's `default_branch`, which is what `pr
// create` targets when no --to is given (#89).
func (a *Adapter) DefaultBranch(ctx context.Context, repo forge.RepoRef) (string, error) {
	base, err := a.base(repo)
	if err != nil {
		return "", err
	}
	var w struct {
		DefaultBranch string `json:"default_branch"`
	}
	if _, _, err := a.c.JSONRaw(ctx, base, nil, &w); err != nil {
		return "", a.notFound(repo, err)
	}
	return w.DefaultBranch, nil
}
