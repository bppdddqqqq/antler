package githubv3

import (
	"context"
	"net/url"
	"strconv"
	"time"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

type wireComment struct {
	ID        int64     `json:"id"`
	Body      string    `json:"body"`
	User      *wireUser `json:"user"`
	CreatedAt time.Time `json:"created_at"`
	// The review-comment fields. They are absent on a conversation comment,
	// which is how the two are told apart without a second request.
	Path      string `json:"path"`
	Line      int    `json:"line"`
	StartLine int    `json:"start_line"`
	Side      string `json:"side"`
	InReplyTo int64  `json:"in_reply_to_id"`
}

// Comments lists a pull request's comments: the conversation and the review
// comments, in that order.
//
// They are two endpoints because GitHub models them as two things -- a pull
// request is an issue underneath, so its conversation lives on /issues/{n}
// while anything anchored to a line lives on /pulls/{n}. Merging them here is
// what lets `antler pr comments` show a reviewer everything that was said,
// which is the question being asked.
func (a *Adapter) Comments(ctx context.Context, repo forge.RepoRef, id string, limit int) ([]forge.Comment, error) {
	cs, _, err := a.PagedComments(ctx, repo, id, limit)
	return cs, err
}

var _ forge.CommentPager = (*Adapter)(nil)

// PagedComments is Comments with where its walk stopped, satisfying
// forge.CommentPager. limit bounds each listing on its own, as per_page did
// when each was one page. GitHub lists both oldest first, so a walk the limit
// cuts is missing the NEWEST comments.
func (a *Adapter) PagedComments(ctx context.Context, repo forge.RepoRef, id string, limit int) ([]forge.Comment, forge.Bound, error) {
	base, err := a.base(repo)
	if err != nil {
		return nil, forge.Bound{}, err
	}
	out := []forge.Comment{}
	convo, raw, moreConvo, err := a.commentListing(ctx, base+"/issues/"+url.PathEscape(id)+"/comments", limit)
	if err != nil {
		return nil, forge.Bound{}, err
	}
	// The first page, for --json-raw, for the listing's reason (pr.go): a
	// concatenation would be a document GitHub never sent.
	a.lastRaw = raw
	for _, w := range convo {
		out = append(out, a.toComment(w))
	}
	review, _, moreReview, err := a.commentListing(ctx, base+"/pulls/"+url.PathEscape(id)+"/comments", limit)
	if err != nil {
		return nil, forge.Bound{}, err
	}
	for _, w := range review {
		out = append(out, a.toComment(w))
	}
	return out, forge.Bound{Truncated: moreConvo || moreReview}, nil
}

// commentPages bounds one listing's walk: fifty pages of a hundred is far past
// any pull request measured, and reaching it is reported as a cut.
const commentPages = 50

// commentListing walks one of a pull request's comment listings, oldest
// first, until limit comments are in hand (every page when limit <= 0) or
// Link names no next page; more reports that it stopped while one did. It
// used to be one page, which on a long conversation was the oldest hundred
// and nothing to say the newest were missing (D3). first is the first page's
// bytes.
func (a *Adapter) commentListing(ctx context.Context, path string, limit int) (out []wireComment, first []byte, more bool, err error) {
	per := ghMaxPerPage
	if limit > 0 && limit < per {
		per = limit
	}
	for page := 1; ; page++ {
		if page > commentPages {
			return out, first, true, nil
		}
		v := url.Values{"per_page": {strconv.Itoa(per)}}
		if page > 1 {
			v.Set("page", strconv.Itoa(page))
		}
		var batch []wireComment
		raw, hdr, err := a.c.JSONRaw(ctx, path, v, &batch)
		if err != nil {
			return nil, nil, false, err
		}
		if page == 1 {
			first = raw
		}
		out = append(out, batch...)
		more = hasNext(hdr.Get("Link"))
		if limit > 0 && len(out) >= limit {
			more = more || len(out) > limit
			return out[:limit], first, more, nil
		}
		if !more {
			return out, first, false, nil
		}
	}
}

// nilIfZero reads GitHub's own absence convention into the model's. `line`
// is null on an outdated review comment and `start_line` is null on anything
// that is not a range; both decode into this wire struct as 0, and a real
// line is never 0 -- so zero here is the server having said nothing, which
// the model spells as nil (#87).
func nilIfZero(n int) *int {
	if n == 0 {
		return nil
	}
	return &n
}

func (a *Adapter) toComment(w wireComment) forge.Comment {
	c := forge.Comment{
		ID:      w.ID,
		Text:    w.Body,
		Author:  w.User.toUser(a.source),
		Created: w.CreatedAt,
		ReplyTo: w.InReplyTo,
		// GitHub review threads carry a resolution state only through the
		// GraphQL API. Reporting false here would be a claim; the field stays
		// at its zero value and `comment resolve` refuses by name rather than
		// pretending the concept is reachable over v3.
		Replies: []forge.Comment{},
	}
	if w.Path != "" {
		c.Anchor = &forge.Anchor{
			File:   w.Path,
			Line:   nilIfZero(w.Line),
			LineTo: nilIfZero(w.StartLine),
			Side:   w.Side,
		}
	}
	return c
}

// Comment reads one comment, and reports that node's OWN state rather than its
// thread's. Both readings are right for their caller: a listing should show a
// node in a resolved thread as resolved, while `comment unresolve` on that
// node has something to do and must not be refused as already open.
//
// GitHub numbers conversation and review comments in separate sequences, so
// this tries the review endpoint first -- an anchored comment is the one a
// caller is usually holding an id for -- and falls back to the conversation.
func (a *Adapter) Comment(ctx context.Context, repo forge.RepoRef, prID string, commentID int64) (*forge.Comment, error) {
	base, err := a.base(repo)
	if err != nil {
		return nil, err
	}
	id := strconv.FormatInt(commentID, 10)
	var w wireComment
	if _, _, err := a.c.JSONRaw(ctx, base+"/pulls/comments/"+id, nil, &w); err == nil {
		c := a.toComment(w)
		return &c, nil
	}
	if _, _, err := a.c.JSONRaw(ctx, base+"/issues/comments/"+id, nil, &w); err != nil {
		return nil, err
	}
	c := a.toComment(w)
	return &c, nil
}
