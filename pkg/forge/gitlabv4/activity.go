package gitlabv4

import (
	"context"
	"net/url"
	"strconv"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

// The activity stream GitLab does not have.
//
// Bitbucket keeps one /activities feed; GitLab keeps none, so Activities is
// assembled from the three documents that do record who did what and when:
// a merge request's /discussions, its /notes and its /approvals. None of
// these shapes was measured on a server when this was written (#229) -- it
// follows GitLab's REST documentation, which this repository does not treat
// as evidence, so the decisions below are recorded where a measurement can
// overturn them:
//
//   - Every non-system note is an event. On the discussions page, a thread's
//     first note is a "comment"/"added" event carrying the whole thread,
//     exactly as Comments returns it, so forge.CommentsOf over this stream is
//     Comments. Each reply is a "comment"/"replied" event carrying that one
//     note: unlike Bitbucket, GitLab stamps every reply, and a reply by
//     somebody else in an old thread is precisely what the quiet clock must
//     see.
//   - A resolved thread is a "comment"/"resolved" event, stamped by the
//     resolved_at and attributed to the resolved_by GitLab documents on each
//     resolvable note -- read from the note, not from the "resolved all
//     threads" system note, which names no thread and only fires on the last.
//     A thread GitLab reports resolved with no resolved_at has no stamp to
//     give, and its Resolved flag already says it.
//   - System notes are skipped -- a push, a retitle, a label -- except the
//     two that record a verdict, "approved this merge request" and
//     "unapproved this merge request": the system note is the only stamped
//     record of an approval GitLab keeps. A push is not lost by skipping its
//     note: the quiet clock takes the newer of this stream and the merge
//     request's own updated_at, which a push moves.
//   - /approvals is who approves NOW, with no stamp per approval in the
//     documented shape. An approver whose approval note is on neither page
//     read is still reported, as an "approved" event with a zero When -- the
//     fact without an invented moment; every clock reader skips a zero stamp,
//     as it does on Bitbucket.
//
// Why both /discussions and /notes. GitLab lists discussions OLDEST first,
// with no documented sort, and every push or retitle is a discussion of its
// own -- so on a merge request longer than a page, one page of discussions
// holds the oldest events and drops exactly the newest ones, the only ones a
// clock reads. /notes takes sort=desc&order_by=updated_at, so one page of it
// is the newest notes, system notes included. But a note there names no
// thread in the documented shape (no discussion_id), and the threads are what
// notif's enrichment reads off this stream; so the discussions page stays, for
// the threads, and the notes page supplies every stamp the discussions page
// did not reach. A note the notes page shares with the discussions page is
// reported once, from the discussions page, where its thread is known. One
// that only the notes page reached is reported with its stamp and author and
// NO Comment: its thread was not read, and inventing one -- a lone note
// passed off as a thread -- would make notif count a reply as an open thread.
// That is three requests per merge request where Bitbucket spends one: no
// single documented GitLab read holds both the newest stamps and the threads.
//
// The caller's limit bounds both, for Comments' reason: the discussions are
// walked up to it (see discussions), the notes are one page of that size.

// Activities is every event on a merge request antler can read, satisfying
// forge.ActivityReader. The order is the discussions', then the notes' the
// discussions did not hold, then the approvals', unsorted, as Bitbucket's
// is: a caller takes a maximum.
//
// A failed /notes or /approvals read fails the call rather than returning
// the discussions alone: every caller already treats an error as "no feed"
// and falls back to updated_at, which is honest, where half a stream would
// be a quieter answer than the server's.
func (a *Adapter) Activities(ctx context.Context, repo forge.RepoRef, id string, limit int) ([]forge.Activity, error) {
	discussions, _, err := a.discussions(ctx, repo, id, limit)
	if err != nil {
		return nil, err
	}
	q := url.Values{"sort": {"desc"}, "order_by": {"updated_at"}}
	if limit > 0 {
		q.Set("per_page", strconv.Itoa(limit))
	}
	var notes []map[string]any
	if _, _, err := a.c.JSONRaw(ctx, a.base(repo)+"/merge_requests/"+id+"/notes", q, &notes); err != nil {
		return nil, err
	}
	var approvals map[string]any
	if _, _, err := a.c.JSONRaw(ctx, a.base(repo)+"/merge_requests/"+id+"/approvals", nil, &approvals); err != nil {
		return nil, err
	}
	out := []forge.Activity{}
	seen := map[int64]bool{}
	resolved := map[string]bool{}
	for _, d := range discussions {
		for _, raw := range sliceOf(d["notes"]) {
			seen[int64(num(mapOf(raw)["id"]))] = true
		}
		out = append(out, a.discussionActivities(d)...)
	}
	for _, ev := range out {
		if ev.CommentAction == "resolved" {
			resolved[ev.When.String()+"\x00"+ev.Actor.Name] = true
		}
	}
	for _, n := range notes {
		if seen[int64(num(n["id"]))] {
			continue
		}
		out = append(out, a.loneNoteActivities(n, resolved)...)
	}
	noted := map[string]bool{}
	for _, ev := range out {
		if ev.Kind == "approved" {
			noted[ev.Actor.Name] = true
		}
	}
	for _, raw := range sliceOf(approvals["approved_by"]) {
		u := a.decodeUser(mapOf(mapOf(raw)["user"]))
		if u.Name == "" || noted[u.Name] {
			continue
		}
		out = append(out, forge.Activity{Actor: u, Kind: "approved"})
	}
	return out, nil
}

// discussionActivities is one discussion's events, in the notes' order.
func (a *Adapter) discussionActivities(d map[string]any) []forge.Activity {
	var out []forge.Activity
	for _, raw := range sliceOf(d["notes"]) {
		n := mapOf(raw)
		if !boolOf(n["system"]) {
			continue
		}
		if kind := systemNoteKind(str(n["body"])); kind != "" {
			out = append(out, forge.Activity{
				When:  iso(str(n["created_at"])),
				Actor: a.decodeUser(mapOf(n["author"])),
				Kind:  kind,
			})
		}
	}
	c, notes, ok := a.thread(d)
	if !ok {
		return out
	}
	out = append(out, forge.Activity{
		When:          c.Created,
		Actor:         c.Author,
		Kind:          "comment",
		Comment:       &c,
		CommentAction: "added",
	})
	for _, reply := range c.Replies {
		out = append(out, forge.Activity{
			When:          reply.Created,
			Actor:         reply.Author,
			Kind:          "comment",
			Comment:       &reply,
			CommentAction: "replied",
		})
	}
	// GitLab marks every note of a resolved thread resolved, each carrying
	// the same resolved_at; the opener's is the thread's.
	if when := iso(str(notes[0]["resolved_at"])); boolOf(notes[0]["resolved"]) && !when.IsZero() {
		top := c
		out = append(out, forge.Activity{
			When:          when,
			Actor:         a.decodeUser(mapOf(notes[0]["resolved_by"])),
			Kind:          "comment",
			Comment:       &top,
			CommentAction: "resolved",
		})
	}
	return out
}

// loneNoteActivities is the events of a note only the newest-first /notes
// page reached, so whose thread was not read: a verdict if it is a verdict
// system note, a comment (and its thread's resolution) if it is no system
// note, nothing otherwise. Neither comment event carries a Comment, for the
// reason the header gives. A resolution is reported once per stamp and
// resolver, since GitLab repeats it on every note of the thread; resolved
// holds the ones already reported and is added to.
func (a *Adapter) loneNoteActivities(n map[string]any, resolved map[string]bool) []forge.Activity {
	if boolOf(n["system"]) {
		if kind := systemNoteKind(str(n["body"])); kind != "" {
			return []forge.Activity{{When: iso(str(n["created_at"])), Actor: a.decodeUser(mapOf(n["author"])), Kind: kind}}
		}
		return nil
	}
	out := []forge.Activity{{When: iso(str(n["created_at"])), Actor: a.decodeUser(mapOf(n["author"])), Kind: "comment"}}
	if when := iso(str(n["resolved_at"])); boolOf(n["resolved"]) && !when.IsZero() {
		by := a.decodeUser(mapOf(n["resolved_by"]))
		if k := when.String() + "\x00" + by.Name; !resolved[k] {
			resolved[k] = true
			out = append(out, forge.Activity{When: when, Actor: by, Kind: "comment", CommentAction: "resolved"})
		}
	}
	return out
}

// systemNoteKind is the verdict a system note records, or "" for every other
// system note. Matched whole: GitLab writes these bodies itself, and a
// prefix match would also take a note that merely begins the same way.
func systemNoteKind(body string) string {
	switch body {
	case "approved this merge request":
		return "approved"
	case "unapproved this merge request":
		return "unapproved"
	}
	return ""
}
