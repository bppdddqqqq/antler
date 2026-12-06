package jirav2

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"

	"github.com/bppdddqqqq/antler/pkg/jsonorder"
	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// The ten issue writes, moved here from internal/cli.
//
// They were built inline in the command layer for as long as Jira was the
// only tracker. Two request builders for one abstraction is how one of them
// stops being the one with the rails -- CLAUDE.md's own sentence about why
// bbWrite was deleted rather than left beside the forge path -- so these
// moved before the second tracker got any.
//
// Each one reproduces, byte for byte, the request the command used to build:
// internal/cli/write_issue_request_test.go pinned all ten first, and those
// assertions passed unchanged through this move. Where a body has more than
// one key its ORDER is part of what was pinned, which is why these build a
// jsonorder.Object rather than a map.
//
// What did NOT move is the confirmation line. Every write prints a summary
// and asks before it sends; that summary is user-facing prose naming an
// entity, and an adapter should know nothing about a terminal (spec D6).

// NewWriter is New plus the Sender every mutation goes through.
func NewWriter(c *transport.Client, deployment string, s tracker.Sender) *Adapter {
	a := New(c, deployment)
	a.sender = s
	return a
}

func (a *Adapter) issuePath(key string) string { return "/rest/api/2/issue/" + key }

// send is the one place a Jira write reaches the gate.
func (a *Adapter) send(ctx context.Context, method, path string, q url.Values, body any) ([]byte, error) {
	if a.sender == nil {
		return nil, errNoSender
	}
	raw, sent, err := a.sender.Send(ctx, method, path, q, body)
	if err != nil || !sent {
		// !sent is --dry-run: the gate printed the request and sent nothing.
		// Returning nil, nil is what every caller already reads as "stop
		// here, without complaint".
		return nil, err
	}
	return raw, nil
}

func (a *Adapter) Comment(ctx context.Context, key, text string) ([]byte, error) {
	return a.send(ctx, "POST", a.issuePath(key)+"/comment", nil,
		jsonorder.New().Set("body", text))
}

// Assign sets or clears the assignee.
//
// A nil identity sends null, which is how Jira CLEARS an assignee. An
// omitted field would leave it alone instead, so the null is the whole
// difference between --none and a no-op.
//
// The FIELD NAME differs by deployment, and this is measured rather than
// read: /rest/api/2 is served by Cloud as well as Data Center, but sending
// {"name": ...} to Cloud answers
//
//	HTTP 400 -- "the only parameter identifying a user in strict GDPR mode
//	may be accountId"
//
// which is the good kind of failure, loud and specific. Cloud removed
// usernames entirely, so it takes {"accountId": ...} and Data Center takes
// {"name": ...}. The deployment is read from the host, the same fact that
// picks the auth scheme and Confluence's base path.
func (a *Adapter) Assign(ctx context.Context, key string, login *string) ([]byte, error) {
	var who any
	if login != nil {
		who = *login
	}
	return a.send(ctx, "PUT", a.issuePath(key)+"/assignee", nil,
		jsonorder.New().Set(a.userField(), who))
}

// isCloud reports whether this source is an Atlassian Cloud site.
//
// It reads what the source DECLARED, through the contract, rather than
// sniffing the host for ".atlassian.net" as it used to. That rule lived in
// four packages at once, each deriving it again for a different question, and
// a Cloud site on a custom domain broke all four together.
func (a *Adapter) isCloud() bool { return a.deployment == DeploymentCloud }

// userField is how THIS deployment names a user in a write BODY.
func (a *Adapter) userField() string {
	if a.isCloud() {
		return "accountId"
	}
	return "name"
}

// userQueryParam is how it names one in a QUERY STRING, which is NOT the
// same word: Data Center's watcher removal takes ?username= while its
// assignee body takes {"name": ...}. Two functions rather than one because
// collapsing them is the mistake that was actually made here -- the
// characterisation caught `?name=` going to Data Center within seconds,
// which is the whole reason those assertions exist.
func (a *Adapter) userQueryParam() string {
	if a.isCloud() {
		return "accountId"
	}
	return "username"
}

// Watch adds or removes a watcher.
//
// The two halves are not symmetrical and neither is obvious: adding POSTs a
// BARE JSON STRING as the whole body -- the only write in this tool whose
// body is a scalar -- and removing puts the login in the QUERY with no body
// at all. Both were pinned before this moved, because both are the kind of
// thing a rewrite quietly regularises.
func (a *Adapter) Watch(ctx context.Context, key, me string, on bool) ([]byte, error) {
	if on {
		return a.send(ctx, "POST", a.issuePath(key)+"/watchers", nil, me)
	}
	// The QUERY parameter differs by deployment, the same way Assign's body
	// field does, and this one fails worse. Sending ?username= to Cloud
	// answers HTTP 401, which transport translates to "the token was rejected:
	// the PAT is invalid or expired" -- a correct credential reported as a
	// dead one, measured on 2026-09-21 while removing a watcher this tool
	// had just added. Cloud wants ?accountId=.
	return a.send(ctx, "DELETE", a.issuePath(key)+"/watchers",
		url.Values{a.userQueryParam(): {me}}, nil)
}

func (a *Adapter) Vote(ctx context.Context, key string, on bool) ([]byte, error) {
	method := "DELETE"
	if on {
		method = "POST"
	}
	return a.send(ctx, method, a.issuePath(key)+"/votes", nil, nil)
}

// Transition moves the issue through its workflow.
//
// A comment travels in the same request's `update` block rather than as a
// separate POST, so the move and the note it explains land together or not at
// all.
func (a *Adapter) Transition(ctx context.Context, key string, in tracker.TransitionIntent) ([]byte, error) {
	body := jsonorder.New().Set("transition", jsonorder.New().Set("id", in.ID))
	if in.Fields != nil && len(in.Fields.Keys()) > 0 {
		body.Set("fields", in.Fields)
	}
	if in.Comment != "" {
		body.Set("update", jsonorder.New().Set("comment", []any{
			jsonorder.New().Set("add", jsonorder.New().Set("body", in.Comment)),
		}))
	}
	return a.send(ctx, "POST", a.issuePath(key)+"/transitions", nil, body)
}

// Create files a new issue.
//
// Fields is what this adapter sends, not the intent's named fields: on Jira
// the payload has already been coerced against the create screen's own field
// schemas, which is CLI policy because it needs that screen. The named
// fields are for a tracker with no such screen -- see tracker.CreateIntent,
// and the same two-form reasoning pkg/client's IssueQuery uses for a listing's filter.
func (a *Adapter) Create(ctx context.Context, in tracker.CreateIntent) ([]byte, error) {
	fields := in.Fields
	if fields == nil {
		fields = jsonorder.New()
	}
	body := jsonorder.New().Set("fields", fields)
	// Jira takes at most ONE operation on issuelinks in a create, and
	// answers two with 400 "Too many operations (2) provided for field
	// 'issuelinks'". So the first link rides in the create, where a bad link
	// type still fails the whole call, and the rest follow once the new key
	// exists.
	if len(in.Links) > 0 {
		first := in.Links[0]
		body.Set("update", jsonorder.New().Set("issuelinks", []any{
			jsonorder.New().Set("add", jsonorder.New().
				Set("type", jsonorder.New().Set("name", first.Type)).
				Set("outwardIssue", jsonorder.New().Set("key", first.Key))),
		}))
	}
	if a.sender == nil {
		return nil, errNoSender
	}
	res, sent, err := a.sender.Send(ctx, "POST", "/rest/api/2/issue", nil, body)
	if err != nil {
		return nil, err
	}
	if !sent {
		// --dry-run: nothing was created, so there is no key to link from.
		// Each follow-up link is still printed, with a placeholder where the
		// new key would go, because their direction is what a reader of the
		// dry run most needs to check.
		for i := 1; i < len(in.Links); i++ {
			l := in.Links[i]
			if _, err := a.send(ctx, "POST", "/rest/api/2/issueLink", nil,
				linkBody(l.Type, "<new key>", l.Key)); err != nil {
				return nil, err
			}
		}
		return nil, nil
	}
	if len(in.Links) < 2 {
		return res, nil
	}
	var created struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(res, &created); err != nil || created.Key == "" {
		return res, &tracker.UnlinkedError{Missing: in.Links[1:],
			Err: fmt.Errorf("the create's reply named no key")}
	}
	for i, l := range in.Links[1:] {
		if _, err := a.send(ctx, "POST", "/rest/api/2/issueLink", nil,
			linkBody(l.Type, created.Key, l.Key)); err != nil {
			return res, &tracker.UnlinkedError{Key: created.Key, Missing: in.Links[1+i:], Err: err}
		}
	}
	return res, nil
}

// Edit changes fields on an existing issue.
//
// `fields` replaces and `update` is verb-based, and both can appear in one
// request -- which is how --labels (replace) and --add-label (keep the rest)
// coexist. Only the non-empty halves are sent: an empty `update` block is not
// the same request as no `update` block.
func (a *Adapter) Edit(ctx context.Context, key string, in tracker.EditIntent) ([]byte, error) {
	body := jsonorder.New()
	if in.Fields != nil && len(in.Fields.Keys()) > 0 {
		body.Set("fields", in.Fields)
	}
	var ops []any
	for _, l := range in.AddLabels {
		ops = append(ops, jsonorder.New().Set("add", l))
	}
	for _, l := range in.RemoveLabels {
		ops = append(ops, jsonorder.New().Set("remove", l))
	}
	if len(ops) > 0 {
		body.Set("update", jsonorder.New().Set("labels", ops))
	}
	return a.send(ctx, "PUT", a.issuePath(key), nil, body)
}

// Link relates two issues, or drops the relation.
//
// Adding is a POST to /rest/api/2/issueLink, not a PUT of `update.issuelinks`
// on the issue. The PUT goes through the issue's edit screen, and a closed
// issue's edit screen has no issuelinks field: linking from a Done issue was
// refused with "Field 'issuelinks' cannot be set". The dedicated endpoint
// consults neither issue's screen.
//
// The body names the link's two ends as an issue read shows them: `key` is
// the end whose own view lists `in.Other` as its outwardIssue, so key takes
// the type's outward description ("key blocks other").
//
// Removing is the same endpoint by the link's own id.
func (a *Adapter) Link(ctx context.Context, key string, in tracker.LinkIntent) ([]byte, error) {
	if in.Remove {
		return a.send(ctx, "DELETE", "/rest/api/2/issueLink/"+in.RemoveID, nil, nil)
	}
	return a.send(ctx, "POST", "/rest/api/2/issueLink", nil, linkBody(in.Type, key, in.Other))
}

// linkBody is one POST /rest/api/2/issueLink request recording "from <type's
// outward description> to".
func linkBody(typeName, from, to string) *jsonorder.Object {
	return jsonorder.New().
		Set("type", jsonorder.New().Set("name", typeName)).
		Set("inwardIssue", jsonorder.New().Set("key", from)).
		Set("outwardIssue", jsonorder.New().Set("key", to))
}

// Attach uploads files as one form. The header is Jira's XSRF opt-out: an
// upload without it is refused with 403 "XSRF check failed", which reads like
// a permission problem and is not one. It rides on the body because it is
// this server's rule, and transport decides only which credential is sent.
//
// Jira answers with the attachments it created, in the shape an issue's own
// attachment field carries, so the listing's decoder reads it.
func (a *Adapter) Attach(ctx context.Context, key string, files []tracker.Upload) (*tracker.Attached, error) {
	body := transport.Multipart{
		Field:  "file",
		Files:  make([]transport.File, len(files)),
		Header: map[string]string{"X-Atlassian-Token": "no-check"},
	}
	for i, f := range files {
		body.Files[i] = transport.File{Name: f.Name, Content: f.Content}
	}
	raw, err := a.send(ctx, "POST", a.issuePath(key)+"/attachments", nil, body)
	if err != nil || raw == nil {
		return nil, err
	}
	var created []wireAttachment
	if err := json.Unmarshal(raw, &created); err != nil {
		return nil, fmt.Errorf("the upload to %s was sent, but Jira's reply could not be read (%v); "+
			"check what landed with: antler issue attachments %s", key, err, key)
	}
	return &tracker.Attached{Attachments: toAttachments(created, a.c.Host()), Raw: raw}, nil
}

var (
	_ tracker.IssueWriter = (*Adapter)(nil)
	// Jira is the only tracker that has any of these, which is why they
	// are optional interfaces rather than part of the contract above.
	_ tracker.IssueVoter    = (*Adapter)(nil)
	_ tracker.IssueLinker   = (*Adapter)(nil)
	_ tracker.IssueAttacher = (*Adapter)(nil)
)
