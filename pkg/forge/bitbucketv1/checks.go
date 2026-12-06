package bitbucketv1

import (
	"context"
	"net/url"
	"strconv"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

// checkPage is the page CommitChecks asks for, and checkPages how many it
// reads before refusing (see forge.CommitChecksReader).
const (
	checkPage  = 100
	checkPages = 10
)

var _ forge.CommitChecksReader = (*Adapter)(nil)

// CommitChecks reads the build statuses CI servers posted against a commit,
// from GET /rest/build-status/1.0/commits/{sha}.
//
// Not the repository-scoped .../repos/{r}/commits/{sha}/builds the vendored
// Data Center 10 specification also lists: measured on a Data Center server
// (2026-11-13), its GET answers 400 "Please specify a non-blank key" -- it
// reads ONE status by its key, and cannot list them. The build-status
// endpoint is keyed by the commit alone, so a commit that sits in two
// repositories (a fork) answers with what was reported in either; the repo is
// still checked, so an address Bitbucket could not take is refused the way
// every other read refuses it.
//
// The measured shape: a paged list of {state, key, name, url, description,
// dateAdded}, dateAdded in epoch milliseconds, and no updatedDate. state was
// SUCCESSFUL there; FAILED and INPROGRESS are the other two every version
// documents, and CANCELLED (unmeasured) one later versions add. Anything else
// reads as unknown, never as one of these.
func (a *Adapter) CommitChecks(ctx context.Context, repo forge.RepoRef, commit string) ([]forge.Check, error) {
	if _, err := a.base(repo); err != nil {
		return nil, err
	}
	path := "/rest/build-status/1.0/commits/" + url.PathEscape(commit)
	out := []forge.Check{}
	start := 0
	for page := 1; ; page++ {
		if page > checkPages {
			return nil, &forge.TooManyChecksError{Limit: checkPage * checkPages}
		}
		q := url.Values{"limit": {strconv.Itoa(checkPage)}}
		if start > 0 {
			q.Set("start", strconv.Itoa(start))
		}
		var p struct {
			Values        []map[string]any `json:"values"`
			IsLastPage    *bool            `json:"isLastPage"`
			NextPageStart *int             `json:"nextPageStart"`
		}
		if _, _, err := a.c.JSONRaw(ctx, path, q, &p); err != nil {
			return nil, err
		}
		for _, v := range p.Values {
			s := str(v["state"])
			c := forge.Check{
				Key: str(v["key"]), Name: str(v["name"]),
				State: buildState(s), RawState: s,
				URL: str(v["url"]), Description: str(v["description"]),
			}
			if c.Name == "" {
				c.Name = c.Key
			}
			if t, ok := epochMSIfPresent(v["dateAdded"]); ok {
				c.Updated = t
			}
			out = append(out, c)
		}
		if p.IsLastPage == nil || *p.IsLastPage || p.NextPageStart == nil {
			break
		}
		start = *p.NextPageStart
	}
	return out, nil
}

// buildState normalises a Bitbucket build status. INPROGRESS is the only
// word Bitbucket has for "no verdict yet"; it reads as running.
func buildState(s string) string {
	switch s {
	case "SUCCESSFUL":
		return forge.CheckSuccess
	case "FAILED":
		return forge.CheckFailure
	case "INPROGRESS":
		return forge.CheckRunning
	case "CANCELLED":
		return forge.CheckCancelled
	}
	return forge.CheckUnknown
}
