package gitlabv4

import (
	"context"
	"net/url"
	"strconv"

	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// historyPage is the one page of notes History asks for: GitLab's largest.
const historyPage = 100

// History lists an issue's SYSTEM notes, oldest first: the half of the
// activity stream Comments filters out.
//
// GitLab keeps an issue's history as bookkeeping notes -- "assigned to @x",
// "changed title from ...", "added ~label" -- so its history is a sentence
// per entry rather than a field per entry (measured on merge requests,
// 2026-10-12: "approved this merge request", "added 6 commits", "resolved all
// threads"). Each becomes a Change carrying that sentence as Text. Parsing
// the prose back into fields would be a guess at GitLab's grammar that the
// next GitLab release can break silently, which is the wrong trade for a
// history somebody reads.
//
// One page, for Comments' reason. The notes endpoint cannot filter system
// notes server-side, so the page holds the conversation too and the count
// is only known when the page came back short; a full one reports -1.
func (a *Adapter) History(ctx context.Context, key string) ([]tracker.Change, int, error) {
	r, err := a.parseKey(key)
	if err != nil {
		return nil, 0, err
	}
	q := url.Values{
		"sort": {"asc"}, "order_by": {"created_at"},
		"per_page": {strconv.Itoa(historyPage)},
	}
	var list []wireNote
	raw, _, err := a.c.JSONRaw(ctx, a.issuePath(r)+"/notes", q, &list)
	if err != nil {
		return nil, 0, a.explainRefusal(ctx, err, r.Project)
	}
	a.lastRaw = raw
	out := make([]tracker.Change, 0, len(list))
	for i := range list {
		n := &list[i]
		if !n.System {
			continue
		}
		c := tracker.Change{When: n.CreatedAt, Text: n.Body}
		if u := n.Author.toUser(); u != nil {
			c.Author = *u
		}
		out = append(out, c)
	}
	if len(list) >= historyPage {
		return out, TotalUnknown, nil
	}
	return out, len(out), nil
}
