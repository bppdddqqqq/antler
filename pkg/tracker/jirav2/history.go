package jirav2

import (
	"context"
	"net/url"

	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// wireHistory is one entry of an issue's embedded changelog: one save, by one
// person, which may move several fields at once.
type wireHistory struct {
	Author  *wireUser `json:"author"`
	Created string    `json:"created"`
	Items   []struct {
		Field string `json:"field"`
		// FromString/ToString are the displayed values. From/To are the
		// stored ones -- on an assignee, the account KEY (JIRAUSER...),
		// measured 2026-10-12 -- which identifies nobody to a reader and is
		// source-local besides, so only the displayed pair is modelled.
		FromString *string `json:"fromString"`
		ToString   *string `json:"toString"`
	} `json:"items"`
}

// wireChangelogIssue is GET /rest/api/2/issue/{key}?expand=changelog, decoded
// only as far as the changelog.
type wireChangelogIssue struct {
	Changelog struct {
		Total     *int          `json:"total"`
		Histories []wireHistory `json:"histories"`
	} `json:"changelog"`
}

// History reads an issue's changelog, oldest first, in one request.
//
// The expansion rather than GET .../changelog, because Data Center has no
// such endpoint: it answers 404 (measured 2026-10-12, on the deployment this
// tool ships a profile for). The expansion embeds the whole history there --
// total matched the entries returned on all 13 issues checked, up to 85 --
// and asks for one field besides, because the issue's own fields are not
// what this read is for.
//
// Cloud documents the same expansion, capped at a page it does not promise
// the size of, and is unmeasured here. The count comes from the server
// rather than len(), so a capped answer says it is one rather than reading
// as a complete history.
func (a *Adapter) History(ctx context.Context, key string) ([]tracker.Change, int, error) {
	q := url.Values{"expand": {"changelog"}, "fields": {"summary"}}
	var w wireChangelogIssue
	raw, _, err := a.c.JSONRaw(ctx, "/rest/api/2/issue/"+key, q, &w)
	if err != nil {
		return nil, 0, err
	}
	a.lastRaw = raw
	hs := w.Changelog.Histories
	out := make([]tracker.Change, 0, len(hs))
	for _, h := range hs {
		c := tracker.Change{When: h.Created}
		if u := h.Author.toUser(); u != nil {
			c.Author = *u
		}
		for _, it := range h.Items {
			c.Items = append(c.Items, tracker.ChangeItem{
				Field: it.Field,
				From:  deref(it.FromString),
				To:    deref(it.ToString),
			})
		}
		out = append(out, c)
	}
	total := len(out)
	if w.Changelog.Total != nil {
		total = *w.Changelog.Total
	}
	return out, total, nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
