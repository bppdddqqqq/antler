package bitbucketv1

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

// base is the repository path every call hangs off.
//
// Bitbucket Data Center addresses a repository as project/repo -- flat, and
// exactly two levels. A ref with any other shape is refused rather than
// guessed at: guessing produces a 404 naming a path the user never wrote.
func (a *Adapter) base(repo forge.RepoRef) (string, error) {
	seg := repo.Segments()
	if len(seg) != 2 {
		return "", fmt.Errorf("repo %q is not addressable on Bitbucket, which needs exactly project/repo", repo)
	}
	return "/rest/api/1.0/projects/" + seg[0] + "/repos/" + seg[1], nil
}

// prURL is the browser link.
func (a *Adapter) prURL(repo forge.RepoRef, id int64) string {
	seg := repo.Segments()
	if len(seg) != 2 {
		return ""
	}
	return fmt.Sprintf("https://%s/projects/%s/repos/%s/pull-requests/%d", a.host, seg[0], seg[1], id)
}

func (a *Adapter) PR(ctx context.Context, repo forge.RepoRef, id string, withMergeCheck bool) (*forge.PullRequest, *forge.MergeCheck, error) {
	base, err := a.base(repo)
	if err != nil {
		return nil, nil, err
	}
	var d map[string]any
	if _, _, err := a.c.JSONRaw(ctx, base+"/pull-requests/"+id, nil, &d); err != nil {
		return nil, nil, err
	}
	pr := a.decodePR(repo, d)
	if !withMergeCheck || pr.State != "open" {
		return &pr, nil, nil
	}
	var m map[string]any
	if _, _, err := a.c.JSONRaw(ctx, base+"/pull-requests/"+id+"/merge", nil, &m); err != nil {
		// The Python implementation's cmd_pr calls api() for /merge with no fallback, and
		// api() dies on a failed request -- so does the pre-port Go runPR
		// this replaces. This is a refactor and must not change that: a
		// pull request printed with no mergeable= line and exit 0 looks
		// like a successful answer, which is worse than the error it is
		// actually standing in for.
		return nil, nil, err
	}
	mc := decodeMergeCheck(m)
	return &pr, &mc, nil
}

func (a *Adapter) PRs(ctx context.Context, repo forge.RepoRef, f forge.PRFilter) ([]forge.PullRequest, error) {
	prs, b, err := a.PagedPRs(ctx, repo, f)
	// Set by this call alone: a multi-repo listing asks once per repo, and
	// the caller reads it after each (forge.ListTruncation).
	a.listTruncated = b.Truncated
	return prs, err
}

var _ forge.PRPager = (*Adapter)(nil)

// PagedPRs is PRs with whether the limit stopped it, satisfying
// forge.PRPager: a page the server called not the last, or the closed
// pseudo-state's two fetches cut back to the limit.
func (a *Adapter) PagedPRs(ctx context.Context, repo forge.RepoRef, f forge.PRFilter) ([]forge.PullRequest, forge.Bound, error) {
	// Two different people, refused before anything else -- the filter's own
	// contract, and a refusal that needs nothing but the filter must not wait
	// behind an identity lookup.
	if f.Reviewer != "" && f.ReviewerMine {
		return nil, forge.Bound{}, &forge.ConflictingReviewerFiltersError{Reviewer: f.Reviewer}
	}
	base, err := a.base(repo)
	if err != nil {
		return nil, forge.Bound{}, err
	}
	st, ok := bbshared.LookupState(f.State)
	if !ok {
		return nil, forge.Bound{}, fmt.Errorf("unknown state %q; try one of %v", f.State, bbshared.StateNames())
	}
	// AuthorMine is this adapter's own Me() -- the X-AUSERNAME header, which
	// is the only way Bitbucket Data Center says who a credential is -- fed
	// into the author pair fetchPRPage already sends. It is the request --mine
	// has always made, moved from the CLI to the adapter so the CLI no longer
	// has to know which host it is talking to.
	//
	// That pair was in daily use for a long time before it was MEASURED in
	// D7's sense; #150 compared its answer against the set computed from an
	// unfiltered listing, for the credential and for a named login, and both
	// matched (tests/fixtures/prfilter/cases.json).
	//
	// After the state check, so a refusal that needs nothing but the filter
	// does not wait behind an identity lookup. Resolved once, before either
	// fetch of the closed pseudo-state below; and Me() is memoised, so a
	// listing across several repositories asks once per process.
	//
	// The reviewer filters ride the same indexed pairs with REVIEWER as the
	// role word, and every shape was measured against a real server (#150,
	// tests/fixtures/prfilter/cases.json): a named login, the credential's own
	// login, and both pairs at once, which the server ANDs. The role word is
	// validated -- an unknown one is a 400 -- while an unknown parameter NAME
	// is silently ignored, which is why the pair's spelling is load-bearing.
	// ReviewerMine's login is this adapter's Me(), never a caller's.
	var pairs userPairs
	if f.AuthorMine || f.ReviewerMine {
		me, err := a.Me(ctx)
		if err != nil {
			return nil, forge.Bound{}, err
		}
		if f.AuthorMine {
			pairs.author = me.Name
		}
		if f.ReviewerMine {
			pairs.reviewer = me.Name
		}
	}
	if f.Reviewer != "" {
		pairs.reviewer = f.Reviewer
	}
	var raws []map[string]any
	truncated := false
	if st.API == bbshared.Closed {
		// Bitbucket has no single state naming merged+declined, and asking
		// for state=ALL and filtering client-side is not the same request:
		// ALL also carries every OPEN pull request, which can crowd a busy
		// repo's own fetch limit out before a single merged or declined one
		// is ever seen. Two fetches, each already bounded by the same limit,
		// merged newest-first and capped again, is what the Python implementation has always
		// done -- ported here rather than reinvented so the two keep
		// agreeing.
		merged, moreMerged, err := a.fetchPRPage(ctx, base, "MERGED", f.Limit, pairs)
		if err != nil {
			return nil, forge.Bound{}, err
		}
		declined, moreDeclined, err := a.fetchPRPage(ctx, base, "DECLINED", f.Limit, pairs)
		if err != nil {
			return nil, forge.Bound{}, err
		}
		truncated = moreMerged || moreDeclined
		raws = append(merged, declined...)
		sort.SliceStable(raws, func(i, j int) bool {
			return num(raws[i]["updatedDate"]) > num(raws[j]["updatedDate"])
		})
		if f.Limit > 0 && len(raws) > f.Limit {
			raws = raws[:f.Limit]
			truncated = true
		}
	} else if raws, truncated, err = a.fetchPRPage(ctx, base, st.API, f.Limit, pairs); err != nil {
		return nil, forge.Bound{}, err
	}
	out := make([]forge.PullRequest, 0, len(raws))
	for _, d := range raws {
		pr := a.decodePR(repo, d)
		// A draft is an OPEN pull request carrying a flag, not a state of its
		// own, so the filter is client-side and Limit therefore applied to the
		// FETCH above rather than to this result.
		if st.Draft != nil && pr.Draft != *st.Draft {
			continue
		}
		out = append(out, pr)
	}
	return out, forge.Bound{Truncated: truncated, NewestFirst: true}, nil
}

// userPairs is who a listing narrows to; bbshared.AddUserPairs spells it.
type userPairs struct{ author, reviewer string }

// fetchPRPage is one GET against the pull-requests list, always ordered
// newest first -- the Python implementation's _fetch_prs asks for the same order=NEWEST, and
// a query missing it is a different request that a fixture recorded against
// the real one will not answer.
func (a *Adapter) fetchPRPage(ctx context.Context, base, state string, limit int, pairs userPairs) (values []map[string]any, more bool, err error) {
	q := url.Values{}
	q.Set("state", state)
	q.Set("order", "NEWEST")
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	bbshared.AddUserPairs(q, pairs.author, pairs.reviewer)
	var page struct {
		Values []map[string]any `json:"values"`
		// A pointer: a page that does not say is not called cut.
		IsLastPage *bool `json:"isLastPage"`
	}
	if _, _, err := a.c.JSONRaw(ctx, base+"/pull-requests", q, &page); err != nil {
		return nil, false, err
	}
	// The server's own word that more exist past this page, so "the key is
	// not in the list" can be told apart from "the list stopped at -n".
	return page.Values, page.IsLastPage != nil && !*page.IsLastPage, nil
}

// ListTruncated is whether the most recent PRs call stopped short of what the
// server holds: a page it called not the last, or the closed pseudo-state's
// two fetches cut back to the limit.
func (a *Adapter) ListTruncated() bool { return a.listTruncated }

func (a *Adapter) decodePR(repo forge.RepoRef, d map[string]any) forge.PullRequest {
	pr := forge.PullRequest{
		ID:          int64(num(d["id"])),
		Title:       str(d["title"]),
		Description: str(d["description"]),
		State:       normaliseState(str(d["state"])),
		Draft:       boolOf(d["draft"]),
		Author:      a.decodeUser(mapOf(mapOf(d["author"])["user"])),
		Source:      decodeRef(mapOf(d["fromRef"])),
		Target:      decodeRef(mapOf(d["toRef"])),
		Updated:     epochMS(d["updatedDate"]),
		// Initialised rather than left to the loop below: a pull request
		// with no reviewers must still marshal "reviewers":[], never null --
		// encoding/json marshals a nil slice as null, and Reviewers carries
		// no `omitempty`.
		Reviewers: []forge.Reviewer{},
		URL:       a.prURL(repo, int64(num(d["id"]))),
		// Where the pull request LIVES, as the server names it rather than
		// as the caller happened to address it -- which is the whole point
		// of carrying it: a consumer holding only --json can build a second
		// call without being handed the flags the first one used.
		Repository: decodePRRepoID(d),
	}
	for _, raw := range sliceOf(d["reviewers"]) {
		r := mapOf(raw)
		pr.Reviewers = append(pr.Reviewers, forge.Reviewer{
			User:     a.decodeUser(mapOf(r["user"])),
			Approved: str(r["status"]) == "APPROVED",
			Status:   normaliseReviewStatus(str(r["status"])),
			// Which revision the verdict was cast against. Absent on a
			// reviewer who has not looked yet, which leaves it empty.
			LastReviewedCommit: str(r["lastReviewedCommit"]),
		})
	}
	// properties is Bitbucket's own cached side-channel, and it rides on a
	// LISTING as well as on a single pull request -- which is what makes
	// these two the only things `pr list` can say about conflicts and
	// outstanding tasks without a second request per row. Both are absent
	// when the server has not computed them, and both stay absent here.
	props := mapOf(d["properties"])
	if v, ok := props["openTaskCount"]; ok && v != nil {
		n := int(num(v))
		pr.OpenTasks = &n
	}
	pr.MergeOutcome = normaliseMergeOutcome(str(mapOf(props["mergeResult"])["outcome"]))
	return pr
}

// normaliseMergeOutcome maps Bitbucket's cached verdict onto the model's.
// Anything else -- including the empty string the absent key yields -- stays
// "": an outcome this tool does not recognise is not evidence of a clean
// merge, and inventing a fourth word nothing reads would be worse than
// saying nothing.
func normaliseMergeOutcome(s string) string {
	switch s {
	case "CLEAN":
		return "clean"
	case "CONFLICTED":
		return "conflicted"
	case "UNKNOWN":
		return "unknown"
	}
	return ""
}

// decodePRRepoID reads the pull request's own repository off TORef, not off
// fromRef. The two differ only for a fork, and there the distinction is the
// one that matters: a pull request is addressed, commented on and merged
// through the repository it targets, so a consumer handed the fork's slug
// would build a second call that 404s. fromRef is the fallback for a payload
// that did not expand toRef, which is better than answering nothing.
func decodePRRepoID(d map[string]any) forge.RepoID {
	if id := decodeRepoID(mapOf(mapOf(d["toRef"])["repository"])); id != (forge.RepoID{}) {
		return id
	}
	return decodeRepoID(mapOf(mapOf(d["fromRef"])["repository"]))
}

// decodeRepoID reads a nested repository object. A payload without one --
// every fixture predating this, and any endpoint that does not expand the
// ref -- yields the zero pair rather than a guess assembled from the
// caller's own flags.
func decodeRepoID(r map[string]any) forge.RepoID {
	return forge.RepoID{Project: str(mapOf(r["project"])["key"]), Slug: str(r["slug"])}
}

// normaliseState maps Bitbucket's vocabulary onto the model's.
func normaliseState(s string) string {
	switch s {
	case "OPEN":
		return "open"
	case "MERGED":
		return "merged"
	case "DECLINED":
		return "declined"
	}
	return ""
}

func normaliseReviewStatus(s string) string {
	switch s {
	case "APPROVED":
		return "approved"
	case "NEEDS_WORK":
		return "needs-work"
	}
	return "unapproved"
}

// decodeUser is a method so every login it decodes is stamped with the source
// it came from. A login without one is a login nobody can place: two servers
// can each have an "p.sample" and they are not the same person (#45).
func (a *Adapter) decodeUser(u map[string]any) forge.User {
	return forge.User{
		Name:        str(u["name"]),
		DisplayName: str(u["displayName"]),
		Email:       str(u["emailAddress"]),
		Active:      boolOf(u["active"]),
		Source:      a.source,
	}
}

func decodeRef(r map[string]any) forge.Ref {
	// latestCommit is the head sha for the source ref and the base for the
	// target -- the only place either is reachable, and what makes a
	// reviewer's lastReviewedCommit comparable to anything.
	return forge.Ref{Display: str(r["displayId"]), ID: str(r["id"]), Commit: str(r["latestCommit"])}
}

func decodeMergeCheck(m map[string]any) forge.MergeCheck {
	// Vetoes initialised the same way and for the same reason as
	// PullRequest.Reviewers above: a mergeable pull request has none, and
	// that must marshal as [], not null.
	mc := forge.MergeCheck{CanMerge: boolOf(m["canMerge"]), Conflicted: boolOf(m["conflicted"]), Vetoes: []forge.Veto{}}
	for _, raw := range sliceOf(m["vetoes"]) {
		v := mapOf(raw)
		mc.Vetoes = append(mc.Vetoes, forge.Veto{Summary: str(v["summaryMessage"]), Detail: str(v["detailedMessage"])})
	}
	return mc
}

// ---------- the untyped-JSON helpers, in one place ----------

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

// epochMSIfPresent is epochMS for a key whose ABSENCE is the signal --
// resolvedDate on an open comment. epochMS cannot serve: it answers the zero
// time for a missing key and for a genuine zero alike, and the caller here
// has to tell them apart.
func epochMSIfPresent(v any) (time.Time, bool) {
	if v == nil {
		return time.Time{}, false
	}
	ms := int64(num(v))
	if ms == 0 {
		return time.Time{}, false
	}
	return time.UnixMilli(ms), true
}

// epochMS reads Bitbucket's millisecond timestamps. A missing or unreadable
// stamp becomes the zero time rather than 1970, so "no date" stays
// distinguishable from "the epoch".
func epochMS(v any) time.Time {
	ms := int64(num(v))
	if ms == 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms)
}
