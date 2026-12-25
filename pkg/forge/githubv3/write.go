package githubv3

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

// send is this adapter's own wrapper round the gate.
//
// A method that finds no Sender fails rather than panicking: an Adapter built
// by New for a read is a legitimate value, and reaching a write through one is
// a programming error worth a message rather than a stack.
func (a *Adapter) send(ctx context.Context, method, path string, q url.Values, body any) ([]byte, bool, error) {
	if a.sender == nil {
		return nil, false, fmt.Errorf("this GitHub adapter was built for reads only; no Sender was supplied")
	}
	return a.sender.Send(ctx, method, path, q, body)
}

// Capabilities declares the verdicts a GitHub reviewer can record.
//
// needs-work is Bitbucket's word for blocking a merge, and GitHub has
// REQUEST_CHANGES, which is the same act -- so unlike GitLab, which has no
// such verdict and refuses it by name, GitHub declares it. Omitting it would
// be inventing a limitation.
//
// "unapproved" is absent, and that absence is real: GitHub has no way to
// withdraw a review once given. The nearest thing is dismissing it, which
// needs the review's own id and a reason and is a different act -- so a
// reviewer who meant to withdraw is told, rather than having it mapped onto a
// neighbouring verdict they did not choose.
//
// The three "who" filters are declared because PRs answers them through the
// repository-scoped search rather than the listing (search.go), and each
// qualifier was measured on api.github.com before it was trusted
// (tests/fixtures/prfilter/cases.json): author: and review-requested: each
// narrow to exactly the computed set, and together they are ANDed.
//
// FeatureDraftEdit is absent too: a pull request already open changes its
// draft state only through GraphQL, which this adapter does not speak, so
// EditPR refuses Draft before any request.
func (a *Adapter) Capabilities() forge.Capabilities {
	return forge.Capabilities{
		Verdicts: []string{"approved", "needs-work"},
		Features: []string{forge.FeatureAuthorMine, forge.FeatureReviewerByLogin, forge.FeatureReviewerMine},
	}
}

// Words: GitHub closes a pull request it does not merge.
func (a *Adapter) Words() forge.Words {
	return forge.Words{Product: "GitHub", Decline: "close", PR: "PR"}
}

// reviewEvent maps a verdict onto GitHub's review event.
//
// Approve and request-changes are the SAME endpoint with a different event,
// not two endpoints -- POST /pulls/{n}/reviews. Unapproving has no event at
// all: GitHub has no "withdraw my approval" verb, and the nearest thing is
// dismissing a review, which needs the review's own id and a message and is a
// different act. It is refused by name rather than approximated.
func reviewEvent(status string) (string, error) {
	switch status {
	case "approved":
		return "APPROVE", nil
	case "needs-work":
		return "REQUEST_CHANGES", nil
	case "unapproved":
		return "", fmt.Errorf("GitHub has no way to withdraw a review once given.\n" +
			"  the nearest thing is dismissing it, which needs the review's id and a reason -- do that in the web UI")
	}
	return "", fmt.Errorf("unknown review status %q", status)
}

func (a *Adapter) Review(ctx context.Context, repo forge.RepoRef, id string, status string) (*forge.Reviewer, error) {
	return a.review(ctx, repo, id, status, "", "")
}

// review records status on commit, or on the current head when it is "".
func (a *Adapter) review(ctx context.Context, repo forge.RepoRef, id, status, commit, message string) (*forge.Reviewer, error) {
	base, err := a.base(repo)
	if err != nil {
		return nil, err
	}
	event, err := reviewEvent(status)
	if err != nil {
		return nil, err
	}
	body := map[string]any{"event": event}
	if commit != "" {
		body["commit_id"] = commit
	}
	if message != "" {
		body["body"] = message
	}
	raw, sent, err := a.send(ctx, "POST", base+"/pulls/"+url.PathEscape(id)+"/reviews", nil,
		body)
	if err != nil || !sent {
		return nil, err
	}
	var w struct {
		User  *wireUser `json:"user"`
		State string    `json:"state"`
	}
	if err := json.Unmarshal(raw, &w); err != nil {
		return nil, err
	}
	return &forge.Reviewer{
		User:     w.User.toUser(a.source),
		Approved: status == "approved",
		Status:   status,
	}, nil
}

// mergeMethods is the order a default is taken in: the first the repository
// allows. It is also the whole vocabulary --method accepts, which are GitHub's
// own merge_method values.
var mergeMethods = []string{"merge", "squash", "rebase"}

// ChooseMergeMethod settles which merge_method a merge sends.
//
// A repository may switch off any of the three, and a merge that names none is
// answered 405 by a squash-only or rebase-only one, with no way for the person
// to choose -- so the default is read from the repository's own settings rather
// than assumed. Absent is not false: the three flags come back only to a token
// with push access, and one that is missing rules nothing out, so a missing
// flag is treated as allowed and, when none were reported at all, nothing is
// sent and the server decides as it always did.
//
// Measured on github.com (2026-12-10, a repository allowing all three, a token
// with push access): the three flags came back, the default sent "merge", and
// merge, squash and rebase each landed on the base branch as named.
func (a *Adapter) ChooseMergeMethod(ctx context.Context, repo forge.RepoRef, want string) (string, bool, error) {
	if want != "" {
		known := false
		for _, m := range mergeMethods {
			known = known || m == want
		}
		if !known {
			return "", false, fmt.Errorf("merge method %q is not one of merge, squash or rebase", want)
		}
	}
	base, err := a.base(repo)
	if err != nil {
		return "", false, err
	}
	var r struct {
		Merge  *bool `json:"allow_merge_commit"`
		Squash *bool `json:"allow_squash_merge"`
		Rebase *bool `json:"allow_rebase_merge"`
	}
	if _, _, err := a.c.JSONRaw(ctx, base, nil, &r); err != nil {
		return "", false, err
	}
	flag := map[string]*bool{"merge": r.Merge, "squash": r.Squash, "rebase": r.Rebase}
	var allowed []string
	reported := false
	for _, m := range mergeMethods {
		reported = reported || flag[m] != nil
		if flag[m] == nil || *flag[m] {
			allowed = append(allowed, m)
		}
	}
	if want != "" {
		if f := flag[want]; f != nil && !*f {
			return "", false, fmt.Errorf("%s allows merge method %s only; %s is switched off in its settings",
				repo, strings.Join(allowed, ", "), want)
		}
		return want, false, nil
	}
	if !reported {
		return "", true, nil
	}
	if len(allowed) == 0 {
		return "", true, fmt.Errorf("%s allows no merge method; every one is switched off in its settings", repo)
	}
	return allowed[0], true, nil
}

// Merge merges the pull request with the repository's default method, for a
// caller that has no flag to pass -- the TUI's merge is one, and a squash-only
// repository would otherwise fail there with a bare 405.
func (a *Adapter) Merge(ctx context.Context, repo forge.RepoRef, id string, message string) error {
	m, _, err := a.ChooseMergeMethod(ctx, repo, "")
	if err != nil {
		return err
	}
	return a.MergeWith(ctx, repo, id, message, m)
}

// MergeWith merges the pull request with method, which ChooseMergeMethod has
// already judged; "" sends no merge_method.
func (a *Adapter) MergeWith(ctx context.Context, repo forge.RepoRef, id string, message string, method string) error {
	return a.merge(ctx, repo, id, message, method, "")
}

// merge merges, for head only when it is not "".
func (a *Adapter) merge(ctx context.Context, repo forge.RepoRef, id, message, method, head string) error {
	base, err := a.base(repo)
	if err != nil {
		return err
	}
	body := map[string]any{}
	if message != "" {
		body["commit_title"] = message
	}
	if method != "" {
		body["merge_method"] = method
	}
	if head != "" {
		body["sha"] = head
	}
	_, _, err = a.send(ctx, "PUT", base+"/pulls/"+url.PathEscape(id)+"/merge", nil, body)
	return err
}

// SetState opens or closes a pull request, and reports the state it ended in.
//
// GitHub has no "declined" of its own: closing is closing, and a closed pull
// request that was never merged is what this model calls declined. Merging is
// NOT reachable from here -- it is Merge's job -- so a caller asking for
// "merged" is refused rather than silently closing it, which would be the
// opposite of what was asked.
func (a *Adapter) SetState(ctx context.Context, repo forge.RepoRef, id string, want string) (string, error) {
	base, err := a.base(repo)
	if err != nil {
		return "", err
	}
	var state string
	switch want {
	case "declined", "closed":
		state = "closed"
	case "open", "reopen":
		state = "open"
	case "merged":
		return "", fmt.Errorf("a pull request is merged by merging it, not by setting its state")
	default:
		return "", fmt.Errorf("unknown state %q", want)
	}
	raw, sent, err := a.send(ctx, "PATCH", base+"/pulls/"+url.PathEscape(id), nil,
		map[string]any{"state": state})
	// Not sent answers "", never want: --dry-run printed the request and sent
	// nothing, and the state that was asked for is not a state the pull
	// request is in. Handed back, the CLI printed "is now DECLINED" under
	// "[dry-run] nothing was sent." and --json emitted it as the outcome.
	if err != nil || !sent {
		return "", err
	}
	var w wirePR
	if err := json.Unmarshal(raw, &w); err != nil {
		return "", err
	}
	return state, nil
}

// Watch is refused by name, and the reason is that it could not be confirmed.
//
// A per-issue subscription endpoint -- /repos/{owner}/{repo}/issues/{n}/
// subscription -- is NOT in GitHub's published description, which documents
// 819 paths including /repos/{owner}/{repo}/subscription and three other
// subscription endpoints. Probing it returned 404, which is ambiguous: that
// endpoint answers 404 for "not subscribed" as well as for "no such thing".
//
// Two ambiguous signals is not enough to ship a write on. Watching the
// REPOSITORY is documented and works, but it is a different act -- it
// subscribes to everything, not to this one pull request -- and mapping one
// onto the other is the false equivalence Capabilities exists to prevent.
//
// This refusal is a statement about what was verified, not about what exists.
// If somebody confirms the endpoint against a live account, it lands with a
// recorded measurement like every other write here.
func (a *Adapter) Watch(ctx context.Context, repo forge.RepoRef, id string, on bool) error {
	verb := "watch"
	if !on {
		verb = "unwatch"
	}
	return fmt.Errorf("antler cannot %s a single GitHub pull request.\n"+
		"  a per-issue subscription is not in GitHub's published API, and watching the whole\n"+
		"  repository is a different thing -- do it from the pull request's page", verb)
}

// draftTitle is not a thing on GitHub: unlike GitLab, where a draft is a title
// prefix, GitHub carries `draft` as a field -- but only on CREATE. Converting
// an existing pull request to or from a draft is a GraphQL mutation, which
// this adapter does not speak, so EditPR refuses it by name.
func (a *Adapter) CreatePR(ctx context.Context, repo forge.RepoRef, in forge.CreateIntent) (*forge.PullRequest, error) {
	base, err := a.base(repo)
	if err != nil {
		return nil, err
	}
	// GitHub's head and base are branch NAMES; the intent carries full refs,
	// which is what Bitbucket reads. GitLab strips the prefix for the same
	// reason. Unmeasured whether GitHub would resolve "refs/heads/x" itself,
	// so it is not asked to.
	body := map[string]any{
		"title": in.Title,
		"head":  strings.TrimPrefix(in.Source, "refs/heads/"),
		"base":  strings.TrimPrefix(in.Target, "refs/heads/"),
	}
	if in.Description != "" {
		body["body"] = in.Description
	}
	if in.Draft {
		body["draft"] = true
	}
	raw, sent, err := a.send(ctx, "POST", base+"/pulls", nil, body)
	if err != nil || !sent {
		return nil, err
	}
	var w wirePR
	if err := json.Unmarshal(raw, &w); err != nil {
		return nil, err
	}
	pr := a.toPR(repo, w)
	// Reviewers are a second request: GitHub's create endpoint takes none.
	// Requested separately so a failure to request a reviewer does not lose
	// the pull request that was already created.
	if len(in.Reviewers) > 0 {
		_, _, _ = a.send(ctx, "POST", base+"/pulls/"+strconv.FormatInt(w.Number, 10)+"/requested_reviewers", nil,
			map[string]any{"reviewers": in.Reviewers})
	}
	return &pr, nil
}

// EditPR changes a pull request's title, description or reviewers.
//
// **There is no rail 11 here.** GitHub's PATCH is a patch: omitting a field
// leaves it alone, so a nil EditIntent field sends nothing. Bitbucket reads an
// omitted `reviewers` as "clear the list" and its adapter carries the current
// list forward; doing that here would be the same mistake arrived at from the
// other direction, and sending [] would clear them.
//
// Reviewers are not part of the PATCH at all on GitHub -- they have their own
// endpoint -- which is a third shape again.
func (a *Adapter) EditPR(ctx context.Context, repo forge.RepoRef, id string, in forge.EditIntent) (*forge.PullRequest, error) {
	base, err := a.base(repo)
	if err != nil {
		return nil, err
	}
	if in.Draft != nil {
		return nil, fmt.Errorf("GitHub cannot change a pull request's draft state over the REST API.\n" +
			"  it is a GraphQL mutation; use the web UI, or open it as a draft in the first place")
	}
	body := map[string]any{}
	if in.Title != nil {
		body["title"] = *in.Title
	}
	if in.Description != nil {
		body["body"] = *in.Description
	}
	// The last response that carried a pull request is the updated one, and
	// both endpoints return it -- so there is no read-back. Bitbucket needs
	// one because rail 11 makes it re-send the reviewers it just read; GitHub
	// needs neither, and an extra request is an extra thing to fail after the
	// change already landed.
	var last []byte
	var sent bool
	if len(body) > 0 {
		raw, ok, err := a.send(ctx, "PATCH", base+"/pulls/"+url.PathEscape(id), nil, body)
		if err != nil {
			return nil, err
		}
		last, sent = raw, ok
	}
	// A removal is its own request: Reviewers only ever POSTs, so a name
	// missing from it is not taken off here the way a list host's PUT takes
	// it off (#218).
	if len(in.RemoveReviewers) > 0 {
		raw, ok, err := a.send(ctx, "DELETE", base+"/pulls/"+url.PathEscape(id)+"/requested_reviewers", nil,
			map[string]any{"reviewers": in.RemoveReviewers})
		if err != nil {
			return nil, err
		}
		last, sent = raw, ok
	}
	if len(in.Reviewers) > 0 {
		raw, ok, err := a.send(ctx, "POST", base+"/pulls/"+url.PathEscape(id)+"/requested_reviewers", nil,
			map[string]any{"reviewers": in.Reviewers})
		if err != nil {
			return nil, err
		}
		last, sent = raw, ok
	}
	if !sent || len(last) == 0 {
		// --dry-run printed the request and sent nothing, or the intent asked
		// for no change at all. Either way there is no pull request to decode,
		// and inventing one would make a preview look like a result.
		return nil, nil
	}
	var w wirePR
	if err := json.Unmarshal(last, &w); err != nil {
		return nil, err
	}
	pr := a.toPR(repo, w)
	return &pr, nil
}

// githubAnchor is the wire shape of a validated anchor. Unexported, inside an
// unexported type: a caller that could read it could build one.
type githubAnchor struct {
	Path      string
	Line      int
	Side      string
	StartLine int
	StartSide string
	CommitID  string
}

// PrepareAnchor validates the anchor against the real diff BEFORE the user is
// asked to confirm. See anchor.go for what the rules are and how they were
// measured.
func (a *Adapter) PrepareAnchor(ctx context.Context, repo forge.RepoRef, id string, want forge.AnchorRequest) (*forge.PreparedAnchor, error) {
	// Narrowed to the file, so the paged read stops at the page holding it
	// (diff.go); a file in no page comes back as Diff's own refusal, which
	// says whether the list it searched was whole.
	d, err := a.Diff(ctx, repo, id, want.File, 0, 0)
	if err != nil {
		return nil, err
	}
	// GitHub's `line` is the END of a range and `start_line` the beginning,
	// and it refuses an inverted one. A caller naming them the other way round
	// -- "from 7 to 5" -- is a legible thing to type and means the same range,
	// so the two are ordered here rather than refused.
	//
	// A one-line range degrades to a single-line anchor, which is what
	// AnchorRequest.Given exists to distinguish: LineTo == Line cannot say
	// whether a range was asked for at all.
	endLine, endType := want.Line, want.LineType
	startLine, startType := 0, ""
	if want.Given && want.LineTo > 0 && want.LineTo != want.Line {
		startLine, startType = want.Line, want.LineType
		endLine, endType = want.LineTo, want.LineToType
		if startLine > endLine {
			startLine, endLine = endLine, startLine
			startType, endType = endType, startType
		}
	}
	side := sideFor(endType)
	startSide := side
	if startLine > 0 {
		startSide = sideFor(startType)
	}
	want.Line = endLine
	if err := PrepareAnchor(d, want.File, startLine, want.Line, startSide, side); err != nil {
		return nil, err
	}
	sha, err := a.headSHA(ctx, repo, id)
	if err != nil {
		return nil, err
	}
	target := fmt.Sprintf("%s line %d", want.File, want.Line)
	if startLine > 0 {
		target = fmt.Sprintf("%s lines %d-%d", want.File, startLine, want.Line)
	}
	return forge.NewPreparedAnchor(target, githubAnchor{
		Path: want.File, Line: want.Line, Side: side,
		StartLine: startLine, StartSide: startSide, CommitID: sha,
	}), nil
}

// sideFor is which side of the diff a line of this kind lives on. It is the
// measured rule from anchor.go, applied to the model's own line type.
//
// Case-INSENSITIVE, and that is the whole point rather than tidiness. Two
// vocabularies reach this: the diff model's, which is lowercase ("removed"),
// and the CLI flag's, which is uppercase ("REMOVED" -- see lineTypeChoices).
// An exact comparison against one of them silently answered RIGHT for the
// other, so `--line-type REMOVED` emitted side RIGHT -- byte-identical to the
// default. Line N on the right is a DIFFERENT line of code from line N on the
// left, and GitHub accepts it, so the comment landed on the wrong code with
// no error. That is the silent misanchor rail 12 exists to prevent.
func sideFor(lineType string) string {
	if strings.EqualFold(lineType, "removed") {
		return SideLeft
	}
	return SideRight
}

// CommentPR adds a comment, anchored or not.
//
// An anchored comment and a conversation comment are different endpoints,
// because on GitHub they are different things: one lives on the pull request's
// review, the other on the issue underneath it.
func (a *Adapter) CommentPR(ctx context.Context, repo forge.RepoRef, id string, in forge.CommentIntent) (*forge.Comment, error) {
	base, err := a.base(repo)
	if err != nil {
		return nil, err
	}
	if in.Anchor == nil && in.ReplyTo == 0 {
		raw, sent, err := a.send(ctx, "POST", base+"/issues/"+url.PathEscape(id)+"/comments", nil,
			map[string]any{"body": in.Body})
		if err != nil || !sent {
			return nil, err
		}
		return a.decodeComment(raw)
	}
	body := map[string]any{"body": in.Body}
	if in.ReplyTo != 0 {
		body["in_reply_to"] = in.ReplyTo
	} else {
		w, ok := in.Anchor.Wire().(githubAnchor)
		if !ok {
			return nil, fmt.Errorf("this anchor was not prepared by the GitHub adapter")
		}
		body["path"] = w.Path
		body["line"] = w.Line
		body["side"] = w.Side
		body["commit_id"] = w.CommitID
		if w.StartLine > 0 {
			body["start_line"] = w.StartLine
			body["start_side"] = w.StartSide
		}
	}
	raw, sent, err := a.send(ctx, "POST", base+"/pulls/"+url.PathEscape(id)+"/comments", nil, body)
	if err != nil || !sent {
		return nil, err
	}
	return a.decodeComment(raw)
}

func (a *Adapter) decodeComment(raw []byte) (*forge.Comment, error) {
	var w wireComment
	if err := json.Unmarshal(raw, &w); err != nil {
		return nil, err
	}
	c := a.toComment(w)
	return &c, nil
}

// ResolveComment is refused by name.
//
// A review thread's resolution state is reachable only through GitHub's
// GraphQL API -- there is no REST endpoint for it at all, which is why
// Comments reports no resolved state either. Refusing here is the same act as
// gitlabv4 refusing needs-work: a declared absence beats a request that comes
// back as a 404 about something else.
func (a *Adapter) ResolveComment(ctx context.Context, repo forge.RepoRef, prID string, commentID int64, resolved bool) (*forge.Comment, error) {
	verb := "resolve"
	if !resolved {
		verb = "unresolve"
	}
	return nil, fmt.Errorf("GitHub cannot %s a review thread over the REST API; it is a GraphQL mutation.\n"+
		"  the thread is at %s", verb, strings.TrimSuffix(a.webURL(repo, 0), "/0"))
}
