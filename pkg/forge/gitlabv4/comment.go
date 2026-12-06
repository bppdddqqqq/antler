package gitlabv4

import (
	"context"
	"fmt"
	"net/url"
	"strconv"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

// Comments lists a merge request's comment threads, replies nested under
// their parent.
//
// GitLab's /discussions returns one entry per thread, each carrying every
// note in it (the opening note and every reply) flat in one "notes" array --
// unlike Bitbucket's recursive comment.comments, a GitLab reply is never
// nested more than one level deep, so the walk here is flat rather than
// recursive.
//
// limit is CLI policy the same way it is on the Bitbucket adapter (see
// forge.Code.Comments' own doc comment): it is how many discussions the walk
// reads, a page no larger than it asks (per_page, at most GitLab's 100), rather
// than a number this adapter picks on its own.
func (a *Adapter) Comments(ctx context.Context, repo forge.RepoRef, id string, limit int) ([]forge.Comment, error) {
	cs, _, err := a.PagedComments(ctx, repo, id, limit)
	return cs, err
}

var _ forge.CommentPager = (*Adapter)(nil)

// PagedComments is Comments with where its walk stopped, satisfying
// forge.CommentPager. GitLab lists discussions oldest first, so a walk the
// limit cuts is missing the NEWEST threads.
func (a *Adapter) PagedComments(ctx context.Context, repo forge.RepoRef, id string, limit int) ([]forge.Comment, forge.Bound, error) {
	discussions, more, err := a.discussions(ctx, repo, id, limit)
	if err != nil {
		return nil, forge.Bound{}, err
	}
	// Initialised rather than left to the loop below, for the same reason
	// PullRequest.Reviewers is: a merge request with no comment threads must
	// still marshal --json as [], never null.
	out := []forge.Comment{}
	for _, d := range discussions {
		if c, _, ok := a.thread(d); ok {
			out = append(out, c)
		}
	}
	return out, forge.Bound{Truncated: more}, nil
}

// discussionPage and discussionPages bound a walk of a merge request's
// discussions. A hundred is GitLab's largest page. Fifty of them is far past
// any merge request measured -- every push and retitle is a discussion of its
// own, so a busy one runs to hundreds -- and reaching it is reported, never
// read as the end of the list.
const (
	discussionPage  = 100
	discussionPages = 50
)

// discussions is a merge request's /discussions, oldest first, up to limit of
// them (every one when limit <= 0): the one walk Comments and Activities are
// both read from. more reports that it stopped at limit, or at the page cap,
// while the server still listed more.
func (a *Adapter) discussions(ctx context.Context, repo forge.RepoRef, id string, limit int) (out []map[string]any, more bool, err error) {
	more, err = a.eachDiscussion(ctx, repo, id, limit, func(d map[string]any) bool {
		out = append(out, d)
		return true
	})
	return out, more, err
}

// eachDiscussion walks a merge request's discussions page by page, handing
// each to take until take says stop, limit discussions have been taken, or
// the server runs out.
//
// It follows X-Next-Page, GitLab's word on whether a page follows, and only
// forward: a next page that is not after this one would ask for the same
// page forever. One page used to be all of it, with no per_page -- GitLab's
// default twenty -- which is why a reply to discussion 21 or later was refused
// as "no comment" (D1) and a busy merge request's newest threads never showed.
func (a *Adapter) eachDiscussion(ctx context.Context, repo forge.RepoRef, id string, limit int, take func(map[string]any) bool) (more bool, err error) {
	per := discussionPage
	if limit > 0 && limit < per {
		per = limit
	}
	n := 0
	for page := 1; ; page++ {
		if page > discussionPages {
			return true, nil
		}
		q := url.Values{"per_page": {strconv.Itoa(per)}}
		if page > 1 {
			q.Set("page", strconv.Itoa(page))
		}
		var list []map[string]any
		_, hdr, err := a.c.JSONRaw(ctx, a.base(repo)+"/merge_requests/"+id+"/discussions", q, &list)
		if err != nil {
			return false, err
		}
		for _, d := range list {
			if limit > 0 && n == limit {
				return true, nil
			}
			n++
			if !take(d) {
				return false, nil
			}
		}
		next, _ := strconv.Atoi(hdr.Get("X-Next-Page"))
		if next <= page {
			return false, nil
		}
		if limit > 0 && n >= limit {
			return true, nil
		}
	}
}

// thread is one discussion as a comment thread, with the non-system notes it
// was built from, or ok false when it has none.
//
// A discussion can be entirely system notes (e.g. "changed the description"),
// which are not comments at all -- skipped rather than decoded into an empty
// thread nobody asked to see.
func (a *Adapter) thread(d map[string]any) (c forge.Comment, notes []map[string]any, ok bool) {
	for _, raw := range sliceOf(d["notes"]) {
		n := mapOf(raw)
		if boolOf(n["system"]) {
			continue
		}
		notes = append(notes, n)
	}
	if len(notes) == 0 {
		return forge.Comment{}, nil, false
	}
	c = a.decodeNote(notes[0])
	c.Anchor = decodeAnchor(notes[0])
	for _, n := range notes[1:] {
		c.Replies = append(c.Replies, a.decodeNote(n))
	}
	return c, notes, true
}

// decodeNote turns one GitLab discussion note into forge.Comment. Severity
// has no GitLab counterpart -- Bitbucket's BLOCKER/NORMAL is a Bitbucket
// concept with nothing to map from here -- so it stays "", the same honest
// gap decodeUser's own doc comment (pr.go) takes for Reviewer.Status.
func (a *Adapter) decodeNote(n map[string]any) forge.Comment {
	return forge.Comment{
		ID:       int64(num(n["id"])),
		Text:     str(n["body"]),
		Author:   a.decodeUser(mapOf(n["author"])),
		Created:  iso(str(n["created_at"])),
		Resolved: boolOf(n["resolved"]),
	}
}

// decodeAnchor turns a note's "position" into forge.Anchor, or nil when the
// note carries none -- a general (non-diff) comment has no position key at
// all, which is what tells the two apart.
//
// GitLab's position always carries both old_line and new_line, but ordinarily
// exactly one is null: an added line has no old_line (there is no source
// line to point at), a removed line has no new_line, and a line that is
// still context in the diff has both. A note whose position survives but
// whose BOTH line fields are null is what happens when the diff moves out
// from under a note -- new_line's target and old_line's both stopped
// existing -- so that is Orphaned's GitLab reading, the same signal
// Bitbucket's own `orphaned` flag reports explicitly on its own commentAnchor.
//
// That null/null reading is deliberately narrowed to position_type=="text".
// A file-level note (position_type "file") and an image note ("image") also
// carry old_line/new_line null on BOTH sides, by design -- they were never
// anchored to a line to begin with, so they never lost one either. Orphaned
// is a warning signal, not a diagnostic default: reporting one on every
// file-level or image comment would be a false alarm on every single one of
// them, and a diagnostic that cries wolf on a whole category of legitimate
// comments is worse than a diagnostic that says nothing. Ruling 26 (task 10
// fix round 1) reads this narrower than the brief's own text, deliberately.
//
// Only the parent note's own position is read (Comments above calls this on
// notes[0] alone) -- GitLab repeats the identical position on every note in
// the thread, so there is nothing a reply's own copy would add.
func decodeAnchor(note map[string]any) *forge.Anchor {
	pos, ok := note["position"].(map[string]any)
	if !ok {
		return nil
	}
	newLine, newOK := pos["new_line"]
	newOK = newOK && newLine != nil
	oldLine, oldOK := pos["old_line"]
	oldOK = oldOK && oldLine != nil

	file := str(pos["new_path"])
	if file == "" {
		file = str(pos["old_path"])
	}
	orphaned := !newOK && !oldOK && str(pos["position_type"]) == "text"
	a := forge.Anchor{File: file, Orphaned: orphaned}
	// Line is a pointer in the model (#87), and the switch below is already
	// the test for "did the server name a line at all": a file-level or
	// image note falls through both arms and now says so, where it used to
	// publish line 0.
	switch {
	case newOK:
		n := int(num(newLine))
		a.Line = &n
		a.Side = "destination"
		if oldOK {
			a.LineType = "context"
		} else {
			a.LineType = "added"
		}
	case oldOK:
		n := int(num(oldLine))
		a.Line = &n
		a.Side = "source"
		a.LineType = "removed"
	}
	return &a
}

// Comment is one note by id.
//
// A GitLab note carries `resolved` directly and has no thread-level flag to
// confuse it with, so the distinction forge.Code's doc comment draws for
// Bitbucket does not arise here.
func (a *Adapter) Comment(ctx context.Context, repo forge.RepoRef, prID string, commentID int64) (*forge.Comment, error) {
	var d map[string]any
	path := fmt.Sprintf("%s/merge_requests/%s/notes/%d", a.base(repo), prID, commentID)
	if _, _, err := a.c.JSONRaw(ctx, path, nil, &d); err != nil {
		return nil, err
	}
	c := a.decodeNote(d)
	return &c, nil
}
