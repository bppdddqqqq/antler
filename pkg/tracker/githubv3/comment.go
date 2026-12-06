package githubv3

import (
	"context"
	"net/url"
	"strconv"

	"github.com/bppdddqqqq/antler/pkg/markup"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

type wireComment struct {
	ID        int64     `json:"id"`
	Body      string    `json:"body"`
	User      *wireUser `json:"user"`
	CreatedAt string    `json:"created_at"`
	UpdatedAt string    `json:"updated_at"`
}

// Comments lists an issue's comments, oldest first.
//
// GitHub sends no count, so the total is TotalUnknown for the reason Search
// gives: len(page) is a number that looks right and understates every issue
// with more comments than fit on one page.
func (a *Adapter) Comments(ctx context.Context, key string, limit int) ([]tracker.Comment, int, error) {
	ref, err := a.parseKey(key)
	if err != nil {
		return nil, 0, err
	}
	v := url.Values{}
	if limit > 0 {
		v.Set("per_page", strconv.Itoa(limit))
	}
	base, err := ref.base()
	if err != nil {
		return nil, 0, err
	}
	var page []wireComment
	raw, _, err := a.c.JSONRaw(ctx, base+"/issues/"+url.PathEscape(ref.Number)+"/comments", v, &page)
	if err != nil {
		return nil, 0, err
	}
	a.lastRaw = raw
	out := make([]tracker.Comment, 0, len(page))
	for _, w := range page {
		c := tracker.Comment{
			ID:      strconv.FormatInt(w.ID, 10),
			Created: w.CreatedAt,
			Updated: w.UpdatedAt,
			Body:    tracker.Doc{Rows: markup.MarkdownToLines(w.Body)},
		}
		if u := w.User.toUser(a.source); u != nil {
			c.Author = *u
		}
		out = append(out, c)
	}
	return out, TotalUnknown, nil
}
