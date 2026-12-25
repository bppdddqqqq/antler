package gitlabv4

import (
	"context"
	"net/url"
	"slices"
	"strconv"

	"github.com/bppdddqqqq/antler/pkg/markup"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// wireNote is one entry of GET /projects/:p/issues/:iid/notes.
//
// That endpoint returns the ACTIVITY STREAM, not a comment list, and the
// difference is the second of the two findings that would have produced a
// plausible, wrong implementation. Each bookkeeping entry -- "changed the
// description", "added a label" -- arrives as a note with system:true, and
// GitLab itself draws the line: the issue payload carries user_notes_count
// alongside its own total, counting only the human ones (spec D5).
type wireNote struct {
	ID     int64     `json:"id"`
	Body   string    `json:"body"`
	Author *wireUser `json:"author"`
	// System is the discriminator. A listing that ignored it would bury the
	// conversation under bookkeeping.
	System bool `json:"system"`
	// Internal marks a confidential note. It is deliberately NOT filtered:
	// the credential was allowed to read it, and hiding what the server was
	// willing to show is a different decision from filtering bookkeeping --
	// and it is not this adapter's to make.
	Internal  bool   `json:"internal"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

// Comments lists an issue's HUMAN notes, oldest first.
//
// The total is the filtered count, not X-Total: the header counts what the
// activity stream holds, and reporting it beside a filtered list would say
// "20 of 143" where 123 of the 143 are "changed the title". Where limit
// bounds the page the two still answer different questions, which is why the
// count is returned separately at all -- it is just counted after the filter
// rather than before it.
func (a *Adapter) Comments(ctx context.Context, key string, limit int) ([]tracker.Comment, int, error) {
	out, _, err := a.notes(ctx, key, limit, "asc")
	return out, len(out), err
}

var _ tracker.NewestCommenter = (*Adapter)(nil)

// NewestComments reads the notes from the newest. The total is unknown where
// the page was full: what is left may be comments or system notes.
func (a *Adapter) NewestComments(ctx context.Context, key string, limit int) ([]tracker.Comment, int, error) {
	out, read, err := a.notes(ctx, key, limit, "desc")
	slices.Reverse(out)
	if limit > 0 && read >= limit {
		return out, -1, err
	}
	return out, len(out), err
}

// notes are the comments of one page of the activity stream, and how many
// entries of any kind that page had.
func (a *Adapter) notes(ctx context.Context, key string, limit int, sort string) ([]tracker.Comment, int, error) {
	r, err := a.parseKey(key)
	if err != nil {
		return nil, 0, err
	}
	q := url.Values{"sort": {sort}, "order_by": {"created_at"}}
	if limit > 0 {
		// Asked for BEFORE the filter, which is the honest thing a paged
		// activity stream allows: GitLab cannot filter system notes
		// server-side, so a page of `limit` entries may yield fewer than
		// `limit` comments. Fetching more than was asked for to make the
		// number come out would be this adapter deciding how much of
		// somebody's rate limit to spend.
		q.Set("per_page", strconv.Itoa(limit))
	}
	var list []wireNote
	raw, _, err := a.c.JSONRaw(ctx, a.issuePath(r)+"/notes", q, &list)
	if err != nil {
		return nil, 0, a.explainRefusal(ctx, err, r.Project)
	}
	a.lastRaw = raw
	out := make([]tracker.Comment, 0, len(list))
	for i := range list {
		n := &list[i]
		if n.System {
			continue
		}
		var author tracker.User
		if u := n.Author.toUser(); u != nil {
			author = *u
		}
		out = append(out, tracker.Comment{
			ID:      strconv.FormatInt(n.ID, 10),
			Author:  author,
			Created: n.CreatedAt,
			Updated: n.UpdatedAt,
			Body:    tracker.Doc{Rows: markup.MarkdownToLines(n.Body), Source: n.Body},
		})
	}
	return out, len(list), nil
}
