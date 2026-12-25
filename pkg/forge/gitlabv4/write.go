package gitlabv4

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/forge/gitlabv4/pathsum"
	"github.com/bppdddqqqq/antler/pkg/jsonorder"
)

// The write half of the GitLab adapter.
//
// Everything here was measured against a live gitlab.com instance on
// 2026-09-14 rather than taken from the documentation, which is wrong about
// line_code and silent about what a bad position does. The findings are in
// docs/superpowers/specs/2026-09-14-forge-writes-design.md, D4.

func (a *Adapter) send(ctx context.Context, method, path string, q url.Values, body any) ([]byte, bool, error) {
	if a.sender == nil {
		return nil, false, fmt.Errorf("this GitLab adapter was built for reads only; no Sender was supplied")
	}
	return a.sender.Send(ctx, method, path, q, body)
}

// Review approves or unapproves. GitLab has no third verdict.
//
// needs-work is Bitbucket's, and it is refused by name rather than silently
// mapped onto something else: a reviewer who asked to block a merge and was
// recorded as merely not-approving would have no way to tell.
func (a *Adapter) Review(ctx context.Context, repo forge.RepoRef, id string, status string) (*forge.Reviewer, error) {
	return a.review(ctx, repo, id, status, "")
}

// review approves or withdraws; an approval is for head only when it is not "".
func (a *Adapter) review(ctx context.Context, repo forge.RepoRef, id, status, head string) (*forge.Reviewer, error) {
	var action string
	switch status {
	case "approved":
		action = "approve"
	case "unapproved":
		action = "unapprove"
	case "needs-work":
		return nil, fmt.Errorf("GitLab has no needs-work verdict; approve, unapprove, or leave a comment saying what is wrong")
	default:
		return nil, fmt.Errorf("review status %q is not one of approved, unapproved", status)
	}
	me, err := a.Me(ctx)
	if err != nil {
		return nil, err
	}
	var body any
	if head != "" && action == "approve" {
		body = jsonorder.New().Set("sha", head)
	}
	_, sent, err := a.send(ctx, "POST", a.base(repo)+"/merge_requests/"+id+"/"+action, nil, body)
	if err != nil || !sent {
		return nil, err
	}
	// Unapprove answers 204 with no body, and approve's body describes the
	// whole approval state rather than this reviewer, so the verdict is
	// reported from what was asked for -- there is nothing per-reviewer to
	// echo back.
	return &forge.Reviewer{
		User:     me,
		Approved: status == "approved",
		Status:   status,
	}, nil
}

func (a *Adapter) Merge(ctx context.Context, repo forge.RepoRef, id string, message string) error {
	return a.MergeWith(ctx, repo, id, message, "")
}

// ChooseMergeMethod is honest about the one choice GitLab's merge request has:
// the merge endpoint's squash boolean. "" leaves it to the project's own squash
// setting and is reported as defaulted, so nothing is claimed about how it will
// land. Rebase is refused by name because on GitLab it is a different endpoint
// (PUT .../rebase) that rebases the branch and does not merge it; sending it
// here would report a merge that did not happen.
func (a *Adapter) ChooseMergeMethod(_ context.Context, _ forge.RepoRef, want string) (string, bool, error) {
	switch want {
	case "":
		return "", true, nil
	case "merge", "squash":
		return want, false, nil
	case "rebase":
		return "", false, fmt.Errorf("GitLab does not merge by rebase: its rebase is a separate action that rebases the branch and does not merge it.\n" +
			"  use --method merge or --method squash, or rebase the merge request in the web UI first")
	}
	return "", false, fmt.Errorf("merge method %q is not one of merge, squash or rebase", want)
}

// MergeWith sends squash only when a method was chosen, as true for squash and
// false for merge: an unset method must stay the request it always was.
func (a *Adapter) MergeWith(ctx context.Context, repo forge.RepoRef, id string, message string, method string) error {
	return a.merge(ctx, repo, id, message, method, "")
}

// merge merges, for head only when it is not "".
func (a *Adapter) merge(ctx context.Context, repo forge.RepoRef, id, message, method, head string) error {
	var body any
	if message != "" || method != "" || head != "" {
		b := jsonorder.New()
		if message != "" {
			b.Set("merge_commit_message", message)
		}
		if method != "" {
			b.Set("squash", method == "squash")
		}
		if head != "" {
			b.Set("sha", head)
		}
		body = b
	}
	_, _, err := a.send(ctx, "PUT", a.base(repo)+"/merge_requests/"+id+"/merge", nil, body)
	return err
}

// SetState closes or reopens. GitLab has no decline: a merge request that will
// not be merged is closed, which is the state the model calls declined.
func (a *Adapter) SetState(ctx context.Context, repo forge.RepoRef, id string, want string) (string, error) {
	var event string
	switch want {
	case "declined":
		event = "close"
	case "open":
		event = "reopen"
	default:
		return "", fmt.Errorf("state %q is not one of declined, open", want)
	}
	raw, sent, err := a.send(ctx, "PUT", a.base(repo)+"/merge_requests/"+id, nil,
		jsonorder.New().Set("state_event", event))
	if err != nil || !sent {
		return "", err
	}
	var d map[string]any
	if err := json.Unmarshal(raw, &d); err != nil {
		return "", err
	}
	return normaliseState(str(d["state"])), nil
}

func (a *Adapter) Watch(ctx context.Context, repo forge.RepoRef, id string, on bool) error {
	action := "unsubscribe"
	if on {
		action = "subscribe"
	}
	_, _, err := a.send(ctx, "POST", a.base(repo)+"/merge_requests/"+id+"/"+action, nil, nil)
	return err
}

// reviewerIDs turns logins into the numeric ids GitLab's reviewer_ids wants.
//
// This is the one place the two forges' reviewer models genuinely differ:
// Bitbucket takes the login in the request, GitLab takes a user id and has no
// by-name form. ids holds every login that resolved, in order, and err names
// every one that did not; CreatePR and EditPR both refuse on it, before
// anything is sent.
func (a *Adapter) reviewerIDs(ctx context.Context, logins []string) ([]int64, error) {
	var ids []int64
	var failed []error
	for _, login := range logins {
		id, err := a.userID(ctx, login)
		if err != nil {
			failed = append(failed, err)
			continue
		}
		ids = append(ids, id)
	}
	return ids, errors.Join(failed...)
}

// userID is the numeric id for a login, or an error naming the login.
//
// Deliberately not resolveUser, which returns forge.User: the model carries no
// id, and it should not gain one just for this. An id is a GitLab request
// detail, not something any renderer or --json consumer has ever shown, and
// adding a field to a contract type to carry it would change the seven
// code-host reads' --json output for no reader's benefit.
//
// It used to answer false for every failure alike, which let EditPR send a
// replacement reviewer list with the failures quietly missing from it.
func (a *Adapter) userID(ctx context.Context, login string) (int64, error) {
	var list []map[string]any
	q := url.Values{}
	q.Set("username", login)
	if _, _, err := a.c.JSONRaw(ctx, "/api/v4/users", q, &list); err != nil {
		return 0, fmt.Errorf("could not look up GitLab user %q: %w", login, err)
	}
	if len(list) == 0 {
		return 0, fmt.Errorf("GitLab does not know a user %q", login)
	}
	id := int64(num(list[0]["id"]))
	if id == 0 {
		return 0, fmt.Errorf("GitLab's answer for user %q carried no id", login)
	}
	return id, nil
}

func (a *Adapter) CreatePR(ctx context.Context, repo forge.RepoRef, in forge.CreateIntent) (*forge.PullRequest, error) {
	body := jsonorder.New().
		Set("source_branch", strings.TrimPrefix(in.Source, "refs/heads/")).
		Set("target_branch", strings.TrimPrefix(in.Target, "refs/heads/")).
		Set("title", draftTitle(in.Title, in.Draft))
	if in.Description != "" {
		body.Set("description", in.Description)
	}
	if len(in.Reviewers) > 0 {
		// Refused whole, as EditPR refuses: a login that does not resolve
		// used to be dropped and the create sent without it, so a review the
		// person asked for was never requested and nothing said so. A create
		// only adds, so the cost was that one request rather than somebody
		// taken off -- but it is the same silent drop, and the fix is the
		// person's to make: the login is named.
		ids, err := a.reviewerIDs(ctx, in.Reviewers)
		if err != nil {
			return nil, fmt.Errorf("%w\n  nothing was sent: name a reviewer GitLab knows, or leave that one off", err)
		}
		body.Set("reviewer_ids", ids)
	}
	raw, sent, err := a.send(ctx, "POST", a.base(repo)+"/merge_requests", nil, body)
	if err != nil || !sent {
		return nil, err
	}
	return a.decodeWritten(raw)
}

// EditPR changes an existing merge request.
//
// There is no rail 11 here: GitLab's PUT is a patch, and omitting reviewer_ids
// leaves the reviewers alone rather than clearing them. That is a real
// difference from Bitbucket, not a thing to be defensive about -- but it means
// a nil EditIntent.Reviewers must send NOTHING, where the Bitbucket adapter
// carries the current list forward. Sending an empty array here would clear
// them, which is the mistake rail 11 exists to prevent, arrived at from the
// other direction.
//
// The same fact makes a non-nil list dangerous: reviewer_ids REPLACES the set,
// so it goes out only when it is whole. A caller sets Reviewers only when the
// edit changes who reviews (runPREdit decides that, against the pull request
// it read), and any login that will not resolve refuses the edit here, before
// anything is sent -- a list with one missing would take that reviewer off.
func (a *Adapter) EditPR(ctx context.Context, repo forge.RepoRef, id string, in forge.EditIntent) (*forge.PullRequest, error) {
	body := jsonorder.New()
	// Draft is part of the title on GitLab, so a draft change needs the title
	// whether or not one was given.
	if in.Title != nil || in.Draft != nil {
		title := ""
		if in.Title != nil {
			title = *in.Title
		} else {
			cur, _, err := a.PR(ctx, repo, id, false)
			if err != nil {
				return nil, err
			}
			title = cur.Title
		}
		draft := false
		if in.Draft != nil {
			draft = *in.Draft
		} else {
			cur, _, err := a.PR(ctx, repo, id, false)
			if err != nil {
				return nil, err
			}
			draft = cur.Draft
		}
		body.Set("title", draftTitle(title, draft))
	}
	if in.Description != nil {
		body.Set("description", *in.Description)
	}
	switch {
	case in.Reviewers != nil && len(in.Reviewers) == 0:
		// An empty, non-nil list is "nobody" -- the last reviewer removed
		// (#218) -- and goes out as [], never as the null a nil slice
		// marshals to. Only here: a list whose logins all failed to resolve
		// is not a request to clear the reviewers.
		body.Set("reviewer_ids", []int64{})
	case in.Reviewers != nil:
		ids, err := a.reviewerIDs(ctx, in.Reviewers)
		if err != nil {
			return nil, fmt.Errorf("%w\n  nothing was sent: reviewer_ids replaces every reviewer on the merge request, "+
				"so a list without them would take them off", err)
		}
		body.Set("reviewer_ids", ids)
	}
	raw, sent, err := a.send(ctx, "PUT", a.base(repo)+"/merge_requests/"+id, nil, body)
	if err != nil || !sent {
		return nil, err
	}
	return a.decodeWritten(raw)
}

// draftTitle is how GitLab marks a draft: a "Draft: " prefix on the title, not
// a field. decodeMR reads it the same way on the way back.
func draftTitle(title string, draft bool) string {
	bare := strings.TrimSpace(strings.TrimPrefix(title, "Draft:"))
	if draft {
		return "Draft: " + bare
	}
	return bare
}

func (a *Adapter) decodeWritten(raw []byte) (*forge.PullRequest, error) {
	var d map[string]any
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil, err
	}
	pr := a.decodeMR(d)
	return &pr, nil
}

func (a *Adapter) CommentPR(ctx context.Context, repo forge.RepoRef, id string, in forge.CommentIntent) (*forge.Comment, error) {
	// A reply joins an existing discussion rather than starting one, and
	// GitLab addresses that by the DISCUSSION's id, not the note's -- so the
	// thread holding the note being replied to has to be found first.
	if in.ReplyTo != 0 {
		discussion, err := a.discussionOf(ctx, repo, id, in.ReplyTo)
		if err != nil {
			return nil, err
		}
		body := jsonorder.New().Set("body", in.Body)
		raw, sent, err := a.send(ctx, "POST",
			a.base(repo)+"/merge_requests/"+id+"/discussions/"+discussion+"/notes", nil, body)
		if err != nil || !sent {
			return nil, err
		}
		return a.decodeWrittenNote(raw)
	}
	body := jsonorder.New().Set("body", in.Body)
	if in.Anchor != nil {
		pos, ok := in.Anchor.Wire().(*jsonorder.Object)
		if !ok {
			return nil, fmt.Errorf("this anchor was not prepared by the GitLab adapter")
		}
		body.Set("position", pos)
	}
	raw, sent, err := a.send(ctx, "POST", a.base(repo)+"/merge_requests/"+id+"/discussions", nil, body)
	if err != nil || !sent {
		return nil, err
	}
	return a.decodeWrittenDiscussion(raw)
}

// discussionOf finds the discussion holding one note.
//
// GitLab's note ids are unique, but nothing maps one back to its discussion, so
// this is a listing walk -- over every page, stopping at the one that holds the
// note. Severity has no GitLab counterpart and is ignored by CommentPR for the
// same reason decodeNote leaves it empty.
func (a *Adapter) discussionOf(ctx context.Context, repo forge.RepoRef, prID string, note int64) (string, error) {
	found := ""
	more, err := a.eachDiscussion(ctx, repo, prID, 0, func(d map[string]any) bool {
		for _, raw := range sliceOf(d["notes"]) {
			if int64(num(mapOf(raw)["id"])) == note {
				found = str(d["id"])
				return false
			}
		}
		return true
	})
	switch {
	case err != nil:
		return "", err
	case found != "":
		return found, nil
	case more:
		// The page cap, not the end: "no comment" would be a guess.
		return "", fmt.Errorf("merge request %s has more than %d discussions; comment #%d is not in them, and the rest were not read",
			prID, discussionPage*discussionPages, note)
	}
	return "", fmt.Errorf("no comment #%d on merge request %s", note, prID)
}

func (a *Adapter) decodeWrittenNote(raw []byte) (*forge.Comment, error) {
	var d map[string]any
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil, err
	}
	c := a.decodeNote(d)
	return &c, nil
}

// decodeWrittenDiscussion reads the note out of the discussion a POST returns.
func (a *Adapter) decodeWrittenDiscussion(raw []byte) (*forge.Comment, error) {
	var d map[string]any
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil, err
	}
	notes := sliceOf(d["notes"])
	if len(notes) == 0 {
		return nil, fmt.Errorf("GitLab created a discussion with no notes in it")
	}
	c := a.decodeNote(mapOf(notes[0]))
	return &c, nil
}

// ResolveComment resolves or unresolves the DISCUSSION the note belongs to.
//
// GitLab resolves a thread, not a note: the per-note endpoint exists but
// rejects a note that is not the discussion's first. Resolving the thread is
// what the web UI does and what `antler comment resolve` means.
func (a *Adapter) ResolveComment(ctx context.Context, repo forge.RepoRef, prID string, commentID int64, resolved bool) (*forge.Comment, error) {
	discussion, err := a.discussionOf(ctx, repo, prID, commentID)
	if err != nil {
		return nil, err
	}
	raw, sent, err := a.send(ctx, "PUT",
		a.base(repo)+"/merge_requests/"+prID+"/discussions/"+discussion,
		url.Values{"resolved": {strconv.FormatBool(resolved)}}, nil)
	if err != nil || !sent {
		return nil, err
	}
	return a.decodeWrittenDiscussion(raw)
}

// PrepareAnchor classifies the line against the real diff and builds GitLab's
// position object.
//
// What it has to defend against is NOT what Bitbucket's rail 12 defends
// against, and the difference was measured rather than assumed:
//
//   - A single-line position is validated by the server. GitLab derives
//     line_code from it and answers 400 -- naming the field -- when it cannot.
//     Sending the wrong fields for a line's kind is rejected too: an added line
//     must carry new_line ALONE, a removed line old_line alone, and an
//     unchanged line both. So the classification below decides which fields to
//     send; it is not a safety net, because the failure is loud.
//   - A RANGE's line_range.line_code is NOT validated. It is stored verbatim,
//     wrong or right, which is the one way a GitLab comment lands nowhere. That
//     half is rail 12 all over again, which is why line_code is computed from
//     the diff model's own numbers rather than from the caller's.
//
// The three SHAs are mandatory and appear on neither the list payload nor the
// create response, so they cost their own request.
func (a *Adapter) PrepareAnchor(ctx context.Context, repo forge.RepoRef, id string, want forge.AnchorRequest) (*forge.PreparedAnchor, error) {
	var mr map[string]any
	if _, _, err := a.c.JSONRaw(ctx, a.base(repo)+"/merge_requests/"+id, nil, &mr); err != nil {
		return nil, err
	}
	refs := mapOf(mr["diff_refs"])
	base, start, head := str(refs["base_sha"]), str(refs["start_sha"]), str(refs["head_sha"])
	if base == "" || start == "" || head == "" {
		return nil, fmt.Errorf("merge request %s carries no diff_refs, so no comment can be anchored to it", id)
	}

	diff, err := a.Diff(ctx, repo, id, want.File, 0, 0)
	if err != nil {
		return nil, err
	}
	file := fileNamed(diff, want.File)
	if file == nil {
		return nil, &forge.FileNotInDiffError{File: want.File, Available: pathsOf(diff)}
	}
	startLine := lineAt(file, want.Line, want.LineType)
	if startLine == nil {
		return nil, &forge.LineNotAnchorableError{
			File: want.File, Line: want.Line, LineType: want.LineType,
			Anchorable: anchorableLines(file, want.LineType),
		}
	}

	pos := jsonorder.New().
		Set("base_sha", base).Set("start_sha", start).Set("head_sha", head).
		Set("old_path", file.SrcPath).Set("new_path", file.Path).
		Set("position_type", "text")
	setLineFields(pos, *startLine)

	target := fmt.Sprintf("on %s:%d (%s)", want.File, want.Line, want.LineType)
	endType := want.LineToType
	if endType == "" {
		endType = want.LineType
	}
	if want.Given && !(want.LineTo == want.Line && endType == want.LineType) {
		endLine := lineAt(file, want.LineTo, endType)
		if endLine == nil {
			return nil, &forge.RangeNotAnchorableError{
				File: want.File,
				Why:  fmt.Sprintf("line %d is not a %s line in this diff", want.LineTo, endType),
			}
		}
		// The range's END is what the position itself points at, matching the
		// single-line shape; line_range carries both ends. This is the same
		// way round as Bitbucket's multilineMarker, and getting it backwards
		// is the mistake neither server reports.
		pos = jsonorder.New().
			Set("base_sha", base).Set("start_sha", start).Set("head_sha", head).
			Set("old_path", file.SrcPath).Set("new_path", file.Path).
			Set("position_type", "text")
		setLineFields(pos, *endLine)
		pos.Set("line_range", jsonorder.New().
			Set("start", lineRangeEnd(file.Path, *startLine)).
			Set("end", lineRangeEnd(file.Path, *endLine)))
		target = fmt.Sprintf("on %s:%d-%d (%s to %s)", want.File, want.Line, want.LineTo, want.LineType, endType)
	}
	return forge.NewPreparedAnchor(target, pos), nil
}

// setLineFields sends exactly the fields the line's own kind calls for.
//
// Measured, not read: an added line with old_line as well is a 400, and an
// unchanged line with new_line alone is a 400 too. Absent means absent -- a
// null would be a value.
func setLineFields(pos *jsonorder.Object, ln forge.Line) {
	switch ln.Type {
	case "added":
		pos.Set("new_line", ln.DestLine)
	case "removed":
		pos.Set("old_line", ln.SourceLine)
	default:
		pos.Set("old_line", ln.SourceLine)
		pos.Set("new_line", ln.DestLine)
	}
}

// lineRangeEnd is one end of a range, with the line_code the server does not
// check.
//
// line_code is SHA1 of the PLAIN new path, then the source and destination line
// numbers -- confirmed against five notes real people wrote through the web UI,
// each reconstructed against its own diff. GitLab's documented example is not
// derivable from its own stated input and was ignored.
func lineRangeEnd(path string, ln forge.Line) *jsonorder.Object {
	o := jsonorder.New().
		Set("line_code", lineCode(path, ln)).
		Set("type", rangeType(ln.Type))
	switch ln.Type {
	case "added":
		o.Set("old_line", nil).Set("new_line", ln.DestLine)
	case "removed":
		o.Set("old_line", ln.SourceLine).Set("new_line", nil)
	default:
		o.Set("old_line", ln.SourceLine).Set("new_line", ln.DestLine)
	}
	return o
}

// rangeType is GitLab's own word for which side a range end sits on. An
// unchanged line carries no type at all, which is what the web UI sends.
func rangeType(lineType string) any {
	switch lineType {
	case "added":
		return "new"
	case "removed":
		return "old"
	}
	return nil
}

func lineCode(path string, ln forge.Line) string {
	return fmt.Sprintf("%x_%d_%d", pathsum.Of([]byte(path)), ln.SourceLine, ln.DestLine)
}

func fileNamed(d *forge.Diff, path string) *forge.FileDiff {
	for i := range d.Files {
		if d.Files[i].Path == path || d.Files[i].SrcPath == path {
			return &d.Files[i]
		}
	}
	return nil
}

func pathsOf(d *forge.Diff) []string {
	out := make([]string, 0, len(d.Files))
	for _, f := range d.Files {
		out = append(out, f.Path)
	}
	sort.Strings(out)
	return out
}

// lineAt finds the line the user named, by the number THEY see in the gutter:
// the destination for an added or unchanged line, the source for a removed one.
// That is the same pairing `antler pr-diff` prints and `--line` takes.
func lineAt(f *forge.FileDiff, n int, lineType string) *forge.Line {
	want := strings.ToLower(lineType)
	for _, h := range f.Hunks {
		for i, ln := range h.Lines {
			if ln.Type != want {
				continue
			}
			if gutter(ln) == n {
				return &h.Lines[i]
			}
		}
	}
	return nil
}

func anchorableLines(f *forge.FileDiff, lineType string) []int {
	want := strings.ToLower(lineType)
	var out []int
	for _, h := range f.Hunks {
		for _, ln := range h.Lines {
			if ln.Type == want {
				out = append(out, gutter(ln))
			}
		}
	}
	return out
}

// gutter is the number a reader sees beside a line.
func gutter(ln forge.Line) int {
	if ln.Type == "removed" {
		return ln.SourceLine
	}
	return ln.DestLine
}

// Capabilities: GitLab has approve and unapprove and no third verdict. Blocking
// a merge is an approval rule or a discussion left unresolved, neither of which
// is a reviewer status, so needs-work is absent rather than mapped onto
// unapproved.
//
// All three "who" filters are declared, each measured on gitlab.com before it
// was (#150, tests/fixtures/prfilter/cases.json). Reviewer had two candidate
// spellings, a login and a numeric id; both work, so the login is sent and no
// id lookup is spent. The two "mine" filters are the same parameters filled
// from this adapter's own Me(). See PRs' own comment. A draft is a title
// prefix (draftTitle), which EditPR rewrites, so marking one ready is declared.
func (a *Adapter) Capabilities() forge.Capabilities {
	return forge.Capabilities{
		Verdicts: []string{"approved", "unapproved"},
		Features: []string{forge.FeatureAuthorMine, forge.FeatureReviewerByLogin, forge.FeatureReviewerMine,
			forge.FeatureDraftEdit},
	}
}

// Words: GitLab closes a merge request it does not merge.
func (a *Adapter) Words() forge.Words {
	return forge.Words{Product: "GitLab", Decline: "close", PR: "MR"}
}
