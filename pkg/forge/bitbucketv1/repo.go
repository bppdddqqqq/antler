package bitbucketv1

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	bbshared "github.com/bppdddqqqq/antler/internal/bitbucket"
	"github.com/bppdddqqqq/antler/pkg/forge"
)

// Branches lists a repository's branches. This is the Python implementation's cmd_branches
// request, verbatim: limit, orderBy and details=true always, filterText and
// base only when given -- details=true is what makes the ahead/behind count,
// the latest commit and an outgoing pull request arrive at all, and this is
// the only place that asks for them, so both the text view and --json read
// the same fetch.
func (a *Adapter) Branches(ctx context.Context, repo forge.RepoRef, q forge.BranchQuery) ([]forge.Branch, error) {
	base, err := a.base(repo)
	if err != nil {
		return nil, err
	}
	query := url.Values{}
	query.Set("limit", strconv.Itoa(q.Limit))
	query.Set("orderBy", q.OrderBy)
	query.Set("details", "true")
	if q.Match != "" {
		query.Set("filterText", q.Match)
	}
	if q.Base != "" {
		query.Set("base", q.Base)
	}
	var page struct {
		Values []map[string]any `json:"values"`
	}
	if _, _, err := a.c.JSONRaw(ctx, base+"/branches", query, &page); err != nil {
		return nil, err
	}
	out := make([]forge.Branch, 0, len(page.Values))
	for _, d := range page.Values {
		out = append(out, a.decodeBranch(d))
	}
	return out, nil
}

var _ forge.BranchFinder = (*Adapter)(nil)

// branchPages bounds HasBranch's walk. Two thousand branches whose names
// contain the one asked for is past any repository this has met; reaching it
// is reported rather than read as "not pushed".
const branchPages = 20

// HasBranch answers whether the branch is on the server, satisfying
// forge.BranchFinder. filterText is a substring match, so one page of it can
// be filled by longer names containing a short one (#252); this pages until
// an exact displayId turns up or the matches run out. No details=true: the
// metadata is a plugin lookup per branch that this question does not need.
func (a *Adapter) HasBranch(ctx context.Context, repo forge.RepoRef, name string) (bool, error) {
	base, err := a.base(repo)
	if err != nil {
		return false, err
	}
	start := 0
	for n := 0; n < branchPages; n++ {
		q := url.Values{"limit": {"100"}, "filterText": {name}}
		if start > 0 {
			q.Set("start", strconv.Itoa(start))
		}
		var page struct {
			Values        []map[string]any `json:"values"`
			IsLastPage    bool             `json:"isLastPage"`
			NextPageStart *int             `json:"nextPageStart"`
		}
		if _, _, err := a.c.JSONRaw(ctx, base+"/branches", q, &page); err != nil {
			return false, err
		}
		for _, d := range page.Values {
			if str(d["displayId"]) == name {
				return true, nil
			}
		}
		// A start that does not advance would ask for the same page forever.
		if page.IsLastPage || page.NextPageStart == nil || *page.NextPageStart <= start {
			return false, nil
		}
		start = *page.NextPageStart
	}
	return false, fmt.Errorf("more than %d branches in %s contain %q; could not confirm it is on the server", branchPages*100, repo, name)
}

// decodeBranch reads a branch plus its ?details=true metadata, keyed by
// fully-qualified plugin names rather than anything stable -- branchMeta
// matches on a substring of each key for exactly that reason.
func (a *Adapter) decodeBranch(d map[string]any) forge.Branch {
	b := forge.Branch{Ref: forge.Ref{
		Display: str(d["displayId"]), ID: str(d["id"]), Default: boolOf(d["isDefault"]),
	}}
	commit, ab, outPR := branchMeta(d)
	if len(ab) > 0 {
		b.AheadBehind = &forge.AheadBehind{Ahead: int(num(ab["ahead"])), Behind: int(num(ab["behind"]))}
	}
	if len(commit) > 0 {
		b.Commit = &forge.Commit{
			ID:      str(commit["id"]),
			Display: str(commit["displayId"]),
			Author:  a.decodeUser(mapOf(commit["author"])),
			When:    epochMS(commit["authorTimestamp"]),
		}
	}
	if pr := mapOf(outPR["pullRequest"]); len(pr) > 0 {
		b.OutgoingPR = &forge.BranchPR{ID: int64(num(pr["id"])), State: normaliseState(str(pr["state"]))}
	}
	return b
}

// branchMeta pulls the useful bits out of the ?details=true blob, whose keys
// are long fully-qualified plugin names rather than anything stable.
func branchMeta(b map[string]any) (commit, aheadBehind, outPR map[string]any) {
	meta := mapOf(b["metadata"])
	for k, v := range meta {
		m := mapOf(v)
		switch {
		case strings.Contains(k, "latest-commit"):
			commit = m
		case strings.Contains(k, "ahead-behind"):
			aheadBehind = m
		case strings.Contains(k, "pull-request"):
			outPR = m
		}
	}
	return commit, aheadBehind, outPR
}

// Repos lists the repositories under a Bitbucket project. The Python implementation's
// cmd_repos sends only limit, so this matches it exactly.
func (a *Adapter) Repos(ctx context.Context, project string, limit int) ([]forge.Repo, error) {
	q := url.Values{}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	var page struct {
		Values []map[string]any `json:"values"`
	}
	if _, _, err := a.c.JSONRaw(ctx, "/rest/api/1.0/projects/"+project+"/repos", q, &page); err != nil {
		return nil, err
	}
	out := make([]forge.Repo, 0, len(page.Values))
	for _, d := range page.Values {
		slug := str(d["slug"])
		out = append(out, forge.Repo{
			Ref:  forge.ParseRepoRef(project + "/" + slug),
			Name: str(d["name"]),
			Slug: slug,
		})
	}
	return out, nil
}

// Reviewers lists the accounts this repo's reviewer groups name, each
// individually resolved against the directory. This is the Python implementation's own
// cmd_reviewers route: /settings/reviewer-groups first, exactly what the
// pre-forge internal/cli/bitbucket_reviewers.go already called (_reviewer_groups),
// then one lookup per unique login (_user), never the rich user record the
// groups response embeds -- Python discards that embedded record and asks
// the directory fresh for a reason: a group's cached copy can be stale, and
// _user_state grades the directory's own current answer, not a snapshot.
//
// A group listing this repo has none of, or that the caller lacks
// permission to read, is not an error: the Python implementation's own _reviewer_groups
// swallows exactly this into an empty result, "the endpoint needs
// permissions not everyone has, and the command is still useful without
// it" -- so this method does too.
//
// extraLogins are a local `antler` preference (a config-tagged reviewer) with
// no Bitbucket counterpart of their own -- no group, no dedicated endpoint
// -- but the Python implementation's own cmd_reviewers resolves every one of them
// individually regardless of group membership (`for n in list(tagged) +
// [group members]: people[n] = _user(n)`), so this method does too: each
// name in extraLogins gets the exact same per-login resolution a group
// member gets, deduped against the group-derived set rather than repeating
// a lookup this method already made.
func (a *Adapter) Reviewers(ctx context.Context, repo forge.RepoRef, extraLogins []string) ([]forge.User, error) {
	base, err := a.base(repo)
	if err != nil {
		return nil, err
	}
	var page struct {
		Values []struct {
			Users []map[string]any `json:"users"`
		} `json:"values"`
	}
	names := []string{}
	seen := map[string]bool{}
	add := func(n string) {
		if n == "" || seen[n] {
			return
		}
		seen[n] = true
		names = append(names, n)
	}
	if _, _, err := a.c.JSONRaw(ctx, base+"/settings/reviewer-groups", nil, &page); err == nil {
		for _, g := range page.Values {
			for _, u := range g.Users {
				add(str(u["name"]))
			}
		}
	}
	for _, n := range extraLogins {
		add(n)
	}
	out := make([]forge.User, 0, len(names))
	for _, n := range names {
		out = append(out, a.resolveUser(ctx, n))
	}
	return out, nil
}

// resolveUser is the Python implementation's _user(name) plus _user_state, folded into one
// step: the directory's own record for a login, or an answer that reports
// "not found" rather than erroring. A 404 here is not proof an account is
// dead -- some accounts the pull-request API accepts are invisible to this
// endpoint (the Python implementation's own comment names p.sample as one) -- so it comes
// back as a forge.User carrying only its Name, everything else at its zero
// value. That is the signal the CLI layer reads as "unknown" rather than
// "dead": a real Bitbucket user record, retired or not, always carries a
// DisplayName (see the recorded reviewer-groups fixture in
// tests/fixtures/replay/reviewers/), so an empty one only ever means no
// record came back at all.
func (a *Adapter) resolveUser(ctx context.Context, name string) forge.User {
	var u map[string]any
	if _, _, err := a.c.JSONRaw(ctx, "/rest/api/1.0/users/"+url.PathEscape(name), nil, &u); err != nil {
		return forge.User{Name: name}
	}
	return forge.User{
		Name:        name,
		DisplayName: str(u["displayName"]),
		Email:       str(u["emailAddress"]),
		Active:      bbshared.UserState(u) == "live",
	}
}
