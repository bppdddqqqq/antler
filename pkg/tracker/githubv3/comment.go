package githubv3

import (
	"context"
	"net/url"
	"regexp"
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
	out, _, err := a.commentPage(ctx, key, limit, 0)
	if err != nil {
		return nil, 0, err
	}
	return out, TotalUnknown, nil
}

var _ tracker.NewestCommenter = (*Adapter)(nil)

// NewestComments reads the last page, and the one before it where the last is
// not full. GitHub takes no order for an issue's comments, but the first
// page's Link header says which page is the last.
func (a *Adapter) NewestComments(ctx context.Context, key string, limit int) ([]tracker.Comment, int, error) {
	first, last, err := a.commentPage(ctx, key, limit, 0)
	if err != nil || last <= 1 {
		return first, len(first), err
	}
	end, _, err := a.commentPage(ctx, key, limit, last)
	if err != nil {
		return nil, 0, err
	}
	total := (last-1)*limit + len(end)
	if len(end) < limit {
		before := first
		if last > 2 {
			if before, _, err = a.commentPage(ctx, key, limit, last-1); err != nil {
				return nil, 0, err
			}
		}
		end = append(before, end...)
		end = end[max(0, len(end)-limit):]
	}
	return end, total, nil
}

var lastPage = regexp.MustCompile(`[?&]page=(\d+)[^>]*>; rel="last"`)

// commentPage is one page and the number of the last, 0 where this is it.
func (a *Adapter) commentPage(ctx context.Context, key string, limit, page int) ([]tracker.Comment, int, error) {
	ref, err := a.parseKey(key)
	if err != nil {
		return nil, 0, err
	}
	v := url.Values{}
	if limit > 0 {
		v.Set("per_page", strconv.Itoa(limit))
	}
	if page > 0 {
		v.Set("page", strconv.Itoa(page))
	}
	base, err := ref.base()
	if err != nil {
		return nil, 0, err
	}
	var list []wireComment
	raw, hdr, err := a.c.JSONRaw(ctx, base+"/issues/"+url.PathEscape(ref.Number)+"/comments", v, &list)
	if err != nil {
		return nil, 0, err
	}
	a.lastRaw = raw
	out := make([]tracker.Comment, 0, len(list))
	for _, w := range list {
		c := tracker.Comment{
			ID:      strconv.FormatInt(w.ID, 10),
			Created: w.CreatedAt,
			Updated: w.UpdatedAt,
			Body:    tracker.Doc{Rows: markup.MarkdownToLines(w.Body), Source: w.Body},
		}
		if u := w.User.toUser(a.source); u != nil {
			c.Author = *u
		}
		out = append(out, c)
	}
	last := 0
	if m := lastPage.FindStringSubmatch(hdr.Get("Link")); m != nil {
		last, _ = strconv.Atoi(m[1])
	}
	return out, last, nil
}
