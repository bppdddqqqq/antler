package gitlabv4

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"time"

	bbshared "github.com/bppdddqqqq/antler/internal/bitbucket"
	"github.com/bppdddqqqq/antler/pkg/forge"
)

// base is the project path every call hangs off.
//
// GitLab addresses a project by numeric id or by URL-encoded namespace/path,
// and namespaces nest arbitrarily -- group/subgroup/deeper/project is legal.
// The whole path is ONE path segment once encoded, which is why this escapes
// it rather than joining the parts.
func (a *Adapter) base(repo forge.RepoRef) string {
	return "/api/v4/projects/" + url.PathEscape(repo.String())
}

func (a *Adapter) PR(ctx context.Context, repo forge.RepoRef, id string, withMergeCheck bool) (*forge.PullRequest, *forge.MergeCheck, error) {
	var d map[string]any
	if _, _, err := a.c.JSONRaw(ctx, a.base(repo)+"/merge_requests/"+id, nil, &d); err != nil {
		return nil, nil, err
	}
	pr := a.decodeMR(d)
	a.rememberPipeline(repo, id, d)
	if !withMergeCheck || pr.State != "open" {
		return &pr, nil, nil
	}
	mc := forge.MergeCheck{
		CanMerge:   str(d["merge_status"]) == "can_be_merged",
		Conflicted: boolOf(d["has_conflicts"]),
		// Initialised rather than left to the append below: a mergeable MR
		// has no blockers, and that must marshal as "vetoes":[], never
		// null -- the same reason PullRequest.Reviewers is initialised in
		// decodeMR.
		Vetoes: []forge.Veto{},
	}
	// detailed_merge_status names the blocker when there is one, which is the
	// closest thing GitLab has to Bitbucket's veto list.
	if s := str(d["detailed_merge_status"]); s != "" && s != "mergeable" {
		mc.Vetoes = append(mc.Vetoes, forge.Veto{Summary: s})
	}
	return &pr, &mc, nil
}

func (a *Adapter) PRs(ctx context.Context, repo forge.RepoRef, f forge.PRFilter) ([]forge.PullRequest, error) {
	prs, _, err := a.PagedPRs(ctx, repo, f)
	return prs, err
}

var _ forge.PRPager = (*Adapter)(nil)

// PagedPRs is PRs with whether the limit stopped it, satisfying
// forge.PRPager: X-Next-Page on a fetch, or the closed pseudo-state's two
// fetches cut back to the limit.
func (a *Adapter) PagedPRs(ctx context.Context, repo forge.RepoRef, f forge.PRFilter) ([]forge.PullRequest, forge.Bound, error) {
	// Two different people, refused before the state lookup and before any
	// identity lookup: it needs nothing but the filter.
	if f.Reviewer != "" && f.ReviewerMine {
		return nil, forge.Bound{}, &forge.ConflictingReviewerFiltersError{Reviewer: f.Reviewer}
	}
	// The vocabulary is internal/bitbucket's state table, looked up rather than
	// matched name by name: a `default:` here used to read every name it did
	// not list -- including one nobody defined -- as open, and a dashboard
	// section with a misspelt state then listed open merge requests under a
	// title claiming something else (#143). An empty state is open, which is
	// what every caller that leaves it unset has always been answered.
	name := f.State
	if name == "" {
		name = "open"
	}
	st, ok := bbshared.LookupState(name)
	if !ok {
		return nil, forge.Bound{}, fmt.Errorf("unknown state %q; try one of %v", f.State, bbshared.StateNames())
	}
	// The "who" filters, every one measured against gitlab.com before it was
	// sent (#150, tests/fixtures/prfilter/cases.json): author_username and
	// reviewer_username each narrow to exactly the computed set, and together
	// they are ANDed. GitLab drops an unknown parameter silently, so the
	// spelling is load-bearing. The two "mine" filters fill the same
	// parameters from this adapter's own memoised Me() -- the way
	// tracker/gitlabv4 answers Query.Mine -- and deliberately NOT from scope=,
	// which answered an empty list rather than being ignored here but was never
	// shown to answer anything else (the per-project ISSUES endpoint ignores it).
	who := url.Values{}
	if f.AuthorMine || f.ReviewerMine {
		me, err := a.Me(ctx)
		if err != nil {
			return nil, forge.Bound{}, err
		}
		if f.AuthorMine {
			who.Set("author_username", me.Name)
		}
		if f.ReviewerMine {
			who.Set("reviewer_username", me.Name)
		}
	}
	if f.Reviewer != "" {
		who.Set("reviewer_username", f.Reviewer)
	}
	var list []map[string]any
	var err error
	more := false
	switch st.API {
	case "OPEN":
		// open, draft, draft+open, open+draft, all-open: all fetch the opened
		// set and filter drafts below, so the limit applies to the FETCH.
		list, more, err = a.fetchMRs(ctx, repo, "opened", f.Limit, who)
	case "MERGED":
		list, more, err = a.fetchMRs(ctx, repo, "merged", f.Limit, who)
	case "DECLINED":
		// GitLab's closed is the model's declined: a merged MR is `merged`,
		// never `closed`.
		list, more, err = a.fetchMRs(ctx, repo, "closed", f.Limit, who)
	case bbshared.Closed:
		// The pseudo-state is merged PLUS declined, and GitLab keeps the two
		// apart, so state=closed alone -- which is what this sent before --
		// dropped every merged MR and answered exactly what `declined` does.
		// Two fetches, merged newest-first and capped again, for the reason
		// the Bitbucket adapter gives: state=all would carry every open MR as
		// well and let a busy project's open ones crowd the limit out.
		var merged, closed []map[string]any
		var moreMerged, moreClosed bool
		if merged, moreMerged, err = a.fetchMRs(ctx, repo, "merged", f.Limit, who); err != nil {
			return nil, forge.Bound{}, err
		}
		if closed, moreClosed, err = a.fetchMRs(ctx, repo, "closed", f.Limit, who); err != nil {
			return nil, forge.Bound{}, err
		}
		more = moreMerged || moreClosed
		list = append(merged, closed...)
	case "ALL":
		list, more, err = a.fetchMRs(ctx, repo, "all", f.Limit, who)
	default:
		// Unreachable while the table holds only the API values above; a new
		// one must be mapped here deliberately, and the contract walk in
		// internal/cli fails the build until it is.
		return nil, forge.Bound{}, fmt.Errorf("state %q has no GitLab equivalent in this build", f.State)
	}
	if err != nil {
		return nil, forge.Bound{}, err
	}
	out := make([]forge.PullRequest, 0, len(list))
	for _, d := range list {
		pr := a.decodeMR(d)
		// A draft is an opened MR carrying a flag, as on Bitbucket, so the
		// filter is client-side and the fetch limit applies before it.
		if st.Draft != nil && pr.Draft != *st.Draft {
			continue
		}
		out = append(out, pr)
	}
	if st.API == bbshared.Closed {
		sort.SliceStable(out, func(i, j int) bool { return out[i].Updated.After(out[j].Updated) })
		if f.Limit > 0 && len(out) > f.Limit {
			out = out[:f.Limit]
			more = true
		}
	}
	return out, forge.Bound{Truncated: more, NewestFirst: true}, nil
}

// fetchMRs is one GET against the merge-request list in one GitLab state.
//
// It asks for the most recently UPDATED first, because the default is not
// that (#177). Measured on gitlab.com against gitlab-org/gitlab, read-only,
// 2026-09-24: with no order_by, state=merged comes back by created_at
// descending, and the most recent merge -- an MR created sixteen days earlier
// and merged that minute -- was outside a per_page=8 window, while
// order_by=updated_at&sort=desc put it first. closed behaved the same, and
// opened answered the pair in updated_at order too. Under a small -n the
// default therefore dropped the newest activity, and `closed`'s two fetches,
// merged newest-first by updated_at in PRs, sorted windows chosen by another
// clock. It is sent for every state so that one listing answers in one order,
// which is also what Bitbucket's order=NEWEST asks for.
//
// more is X-Next-Page, GitLab's word that a page follows this one.
func (a *Adapter) fetchMRs(ctx context.Context, repo forge.RepoRef, state string, limit int, who url.Values) (list []map[string]any, more bool, err error) {
	q := url.Values{}
	for k, v := range who {
		q[k] = v
	}
	q.Set("state", state)
	q.Set("order_by", "updated_at")
	q.Set("sort", "desc")
	if limit > 0 {
		q.Set("per_page", strconv.Itoa(limit))
	}
	_, hdr, err := a.c.JSONRaw(ctx, a.base(repo)+"/merge_requests", q, &list)
	if err != nil {
		return nil, false, err
	}
	return list, hdr.Get("X-Next-Page") != "", nil
}

func (a *Adapter) decodeMR(d map[string]any) forge.PullRequest {
	pr := forge.PullRequest{
		// iid, never id. An MR carries both; id is globally unique and
		// appears in no URL anyone recognises, so mapping it would be wrong
		// and wrong silently.
		ID:          int64(num(d["iid"])),
		Title:       str(d["title"]),
		Description: str(d["description"]),
		State:       normaliseState(str(d["state"])),
		Draft:       boolOf(d["draft"]),
		Author:      a.decodeUser(mapOf(d["author"])),
		// sha is the merge request's head commit, on a single read and a
		// listing alike; the commit checks are read against it.
		Source:  forge.Ref{Display: str(d["source_branch"]), Commit: str(d["sha"])},
		Target:  forge.Ref{Display: str(d["target_branch"])},
		Updated: iso(str(d["updated_at"])),
		// Initialised rather than left to the loop below: an MR with no
		// reviewers must still marshal "reviewers":[], never null.
		Reviewers: []forge.Reviewer{},
		URL:       str(d["web_url"]),
	}
	for _, raw := range sliceOf(d["reviewers"]) {
		pr.Reviewers = append(pr.Reviewers, forge.Reviewer{
			User: a.decodeUser(mapOf(raw)),
			// GitLab keeps approvals on a separate endpoint, so a reviewer
			// listed on the MR has not thereby approved it. Saying
			// "unapproved" here is honest; inferring approval would not be.
			Status: "unapproved",
		})
	}
	return pr
}

func normaliseState(s string) string {
	switch s {
	case "opened":
		return "open"
	case "merged":
		return "merged"
	case "closed":
		return "declined"
	}
	return ""
}

// decodeUser is a method so every login it decodes is stamped with the source
// it came from -- see the Bitbucket adapter's own note, and #45.
func (a *Adapter) decodeUser(u map[string]any) forge.User {
	return forge.User{
		Name:        str(u["username"]),
		DisplayName: str(u["name"]),
		Email:       str(u["public_email"]),
		Active:      str(u["state"]) == "active",
		Source:      a.source,
	}
}

func str(v any) string  { s, _ := v.(string); return s }
func boolOf(v any) bool { b, _ := v.(bool); return b }

// num reads a JSON number regardless of how the decoder produced it.
// transport.Client.JSONRaw decodes with json.Decoder.UseNumber() (so --json-raw
// output can echo an integer without a trailing ".0"), which means a number
// here arrives as json.Number rather than float64 -- this is what keeps that
// decoder choice from silently truncating every id to zero.
func num(v any) float64 {
	switch n := v.(type) {
	case json.Number:
		f, _ := n.Float64()
		return f
	case float64:
		return n
	}
	return 0
}

func mapOf(v any) map[string]any { m, _ := v.(map[string]any); return m }
func sliceOf(v any) []any        { s, _ := v.([]any); return s }

// iso reads GitLab's ISO-8601 stamps. An unparseable one becomes the zero
// time rather than 1970, so "no date" stays distinguishable from "the epoch".
func iso(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}
	}
	return t
}
