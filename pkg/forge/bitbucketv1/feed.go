package bitbucketv1

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"time"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

var _ forge.ActivityFeed = (*Adapter)(nil)

// feedPageSize is what one page of the feed asks for. It is the figure
// `pr comments` has always sent, so the first page is the same request.
const feedPageSize = 100

// feedMaxPages bounds a read that would otherwise follow nextPageStart for as
// long as the server offers one. Five thousand events is far past any pull
// request measured; reaching it is reported rather than cut silently, because
// a feed missing its oldest page would hand back a cursor that skips nothing
// and an answer that is quietly incomplete.
const feedMaxPages = 50

// Feed is every event on a pull request after since, oldest first,
// satisfying forge.ActivityFeed.
//
// It reads the whole stream, every page, on every call. Paging back only
// until an event at or before since would be cheaper and wrong: measured on
// Bitbucket Data Center (2026-10-09, nine pull requests), a reply or an edit
// is not an activity of its own but a change inside its thread's existing
// one, which keeps the thread's stamp -- so a reply to a thread older than
// the cursor sits on a page the cheap read never reaches.
//
// What the threads say happened is therefore reported as events of its own:
// a reply at its own createdDate by its author, an edit at the node's
// updatedDate (a resolution bumps a node's version but was measured not to
// move updatedDate, so this is the text changing), and a resolution at its
// resolvedDate by its resolver. Two edits to one comment between two reads
// are one event at the newer stamp, because the server keeps only that one;
// an edit is attributed to the comment's author, the only person the node
// names, though an administrator can edit one too;
// and a deleted comment is simply gone -- nothing remains to report it by.
func (a *Adapter) Feed(ctx context.Context, repo forge.RepoRef, id string, since time.Time) ([]forge.Activity, error) {
	base, err := a.base(repo)
	if err != nil {
		return nil, err
	}
	var values []map[string]any
	start := 0
	for n := 0; ; n++ {
		if n == feedMaxPages {
			return nil, fmt.Errorf("pull request %s has more than %d activities; refusing to report a feed missing its oldest", id, feedMaxPages*feedPageSize)
		}
		q := url.Values{"limit": {strconv.Itoa(feedPageSize)}}
		// The first page carries no start, so it is byte for byte the
		// request `pr comments` makes and a recording of one serves both.
		if start > 0 {
			q.Set("start", strconv.Itoa(start))
		}
		var page struct {
			Values        []map[string]any `json:"values"`
			IsLastPage    bool             `json:"isLastPage"`
			NextPageStart *int             `json:"nextPageStart"`
		}
		if _, _, err := a.c.JSONRaw(ctx, base+"/pull-requests/"+id+"/activities", q, &page); err != nil {
			return nil, err
		}
		values = append(values, page.Values...)
		// A start that does not advance would ask for the same page forever.
		if page.IsLastPage || page.NextPageStart == nil || *page.NextPageStart <= start {
			break
		}
		start = *page.NextPageStart
	}

	var out []forge.Activity
	for _, ev := range a.decodeActivities(values) {
		out = append(out, ev)
		if ev.Comment != nil {
			out = append(out, threadEvents(*ev.Comment, true)...)
		}
	}
	kept := []forge.Activity{}
	for _, ev := range out {
		if ev.When.After(since) {
			kept = append(kept, ev)
		}
	}
	// Stable, so two events in one millisecond keep the order they were
	// derived in -- the server's newest-first reversed is not available for
	// a derived event, and a stable sort is at least the same answer twice.
	sort.SliceStable(kept, func(i, j int) bool { return kept[i].When.Before(kept[j].When) })
	return kept, nil
}

// threadEvents is what a comment node and its replies say happened after
// the node was posted. top is true for the thread's own first comment, whose
// posting is already the server's activity and must not be reported twice.
func threadEvents(c forge.Comment, top bool) []forge.Activity {
	var out []forge.Activity
	if !top {
		node := c
		out = append(out, forge.Activity{When: c.Created, Actor: c.Author, Kind: "comment", CommentAction: "replied", Comment: &node})
	}
	if !c.Updated.IsZero() && c.Updated.After(c.Created) {
		node := c
		out = append(out, forge.Activity{When: c.Updated, Actor: c.Author, Kind: "comment", CommentAction: "edited", Comment: &node})
	}
	if c.ResolvedAt != nil {
		node := c
		ev := forge.Activity{When: *c.ResolvedAt, Kind: "comment", CommentAction: "resolved", Comment: &node}
		if c.Resolver != nil {
			ev.Actor = *c.Resolver
		}
		out = append(out, ev)
	}
	for _, r := range c.Replies {
		out = append(out, threadEvents(r, false)...)
	}
	return out
}
