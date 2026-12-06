package bitbucketv1

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

// Comments lists a pull request's comment threads, replies nested under
// their parent.
//
// Bitbucket's own /activities feed is not a comment listing on its own: it
// is one entry per top-level comment ("action":"COMMENTED"), and each entry
// already carries its whole reply tree nested under comment.comments -- so
// one activity IS one thread, and decoding it is a walk over what one fetch
// returned, not a second call to assemble one.
//
// Which is why this is now the COMMENTED subset of Activities rather than a
// fetch of its own: the same response answers "what was said" and "when did
// anything last happen", and deriving one from the other is what keeps
// notif's baseline (#91) costing no extra request.
//
// limit is how many activities to read -- see forge.Code.Comments' own doc
// comment for why it is the caller's: it is the Python implementation's
// literal --limit query parameter, and the first page still asks exactly that.
func (a *Adapter) Comments(ctx context.Context, repo forge.RepoRef, id string, limit int) ([]forge.Comment, error) {
	cs, _, err := a.PagedComments(ctx, repo, id, limit)
	return cs, err
}

var _ forge.CommentPager = (*Adapter)(nil)

// PagedComments is Comments with where its walk stopped, satisfying
// forge.CommentPager. Bitbucket lists the feed newest first, so a walk the
// limit cuts is missing the OLDEST threads.
func (a *Adapter) PagedComments(ctx context.Context, repo forge.RepoRef, id string, limit int) ([]forge.Comment, forge.Bound, error) {
	values, more, err := a.activities(ctx, repo, id, limit)
	if err != nil {
		return nil, forge.Bound{}, err
	}
	return forge.CommentsOf(a.decodeActivities(values)), forge.Bound{Truncated: more, NewestFirst: true}, nil
}

// Activities is every event on a pull request, satisfying forge.ActivityReader.
//
// The order is the server's own, unsorted here: Bitbucket returns the feed
// newest first and a caller asking "when did anything last happen" takes a
// maximum rather than a first element, so imposing an order would be a
// promise this adapter cannot keep across a paged response.
func (a *Adapter) Activities(ctx context.Context, repo forge.RepoRef, id string, limit int) ([]forge.Activity, error) {
	values, _, err := a.activities(ctx, repo, id, limit)
	if err != nil {
		return nil, err
	}
	return a.decodeActivities(values), nil
}

// decodeActivities is one page's values in the model, in the server's order.
func (a *Adapter) decodeActivities(values []map[string]any) []forge.Activity {
	out := make([]forge.Activity, 0, len(values))
	for _, act := range values {
		ev := forge.Activity{
			When:  epochMS(act["createdDate"]),
			Actor: a.decodeUser(mapOf(act["user"])),
			Kind:  activityKind(str(act["action"])),
		}
		if ev.Kind == "comment" {
			c := a.decodeComment(mapOf(act["comment"]))
			if anchor, ok := act["commentAnchor"].(map[string]any); ok {
				an := decodeAnchor(anchor)
				c.Anchor = &an
			}
			ev.Comment = &c
			ev.CommentAction = strings.ToLower(str(act["commentAction"]))
		}
		if ev.Kind == "rescoped" {
			ev.Push = decodePush(act)
		}
		out = append(out, ev)
	}
	return out
}

// decodePush reads a RESCOPED activity's own fields. fromHash is the source
// branch's new head and previousFromHash its old one; toHash is the TARGET
// branch's, which a push to the source does not move, so it is not read.
// Empty slices rather than nil, so --json says [] for a push that removed
// nothing.
func decodePush(act map[string]any) *forge.Push {
	p := &forge.Push{
		From:    str(act["previousFromHash"]),
		To:      str(act["fromHash"]),
		Added:   []string{},
		Removed: []string{},
	}
	for _, c := range sliceOf(mapOf(act["added"])["commits"]) {
		p.Added = append(p.Added, str(mapOf(c)["displayId"]))
	}
	for _, c := range sliceOf(mapOf(act["removed"])["commits"]) {
		p.Removed = append(p.Removed, str(mapOf(c)["displayId"]))
	}
	return p
}

// activityKind maps Bitbucket's own action vocabulary onto the model's.
//
// REVIEWED is Bitbucket's word for a reviewer marking a pull request as
// needing work; there is no NEEDS_WORK action. An action this table has not
// met is "other" rather than dropped -- the stamp is what the baseline reads,
// and a thing that happened under an unmapped name still happened.
func activityKind(action string) string {
	switch action {
	case "COMMENTED":
		return "comment"
	case "APPROVED":
		return "approved"
	case "UNAPPROVED":
		return "unapproved"
	case "REVIEWED":
		return "needs-work"
	case "OPENED":
		return "opened"
	case "UPDATED":
		return "updated"
	case "RESCOPED":
		return "rescoped"
	case "MERGED":
		return "merged"
	case "DECLINED":
		return "declined"
	case "REOPENED":
		return "reopened"
	}
	return "other"
}

// activities is the one walk both readings above are made of: the feed,
// newest first, page after page until limit activities are in hand (every
// page when limit <= 0) or the server says the last page is. more reports
// that it stopped while the server still listed more.
//
// It used to be one page with isLastPage unread, so a pull request busier than
// the server's page lost its oldest threads with nothing to say so (D3). The
// first page is still exactly the request it always was -- limit and nothing
// else -- so a recording of one serves both; a later page asks only for what
// the limit has left. feedMaxPages bounds it as it bounds Feed, and a start
// that does not advance ends it, since it would ask for the same page forever.
func (a *Adapter) activities(ctx context.Context, repo forge.RepoRef, id string, limit int) (values []map[string]any, more bool, err error) {
	base, err := a.base(repo)
	if err != nil {
		return nil, false, err
	}
	start := 0
	for n := 0; ; n++ {
		if n == feedMaxPages {
			return values, true, nil
		}
		q := url.Values{}
		if limit > 0 {
			q.Set("limit", strconv.Itoa(limit-len(values)))
		}
		if start > 0 {
			q.Set("start", strconv.Itoa(start))
		}
		var page struct {
			Values []map[string]any `json:"values"`
			// A pointer: a page that does not say is not called cut, as
			// fetchPRPage reads it.
			IsLastPage    *bool `json:"isLastPage"`
			NextPageStart *int  `json:"nextPageStart"`
		}
		if _, _, err := a.c.JSONRaw(ctx, base+"/pull-requests/"+id+"/activities", q, &page); err != nil {
			return nil, false, err
		}
		values = append(values, page.Values...)
		more = page.IsLastPage != nil && !*page.IsLastPage
		if limit > 0 && len(values) >= limit {
			// A server that sent more than it was asked for has more too.
			more = more || len(values) > limit
			return values[:limit], more, nil
		}
		if !more || page.NextPageStart == nil || *page.NextPageStart <= start {
			return values, more, nil
		}
		start = *page.NextPageStart
	}
}

// decodeComment turns one Bitbucket comment node into forge.Comment,
// recursing into its own "comments" array for replies. Bitbucket nests a
// reply under its parent's own JSON the same way the model does -- a reply
// is not a sibling activity of its own -- so this is a direct walk rather
// than a flatten-then-re-thread.
//
// Anchor is left nil here on purpose: it is set by Activities above, only on
// the thread's own top-level Comment, never on a reply. A reply cannot carry
// an anchor of its own to begin with -- cmd_pr_comment's --reply and --file
// are mutually exclusive because a reply always inherits its parent's
// anchor (internal/cli/write_pr_comment.go) -- so there is nothing on a
// reply node to decode.
func (a *Adapter) decodeComment(cm map[string]any) forge.Comment {
	c := forge.Comment{
		ID:     int64(num(cm["id"])),
		Text:   str(cm["text"]),
		Author: a.decodeUser(mapOf(cm["author"])),
		// A Bitbucket comment's own two stamps. updatedDate used to be
		// dropped here on the reasoning that a thread has no need of it the
		// way pr.go's PullRequest does for sort order -- but nothing else in
		// the payload says a comment's text changed after it was posted, so
		// a consumer could not tell an edited comment from the one that was
		// written. Bitbucket sends it equal to createdDate for a comment
		// nobody edited, so it is never absent and needs no pointer.
		Created: epochMS(cm["createdDate"]),
		Updated: epochMS(cm["updatedDate"]),
		// A thread resolves as a whole (threadResolved, on the top comment)
		// or one node carries state RESOLVED directly -- the Python implementation's own
		// text walk checks both on every node, so this does too.
		Resolved: boolOf(cm["threadResolved"]) || str(cm["state"]) == "RESOLVED",
		Severity: normaliseSeverity(str(cm["severity"])),
	}
	// Who closed the thread and when. Both keys are absent on an open
	// comment, and both stay nil for it -- a zero User and the epoch would
	// read as a real resolution by nobody.
	if r, ok := cm["resolver"].(map[string]any); ok {
		u := a.decodeUser(r)
		c.Resolver = &u
	}
	if t, ok := epochMSIfPresent(cm["resolvedDate"]); ok {
		c.ResolvedAt = &t
	}
	for _, raw := range sliceOf(cm["comments"]) {
		c.Replies = append(c.Replies, a.decodeComment(mapOf(raw)))
	}
	return c
}

// normaliseSeverity maps Bitbucket's vocabulary onto the model's. NORMAL
// carries no marker anywhere in the text view -- the Python implementation's own walk only
// ever special-cases BLOCKER -- so it normalises to "" rather than to a
// second word nothing reads.
func normaliseSeverity(s string) string {
	if s == "BLOCKER" {
		return "blocker"
	}
	return ""
}

// decodeAnchor turns a Bitbucket commentAnchor into forge.Anchor. Orphaned
// carries straight through unchanged: it is the server's own admission that
// a bad anchor was accepted rather than rejected, and it is the ONLY place
// that admission is visible at all -- see forge.Anchor's own doc comment.
//
// LineTo stays 0: Bitbucket's activities feed never echoes a range's start,
// only its end (multilineMarker is a write-only field the Python implementation sends on
// POST, never one this GET endpoint returns), so there is nothing here to
// read a range out of. P1 reads anchors; it does not reconstruct a write
// one from what the server hands back.
func decodeAnchor(anchor map[string]any) forge.Anchor {
	a := forge.Anchor{
		File:     str(anchor["path"]),
		LineType: normaliseAnchorLineType(str(anchor["lineType"])),
		Side:     normaliseAnchorSide(str(anchor["fileType"])),
		Orphaned: boolOf(anchor["orphaned"]),
	}
	// A comment on the FILE carries no `line` key at all, and the absence is
	// the whole signal (#87): reading it as 0 named a line that does not
	// exist, in the text view and in --json alike. Presence is tested rather
	// than the value, because a line number the server did send is never
	// this tool's to second-guess.
	if v, ok := anchor["line"]; ok && v != nil {
		n := int(num(v))
		a.Line = &n
	}
	return a
}

// normaliseAnchorLineType wraps diff.go's normaliseLineType for the anchor
// case, where its fallthrough is wrong: normaliseLineType was written for a
// diff LINE, where the server always sends one of three values, so treating
// anything unrecognised as CONTEXT is safe there. A commentAnchor's own
// lineType can be genuinely ABSENT (the Python implementation's own text view printed `[]`
// for that, from `str(t.anchor["lineType"])` on a missing key), and
// reusing normaliseLineType unwrapped would turn that absence into a false
// "context" -- printed as the very real-looking `[CONTEXT]`. Absent has to
// stay distinguishable from a real value the same way jira_field_id's
// None does (the Python implementation's own architecture note): "" here means "the
// server said nothing", not "the server said CONTEXT".
func normaliseAnchorLineType(s string) string {
	if s == "" {
		return ""
	}
	return normaliseLineType(s)
}

// normaliseAnchorSide maps Bitbucket's fileType (TO/FROM) onto the model's
// source/destination -- the same pairing internal/cli/anchor.go's
// lineTypeSide encodes for the write path, read in the other direction.
func normaliseAnchorSide(fileType string) string {
	if fileType == "FROM" {
		return "source"
	}
	return "destination"
}

// Comment is one comment by id, with its own state rather than its thread's.
//
// decodeComment ORs threadResolved into Resolved, which is what a listing
// wants: a node in a resolved thread reads as resolved there. This caller
// needs the opposite -- see forge.Code's own doc comment -- so the node's
// state is put back afterwards rather than by a second decoder that would
// drift from the first.
func (a *Adapter) Comment(ctx context.Context, repo forge.RepoRef, prID string, commentID int64) (*forge.Comment, error) {
	base, err := a.base(repo)
	if err != nil {
		return nil, err
	}
	var d map[string]any
	path := fmt.Sprintf("%s/pull-requests/%s/comments/%d", base, prID, commentID)
	if _, _, err := a.c.JSONRaw(ctx, path, nil, &d); err != nil {
		return nil, err
	}
	c := a.decodeComment(d)
	c.Resolved = str(d["state"]) == "RESOLVED"
	return &c, nil
}
