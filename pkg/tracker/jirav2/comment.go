package jirav2

import (
	"context"
	"net/url"
	"slices"
	"strconv"

	"github.com/bppdddqqqq/antler/pkg/markup"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// wireComment is one entry in a GET .../comment response's "comments" array.
// author is a pointer for the same reason wireIssue's is: a comment somehow
// missing one must not panic on a nil dereference, and toComment reports
// tracker.User's zero value in that case rather than guessing an identity.
type wireComment struct {
	ID      string    `json:"id"`
	Author  *wireUser `json:"author"`
	Created string    `json:"created"`
	Updated string    `json:"updated"`
	// Body is wiki markup on Data Center, exactly like an issue's
	// description -- toComment runs it through the same markup.WikiToLines
	// conversion so a caller never has to learn which wire format it came
	// from.
	Body string `json:"body"`
}

// wireCommentPage is the GET .../comment response envelope. startAt and
// maxResults ride along in the response but are not modelled -- the
// interface promises comments oldest first, not a page of them. Total IS
// modelled, separately from len(Comments): a *int, not an int, so a response
// that omits it (nothing on Data Center does, but the interface makes no
// promise for every future implementer) is distinguishable from one that
// reports zero.
type wireCommentPage struct {
	Comments []wireComment `json:"comments"`
	Total    *int          `json:"total"`
	StartAt  int           `json:"startAt"`
}

// toComment converts one decoded entry. A nil Author (no such response field)
// leaves tracker.Comment.Author at its zero value rather than panicking.
func (w *wireComment) toComment() tracker.Comment {
	c := tracker.Comment{
		ID:      w.ID,
		Created: w.Created,
		Updated: w.Updated,
		Body:    tracker.Doc{Rows: markup.WikiToLines(w.Body), Source: w.Body},
	}
	if u := w.Author.toUser(); u != nil {
		c.Author = *u
	}
	return c
}

// Comments lists an issue's NEWEST comments, oldest first, plus the server's
// own total.
//
// Jira answers this endpoint oldest first unless asked otherwise, and it used
// to be asked nothing: a cap of fifty kept the oldest fifty, and the newest --
// the ones a person opens an issue to read -- were the ones missing, with the
// total the only sign (D8). So the page is asked for newest first
// (orderBy=-created) and turned round. orderBy has not been measured on every
// server this reads; one that ignores it answers with the oldest page, which
// that page's own order gives away (ascending where it should descend), and
// then the newest page is asked for by where it starts. A total above
// len(comments) therefore always means the OLDER comments were not read, which
// is what tracker.Issues.Comments promises of it.
//
// limit reaches the request as the server's own page size (maxResults),
// never as a slice bound applied after the fact -- the same rule
// forge.Code.Comments' own doc comment states for its limit, and for the
// same reason: hardcoding or hiding a bound here would silently ignore
// whatever a caller actually asked for. Zero omits maxResults entirely
// rather than sending "0", so the server's own default page size applies
// instead of this adapter inventing one.
//
// The returned total is the response's own "total" field, not len(comments):
// once limit bounds a page, those two answer different questions, and
// reporting len() as the total is how a busy issue's comment count gets
// silently understated. A response with no such field (nothing here today,
// but tracker.Issues promises no more than a fallback) reports len(comments)
// instead, same as the Python implementation's own cmd_comments does for the same case.
func (a *Adapter) Comments(ctx context.Context, key string, limit int) ([]tracker.Comment, int, error) {
	q := url.Values{"orderBy": {"-created"}}
	if limit > 0 {
		q.Set("maxResults", strconv.Itoa(limit))
	}
	var w wireCommentPage
	raw, _, err := a.c.JSONRaw(ctx, "/rest/api/2/issue/"+key+"/comment", q, &w)
	if err != nil {
		return nil, 0, err
	}
	total := len(w.Comments)
	if w.Total != nil {
		total = *w.Total
	}
	page := w.Comments
	switch {
	case newestFirst(page):
		slices.Reverse(page)
	case len(page) > 1 && total > len(page) && w.StartAt == 0:
		// Oldest first although newest first was asked for: the server did
		// not read orderBy, and this page is the oldest. The newest is the
		// last one.
		q.Set("startAt", strconv.Itoa(total-len(page)))
		var last wireCommentPage
		if raw, _, err = a.c.JSONRaw(ctx, "/rest/api/2/issue/"+key+"/comment", q, &last); err != nil {
			return nil, 0, err
		}
		page = last.Comments
		if newestFirst(page) {
			slices.Reverse(page)
		}
	}
	// What the server sent, in its order: --json-raw is its answer, and
	// this one's comments run newest first.
	a.lastRaw = raw
	out := make([]tracker.Comment, len(page))
	for i, c := range page {
		out[i] = c.toComment()
	}
	return out, total, nil
}

// newestFirst reports whether a page runs newest to oldest, by its first and
// last comment: by id where both are numbers, since Jira numbers comments in
// the order they are made, else by when each was created. A page of one or
// none has no order to read and reports false.
func newestFirst(page []wireComment) bool {
	if len(page) < 2 {
		return false
	}
	first, last := page[0], page[len(page)-1]
	a, errA := strconv.ParseInt(first.ID, 10, 64)
	b, errB := strconv.ParseInt(last.ID, 10, 64)
	if errA == nil && errB == nil {
		return a > b
	}
	return first.Created > last.Created
}
