package bitbucketv1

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
	"github.com/bppdddqqqq/antler/pkg/jsonorder"
	"github.com/bppdddqqqq/antler/pkg/transport"
	"github.com/bppdddqqqq/antler/pkg/transport/web"
)

// The write half of the adapter. Every method here takes an intent and owns
// the requests that carry it out; none of them decides whether a request may
// be sent, which is the Sender's job and through it the gate's.
//
// A method that finds no Sender fails rather than panicking: an Adapter built
// by (*Env).code for a read is a legitimate value, and reaching a write
// through one is a programming error worth a message rather than a stack.
func (a *Adapter) send(ctx context.Context, method, path string, q url.Values, body any) ([]byte, bool, error) {
	if a.sender == nil {
		return nil, false, fmt.Errorf("this Bitbucket adapter was built for reads only; no Sender was supplied")
	}
	return a.sender.Send(ctx, method, path, q, body)
}

// reviewStatus maps the normalised verb onto Bitbucket's own word.
//
// The normalised vocabulary is Reviewer.Status', so this is the only place the
// server's spelling appears on the write path.
var reviewStatus = map[string]string{
	"approved":   "APPROVED",
	"needs-work": "NEEDS_WORK",
	"unapproved": "UNAPPROVED",
}

func (a *Adapter) Review(ctx context.Context, repo forge.RepoRef, id string, status string) (*forge.Reviewer, error) {
	base, err := a.base(repo)
	if err != nil {
		return nil, err
	}
	want, ok := reviewStatus[status]
	if !ok {
		return nil, fmt.Errorf("review status %q is not one of approved, needs-work, unapproved", status)
	}
	me, err := a.Me(ctx)
	if err != nil {
		return nil, err
	}
	slug, err := a.meSlug(ctx, base, id, me.Name)
	if err != nil {
		return nil, err
	}
	// Insertion order, not a map: the dry-run line prints this body and is
	// diffed against the Python implementation's, which emits user before status.
	body := jsonorder.New().
		Set("user", jsonorder.New().Set("name", me.Name)).
		Set("status", want)
	raw, sent, err := a.send(ctx, "PUT", base+"/pull-requests/"+id+"/participants/"+url.PathEscape(slug), nil, body)
	if err != nil || !sent {
		return nil, err
	}
	// The server echoes the status it stored. It is not assumed to equal what
	// was asked for: a reviewer Bitbucket does not consider a participant is
	// added by this call, and the echo is the only report of what it became.
	var d map[string]any
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &d)
	}
	got := str(d["status"])
	if got == "" {
		got = want
	}
	return &forge.Reviewer{
		User:     forge.User{Name: me.Name, DisplayName: me.DisplayName},
		Approved: got == "APPROVED",
		Status:   normaliseReviewStatus(got),
	}, nil
}

func (a *Adapter) Merge(ctx context.Context, repo forge.RepoRef, id string, message string) error {
	return a.merge(ctx, repo, id, message, "")
}

// merge merges, refusing when head is not "" and is no longer the source.
func (a *Adapter) merge(ctx context.Context, repo forge.RepoRef, id, message, head string) error {
	base, err := a.base(repo)
	if err != nil {
		return err
	}
	// Bitbucket's merge is optimistically locked on the PR's version, so the
	// version is read here rather than taken from a caller. That read is also
	// why `version` appears in no type in pkg/forge: it is Bitbucket
	// bookkeeping with no GitLab equivalent, and a shared type carrying it
	// would invite a caller to pass one.
	d, err := a.rawPR(ctx, base, id)
	if err != nil {
		return err
	}
	if head != "" && headOf(d) != head {
		return forge.ErrHeadMoved
	}
	// The version travels twice, in the query and in the body, because that is
	// what the Python implementation sends and the request is the contract.
	body := jsonorder.New().Set("version", num(d["version"]))
	if message != "" {
		body.Set("message", message)
	}
	_, _, err = a.send(ctx, "POST", base+"/pull-requests/"+id+"/merge",
		url.Values{"version": {fmt.Sprint(num(d["version"]))}}, body)
	return err
}

// SetState declines or reopens, which on Bitbucket are two endpoints rather
// than a field.
func (a *Adapter) SetState(ctx context.Context, repo forge.RepoRef, id string, want string) (string, error) {
	base, err := a.base(repo)
	if err != nil {
		return "", err
	}
	var action string
	switch want {
	case "declined":
		action = "decline"
	case "open":
		action = "reopen"
	default:
		return "", fmt.Errorf("state %q is not one of declined, open", want)
	}
	d, err := a.rawPR(ctx, base, id)
	if err != nil {
		return "", err
	}
	raw, sent, err := a.send(ctx, "POST", base+"/pull-requests/"+id+"/"+action,
		url.Values{"version": {fmt.Sprint(int64(num(d["version"])))}}, nil)
	if err != nil || !sent {
		return "", err
	}
	var got map[string]any
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &got)
	}
	return normaliseState(str(got["state"])), nil
}

func (a *Adapter) Watch(ctx context.Context, repo forge.RepoRef, id string, on bool) error {
	base, err := a.base(repo)
	if err != nil {
		return err
	}
	method := "DELETE"
	if on {
		method = "POST"
	}
	_, _, err = a.send(ctx, method, base+"/pull-requests/"+id+"/watch", nil, nil)
	return err
}

// rawPR reads the pull request as the server sends it, for the two fields the
// model deliberately does not carry: `version`, and anything a write needs to
// echo back in the server's own words.
func (a *Adapter) rawPR(ctx context.Context, base, id string) (map[string]any, error) {
	var d map[string]any
	if _, _, err := a.c.JSONRaw(ctx, base+"/pull-requests/"+id, nil, &d); err != nil {
		return nil, err
	}
	return d, nil
}

// Me is the account the credential belongs to.
//
// Bitbucket Data Center has no /myself endpoint: the login comes back in the
// X-AUSERNAME response header of any authenticated request, so this asks for
// one project and reads the header off it. Memoised, because one run is one
// process and a write asks twice -- once for the command's self-approval
// refusal, once for the request itself.
func (a *Adapter) Me(ctx context.Context) (forge.User, error) {
	a.meMu.Lock()
	defer a.meMu.Unlock()
	if a.me != nil {
		return *a.me, nil
	}
	var discard any
	hdr, err := a.c.JSONWithHeaders(ctx, "/rest/api/1.0/projects", url.Values{"limit": {"1"}}, &discard)
	if err != nil {
		return forge.User{}, err
	}
	who := hdr.Get("X-AUSERNAME")
	if who == "" || who == "anonymous" {
		return forge.User{}, fmt.Errorf("could not determine the Bitbucket user for this PAT")
	}
	if unquoted, err := url.QueryUnescape(who); err == nil {
		who = unquoted
	}
	// Source, because a login means nothing without the server it belongs to
	// -- the rule forge.User carries. Me is one of two places that builds a
	// User outside decodeUser, so it is one of two that has to remember.
	u := forge.User{Name: who, Source: a.source}
	a.me = &u
	return u, nil
}

// usersPageSize and usersMaxPages bound meSlug's walk of the user directory.
// filter is a substring match over login, display name and e-mail, so a short
// login's own record can sit behind many other people's. Fifty pages is the
// cap this adapter's other walks use (feedMaxPages); running out of them is
// the login fallback, not a refusal.
const (
	usersPageSize = 100
	usersMaxPages = 50
)

// meSlug is the credential's user SLUG, which is what the participants
// endpoint addresses (the vendored spec names its segment userSlug). A slug is
// the server's own rewrite of the login -- an e-mail-style or mixed-case login
// does not survive into it -- so it is read from the server and never derived
// by a string rule. It is looked for in three places, in order:
//
//  1. the pull request's own author, reviewers and participants, which carry
//     user.slug -- the common case, a reviewer giving a verdict, costs one
//     read of the pull request and no directory;
//  2. the user directory, filtered by the login and paged, bounded;
//  3. the login itself, which is what every review sent before the slug was
//     looked up, with a note saying so.
//
// The third is safe where a guess usually is not: the endpoint sets only the
// CALLER's own status whatever the segment says, so a wrong one can only be
// refused, never land on somebody else. It is also what keeps the lookup from
// refusing a verdict that used to work: some accounts the pull-request API
// accepts are invisible to the directory (resolveUser's comment), and a PAT
// may be refused the directory while it may review.
//
// A slug found is memoised beside Me, for Me's reason; so is the directory's
// "none", so a second review in one process reads only the pull request again.
func (a *Adapter) meSlug(ctx context.Context, base, id, login string) (string, error) {
	a.meMu.Lock()
	defer a.meMu.Unlock()
	if a.meSlugVal != "" {
		return a.meSlugVal, nil
	}
	if slug := a.slugOnPR(ctx, base, id, login); slug != "" {
		a.meSlugVal = slug
		return slug, nil
	}
	if a.meSlugMiss == "" {
		slug, miss, err := a.slugInDirectory(ctx, login)
		if err != nil {
			return "", err
		}
		if slug != "" {
			a.meSlugVal = slug
			return slug, nil
		}
		a.meSlugMiss = miss
	}
	a.notes = append(a.notes, fmt.Sprintf(
		"no user slug for %q on the pull request, and %s; addressing the review by the login, which the server accepts wherever the two are the same",
		login, a.meSlugMiss))
	return login, nil
}

// slugMatch keeps the best record for a login across several lists: an exact
// login wins outright, and a case-folded one is kept in case none does
// (logins are case-insensitive on the server). A record without a slug is no
// answer.
type slugMatch struct{ login, exact, folded string }

func (m *slugMatch) see(name, slug string) {
	switch {
	case slug == "":
	case name == m.login:
		if m.exact == "" {
			m.exact = slug
		}
	case m.folded == "" && strings.EqualFold(name, m.login):
		m.folded = slug
	}
}

func (m *slugMatch) best() string {
	if m.exact != "" {
		return m.exact
	}
	return m.folded
}

// slugOnPR is the slug the pull request lists beside the login, or "". A read
// that fails is "" too: this is only the first place to look, and the write
// after it reports a server that cannot answer.
func (a *Adapter) slugOnPR(ctx context.Context, base, id, login string) string {
	d, err := a.rawPR(ctx, base, id)
	if err != nil {
		return ""
	}
	m := slugMatch{login: login}
	entries := append([]any{d["author"]}, sliceOf(d["reviewers"])...)
	for _, raw := range append(entries, sliceOf(d["participants"])...) {
		e, _ := raw.(map[string]any)
		u, _ := e["user"].(map[string]any)
		m.see(str(u["name"]), str(u["slug"]))
	}
	return m.best()
}

// slugInDirectory walks the directory's filtered pages for the login. It
// answers a slug, or "" and why there is none -- including a directory that
// will not answer this PAT (401, 403, 404), which is the login fallback's
// case and so not an error. A 401 here in particular is not "the PAT is
// invalid": the same PAT has just read the pull request. Anything else (a
// 5xx, an HTML portal) is an error, because it is no answer at all.
func (a *Adapter) slugInDirectory(ctx context.Context, login string) (slug, miss string, err error) {
	m := slugMatch{login: login}
	start := 0
	for n := 0; n < usersMaxPages; n++ {
		q := url.Values{"filter": {login}, "limit": {strconv.Itoa(usersPageSize)}}
		if start > 0 {
			q.Set("start", strconv.Itoa(start))
		}
		var page struct {
			Values []struct {
				Name string `json:"name"`
				Slug string `json:"slug"`
			} `json:"values"`
			IsLastPage    bool `json:"isLastPage"`
			NextPageStart *int `json:"nextPageStart"`
		}
		if _, _, err := a.c.JSONRaw(ctx, "/rest/api/1.0/users", q, &page); err != nil {
			if code := directoryRefusal(err); code != 0 {
				return "", fmt.Sprintf("the user directory answered HTTP %d", code), nil
			}
			return "", "", err
		}
		for _, v := range page.Values {
			m.see(v.Name, v.Slug)
		}
		if m.exact != "" {
			return m.exact, "", nil
		}
		// A start that does not advance would ask for the same page forever.
		if page.IsLastPage || page.NextPageStart == nil || *page.NextPageStart <= start {
			if s := m.best(); s != "" {
				return s, "", nil
			}
			return "", "the user directory lists nobody by that login", nil
		}
		start = *page.NextPageStart
	}
	if s := m.best(); s != "" {
		return s, "", nil
	}
	return "", fmt.Sprintf("the user directory lists nobody by that login in its first %d matches", usersMaxPages*usersPageSize), nil
}

// directoryRefusal is the status behind a directory read the server answered
// with a refusal rather than a failure, or 0. The transport words a 401 and
// a 404 as sentences of their own rather than a StatusError, hence the two
// errors.Is.
func directoryRefusal(err error) int {
	switch {
	case errors.Is(err, transport.ErrBadToken):
		return web.StatusUnauthorized
	case errors.Is(err, transport.ErrNotFound):
		return web.StatusNotFound
	case transport.StatusOf(err) == web.StatusForbidden:
		return web.StatusForbidden
	}
	return 0
}

// TakeWriteNotes satisfies forge.WriteNoter.
func (a *Adapter) TakeWriteNotes() []string {
	a.meMu.Lock()
	defer a.meMu.Unlock()
	out := a.notes
	a.notes = nil
	return out
}

// reviewerBody is Bitbucket's reviewer shape: a list of {"user": {"name": n}}.
//
// The names are sorted because Bitbucket treats reviewers as a set, but it
// lists a PR's reviewers (and a group's members) in a different order on each
// GET. EditPR re-sends that list (rail 11), so the body followed the server's
// order: a queued write's preview, which is re-checked just before it is sent,
// never matched the one the person approved, and the send was refused.
func reviewerBody(names []string) []any {
	names = append([]string(nil), names...)
	sort.Strings(names)
	out := make([]any, 0, len(names))
	for _, n := range names {
		out = append(out, jsonorder.New().Set("user", jsonorder.New().Set("name", n)))
	}
	return out
}

func (a *Adapter) CreatePR(ctx context.Context, repo forge.RepoRef, in forge.CreateIntent) (*forge.PullRequest, error) {
	base, err := a.base(repo)
	if err != nil {
		return nil, err
	}
	seg := repo.Segments()
	ref := jsonorder.New().Set("slug", seg[1]).Set("project", jsonorder.New().Set("key", seg[0]))
	body := jsonorder.New().
		Set("title", in.Title).
		Set("fromRef", jsonorder.New().Set("id", in.Source).Set("repository", ref)).
		Set("toRef", jsonorder.New().Set("id", in.Target).Set("repository", ref)).
		Set("reviewers", reviewerBody(in.Reviewers))
	// Sent only when there is one, matching what the Python implementation builds: an empty
	// description is not the same request as no description, and the dry-run
	// line that prints this body is diffed.
	if in.Description != "" {
		body.Set("description", in.Description)
	}
	// Only when asked, for the same reason: a create that is not a draft
	// stays the request it always was.
	if in.Draft {
		body.Set("draft", true)
	}
	raw, sent, err := a.send(ctx, "POST", base+"/pull-requests", nil, body)
	if err != nil || !sent {
		return nil, err
	}
	return a.decodeWritten(repo, raw)
}

// EditPR is rail 11, and the reason CodeWriter takes an intent.
//
// Bitbucket reads an OMITTED `reviewers` array on this endpoint as "clear the
// list", so a PUT carrying only a description silently strips every reviewer
// off the pull request -- verified the hard way on PR #854, which lost all
// eight. The list is therefore read and re-sent here, where a caller cannot
// forget it, rather than in each command that edits.
//
// A nil field on the intent means "leave this alone", which is what makes that
// possible: the adapter can tell "no new reviewers" from "no reviewers".
func (a *Adapter) EditPR(ctx context.Context, repo forge.RepoRef, id string, in forge.EditIntent) (*forge.PullRequest, error) {
	base, err := a.base(repo)
	if err != nil {
		return nil, err
	}
	d, err := a.rawPR(ctx, base, id)
	if err != nil {
		return nil, err
	}
	title := str(d["title"])
	if in.Title != nil {
		title = *in.Title
	}
	draft, _ := d["draft"].(bool)
	if in.Draft != nil {
		draft = *in.Draft
	}
	keep := in.Reviewers
	if keep == nil {
		for _, raw := range sliceOf(d["reviewers"]) {
			r, _ := raw.(map[string]any)
			u, _ := r["user"].(map[string]any)
			if n := str(u["name"]); n != "" {
				keep = append(keep, n)
			}
		}
	}
	body := jsonorder.New().
		Set("version", num(d["version"])).
		Set("title", title).
		Set("draft", draft).
		Set("reviewers", reviewerBody(keep))
	// The description is echoed back whenever the pull request had one, even
	// when this edit is not about it -- the same reason the reviewers are.
	// The Python implementation sends it "whenever it is not None", which comes to: unless
	// the PR had none and none was given.
	switch {
	case in.Description != nil:
		body.Set("description", *in.Description)
	case d["description"] != nil:
		body.Set("description", str(d["description"]))
	}
	raw, sent, err := a.send(ctx, "PUT", base+"/pull-requests/"+id, nil, body)
	if err != nil || !sent {
		return nil, err
	}
	return a.decodeWritten(repo, raw)
}

// decodeWritten turns a write's own response into the model, so a command can
// report what the server stored rather than what it asked for.
func (a *Adapter) decodeWritten(repo forge.RepoRef, raw []byte) (*forge.PullRequest, error) {
	var d map[string]any
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil, err
	}
	pr := a.decodePR(repo, d)
	return &pr, nil
}

// PrepareAnchor is rail 12: an anchor is validated against the pull request's
// real diff before anything is sent, because Bitbucket does not reject a bad
// one -- it accepts it and the comment hangs nowhere.
//
// It is a separate call from CommentPR, and the CLI makes it before the
// confirmation prompt: a refusal has to come before the user is asked to
// confirm, both because asking and then refusing is worse and because the
// output order is graded.
func (a *Adapter) PrepareAnchor(ctx context.Context, repo forge.RepoRef, id string, want forge.AnchorRequest) (*forge.PreparedAnchor, error) {
	base, err := a.base(repo)
	if err != nil {
		return nil, err
	}
	// One fetch, both views of it: the index answers "is this line
	// anchorable", the hunk sequence answers "is this range contiguous".
	// Asking the server twice for the same diff would let the two halves of
	// one validation disagree about it.
	var payload map[string]any
	if _, _, err := a.c.JSONRaw(ctx, base+"/pull-requests/"+id+"/diff",
		url.Values{"contextLines": {strconv.Itoa(diffContext)}}, &payload); err != nil {
		return nil, err
	}
	index := indexDiff(payload)
	// source is the payload the file was found in. The range check below
	// reads its hunks from the same one: the whole-PR payload has none for a
	// file only the per-file diff carried, and every range on it was refused.
	source := payload
	if !index.has(want.File) {
		// The whole-PR diff is capped by a payload budget, and past it a file
		// is absent from the response entirely. On a generated-heavy PR the
		// cap is eaten by paths that sort before src/, so every src/ anchor
		// was refused for a file that really is in the diff. Ask for the one
		// file instead -- on ANY miss, not only one the payload owns up to: a
		// Data Center server left files out of a 601-file pull request's diff
		// with no `truncated` to say so. It costs one request, and only on
		// what would otherwise be a refusal. A failure here is not fatal: the
		// whole-PR payload is still the answer, just a worse one.
		var scoped map[string]any
		if _, _, err := a.c.JSONRaw(ctx, base+"/pull-requests/"+id+"/diff/"+quotePath(want.File),
			url.Values{"contextLines": {strconv.Itoa(diffContext)}}, &scoped); err != nil {
			scoped = nil
		}
		if s := indexDiff(scoped); s.has(want.File) {
			index, source = s, scoped
		}
	}
	if !index.has(want.File) {
		return nil, &forge.FileNotInDiffError{File: want.File, Available: index.paths(), Truncated: diffCut(payload)}
	}
	anchorable := index.lines(want.File, want.LineType)
	if !containsInt(anchorable, want.Line) {
		return nil, &forge.LineNotAnchorableError{
			File: want.File, Line: want.Line, LineType: want.LineType, Anchorable: anchorable,
		}
	}
	end, endType := want.Line, want.LineType
	var span *jsonorder.Object
	// A --line-to equal to --line is a range of one, and degrades to the plain
	// single-line anchor rather than carrying a multilineSpan that only
	// repeats what `line` already says.
	wantToType := want.LineToType
	if wantToType == "" {
		wantToType = want.LineType
	}
	if want.Given && !(want.LineTo == want.Line && wantToType == want.LineType) {
		end, endType = want.LineTo, wantToType
		var why string
		span, why = rangeSpan(diffHunks(source)[want.File], want.Line, want.LineType, end, endType)
		if span == nil {
			return nil, &forge.RangeNotAnchorableError{File: want.File, Why: why}
		}
	}
	target := fmt.Sprintf("on %s:%d (%s)", want.File, want.Line, want.LineType)
	if span != nil {
		target = fmt.Sprintf("on %s:%d-%d (%s to %s)", want.File, want.Line, end, want.LineType, endType)
	}
	return forge.NewPreparedAnchor(target,
		inlineAnchor(want.File, end, endType, &want.Line, want.LineType, span)), nil
}

func containsInt(xs []int, want int) bool {
	for _, x := range xs {
		if x == want {
			return true
		}
	}
	return false
}

// quotePath percent-encodes a path the way urllib.parse.quote(p, safe="/")
// does, leaving the separators alone.
//
// url.PathEscape is not the same function: it leaves $ & + , : ; = @ unescaped
// where Python escapes them, so a file with one of those in its name would ask
// the server for a different path than the Python implementation asks for.
func quotePath(p string) string {
	const unreserved = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_.-~/"
	var b strings.Builder
	for _, c := range []byte(strings.TrimLeft(p, "/")) {
		if strings.IndexByte(unreserved, c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func (a *Adapter) CommentPR(ctx context.Context, repo forge.RepoRef, id string, in forge.CommentIntent) (*forge.Comment, error) {
	base, err := a.base(repo)
	if err != nil {
		return nil, err
	}
	body := jsonorder.New().Set("text", in.Body)
	if in.Severity != "" {
		body.Set("severity", in.Severity)
	}
	if in.ReplyTo != 0 {
		body.Set("parent", jsonorder.New().Set("id", in.ReplyTo))
	}
	if in.Anchor != nil {
		body.Set("anchor", in.Anchor.Wire())
	}
	raw, sent, err := a.send(ctx, "POST", base+"/pull-requests/"+id+"/comments", nil, body)
	if err != nil || !sent {
		return nil, err
	}
	var d map[string]any
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil, err
	}
	c := a.decodeComment(d)
	return &c, nil
}

func (a *Adapter) ResolveComment(ctx context.Context, repo forge.RepoRef, prID string, commentID int64, resolved bool) (*forge.Comment, error) {
	base, err := a.base(repo)
	if err != nil {
		return nil, err
	}
	// The comment's own version, like every other Bitbucket mutation.
	var d map[string]any
	path := fmt.Sprintf("%s/pull-requests/%s/comments/%d", base, prID, commentID)
	if _, _, err := a.c.JSONRaw(ctx, path, nil, &d); err != nil {
		return nil, err
	}
	state := "OPEN"
	if resolved {
		state = "RESOLVED"
	}
	// state before version, because that is the order the Python implementation builds the
	// body in and the --dry-run line that prints it is diffed.
	//
	// threadResolved rides beside state (#212). Reads already fold it into
	// Resolved, and the Python implementation's state-only PUT was measured
	// answering "already OPEN" while replies kept failing with "Reply cannot
	// be made to resolved thread": the comment's state and its thread's are
	// two fields, and unresolve has to clear the one a reply is refused on.
	// UNMEASURED on the Go binary -- that needs a write on a shared PR (#78).
	body := jsonorder.New().Set("state", state).Set("version", num(d["version"])).
		Set("threadResolved", resolved)
	raw, sent, err := a.send(ctx, "PUT", path, nil, body)
	if err != nil || !sent {
		return nil, err
	}
	var after map[string]any
	if err := json.Unmarshal(raw, &after); err != nil {
		return nil, err
	}
	c := a.decodeComment(after)
	// The node's own state, for the same reason Comment reads it that way.
	c.Resolved = str(after["state"]) == "RESOLVED"
	return &c, nil
}

// Capabilities: Bitbucket records all three verdicts, which is why the
// normalised vocabulary has three words in it.
//
// All three "who" filters are declared, and each was measured against a real
// server before it was (#150, tests/fixtures/prfilter/cases.json): PRs sends
// the indexed role.N/username.N pairs, AUTHOR and REVIEWER, with the login
// from this adapter's own Me() for the two "mine" filters. A draft is a
// field the PUT carries (EditPR), so marking one ready is declared too.
func (a *Adapter) Capabilities() forge.Capabilities {
	return forge.Capabilities{
		Verdicts: []string{"approved", "needs-work", "unapproved"},
		Features: []string{forge.FeatureAuthorMine, forge.FeatureReviewerByLogin, forge.FeatureReviewerMine,
			forge.FeatureDraftEdit},
	}
}

// Words: Bitbucket declines a pull request it does not merge.
func (a *Adapter) Words() forge.Words {
	return forge.Words{Product: "Bitbucket", Decline: "decline", PR: "PR"}
}

// EditComment rewrites a posted comment's text or severity (#211). Like every
// Bitbucket mutation it carries the version it read, so an edit cannot land on
// a comment somebody changed meanwhile; what it does not change is sent as it
// was read, because the PUT replaces the comment's text rather than patching it.
//
// UNMEASURED: the request follows the Data Center 10 specification's PUT
// .../comments/{commentId}; no Go write has run against a Bitbucket (#78).
func (a *Adapter) EditComment(ctx context.Context, repo forge.RepoRef, prID string, commentID int64, in forge.CommentEdit) (*forge.Comment, error) {
	base, err := a.base(repo)
	if err != nil {
		return nil, err
	}
	var d map[string]any
	path := fmt.Sprintf("%s/pull-requests/%s/comments/%d", base, prID, commentID)
	if _, _, err := a.c.JSONRaw(ctx, path, nil, &d); err != nil {
		return nil, err
	}
	text := str(d["text"])
	if in.Text != nil {
		text = *in.Text
	}
	body := jsonorder.New().Set("text", text)
	if in.Severity != "" {
		body.Set("severity", in.Severity)
	}
	body.Set("version", num(d["version"]))
	raw, sent, err := a.send(ctx, "PUT", path, nil, body)
	if err != nil || !sent {
		return nil, err
	}
	var after map[string]any
	if err := json.Unmarshal(raw, &after); err != nil {
		return nil, err
	}
	c := a.decodeComment(after)
	return &c, nil
}
