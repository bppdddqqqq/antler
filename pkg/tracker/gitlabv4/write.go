package gitlabv4

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/bppdddqqqq/antler/pkg/jsonorder"
	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// GitLab's seven issue writes, and its three refusals.
//
// The contract here was MEASURED against a real project on 2026-09-21, not
// read: one issue was created and every write exercised against it. Spec D8
// records what the server did, including the two hypotheses it contradicted.
// Where a comment below says "measured", that is what it means.

// errNoSender is what an adapter built for reads answers when a write is
// attempted through it -- a programming error, not a user-facing one.
var errNoSender = fmt.Errorf("this tracker adapter was built for reads: no Sender, so no write can reach the gate")

// NewWriter is New plus the Sender every mutation goes through.
func NewWriter(c *transport.Client, source string, projects []string, s tracker.Sender) *Adapter {
	a := New(c, source, projects)
	a.sender = s
	return a
}

func (a *Adapter) send(ctx context.Context, method, path string, q url.Values, body any) ([]byte, error) {
	if a.sender == nil {
		return nil, errNoSender
	}
	raw, sent, err := a.sender.Send(ctx, method, path, q, body)
	if err != nil || !sent {
		return nil, err
	}
	return raw, nil
}

// Comment posts one note.
func (a *Adapter) Comment(ctx context.Context, key, text string) ([]byte, error) {
	r, err := a.parseKey(key)
	if err != nil {
		return nil, err
	}
	return a.send(ctx, "POST", a.issuePath(r)+"/notes", nil,
		jsonorder.New().Set("body", text))
}

// Assign sets or clears the assignee.
//
// Measured: GitLab takes `assignee_ids` as NUMERIC IDS, so a login is
// resolved first. An empty list clears the assignee, which is what a nil
// login asks for.
//
// A login the directory will not confirm is REFUSED, where the forge
// adapter's reviewer resolution drops one. The asymmetry is deliberate and
// is the difference between the two situations: dropping one reviewer from a
// list of four still leaves a useful edit, while dropping the only assignee
// turns `antler issue assign` into a no-op that reports success.
func (a *Adapter) Assign(ctx context.Context, key string, login *string) ([]byte, error) {
	r, err := a.parseKey(key)
	if err != nil {
		return nil, err
	}
	ids := []any{}
	if login != nil {
		id, err := a.userID(ctx, *login)
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return a.send(ctx, "PUT", a.issuePath(r), nil,
		jsonorder.New().Set("assignee_ids", ids))
}

// userID resolves a login to the numeric id GitLab's write endpoints take.
func (a *Adapter) userID(ctx context.Context, login string) (int64, error) {
	var list []struct {
		ID       int64  `json:"id"`
		Username string `json:"username"`
	}
	q := url.Values{"username": {login}}
	if _, _, err := a.c.JSONRaw(ctx, "/api/v4/users", q, &list); err != nil {
		return 0, err
	}
	for _, u := range list {
		if strings.EqualFold(u.Username, login) {
			return u.ID, nil
		}
	}
	return 0, fmt.Errorf("GitLab does not know a user %q, and an assignee has to be a real account.\n"+
		"  check the login, or assign in the web UI if the account is outside this project", login)
}

// Watch subscribes or unsubscribes.
//
// GitLab's own word is subscribe, and both halves are a POST -- there is no
// DELETE here, unlike Jira's watcher removal. Measured: repeating either one
// answers 304 with an empty body rather than an error, which transport.Client.Do
// passes through because it only fails on >= 400. me is unused: the
// subscription is the credential's own, and there is no login to send.
func (a *Adapter) Watch(ctx context.Context, key, _ string, on bool) ([]byte, error) {
	r, err := a.parseKey(key)
	if err != nil {
		return nil, err
	}
	verb := "/unsubscribe"
	if on {
		verb = "/subscribe"
	}
	return a.send(ctx, "POST", a.issuePath(r)+verb, nil, nil)
}

// Transition closes or reopens.
//
// Measured, and this is the one that contradicted its own hypothesis in the
// SAFE direction: the field is `state_event`, and sending the read model's
// `state` instead is REJECTED with a 400 naming every parameter GitLab would
// have accepted -- not silently ignored, as was predicted. So a wrong field
// here fails loudly, which is the good kind of wrong.
//
// TransitionIntent.ID carries "close" or "reopen", which is what Transitions
// returns as a transition id on this tracker: there are no workflow ids to
// carry, and the two moves are named by what they do.
func (a *Adapter) Transition(ctx context.Context, key string, in tracker.TransitionIntent) ([]byte, error) {
	r, err := a.parseKey(key)
	if err != nil {
		return nil, err
	}
	event := in.ID
	if event == "" {
		event = stateEventFor(in.To)
	}
	if event != "close" && event != "reopen" {
		return nil, fmt.Errorf("GitLab has no workflow: an issue can only be closed or reopened, so %q is not a move it can make",
			firstNonEmpty(in.ID, in.To))
	}
	if in.Fields != nil && len(in.Fields.Keys()) > 0 {
		// A transition screen is a Jira concept. Forwarding coerced Jira
		// field ids to GitLab would 400 with a message about a field nobody
		// typed, so it is refused here where the reason can be said.
		return nil, fmt.Errorf("GitLab has no transition screen, so --field cannot be supplied with a move")
	}
	body := jsonorder.New().Set("state_event", event)
	raw, err := a.send(ctx, "PUT", a.issuePath(r), nil, body)
	if err != nil || raw == nil {
		return raw, err
	}
	// The comment is a SECOND request, because GitLab has no `update` block
	// to carry it in the same one. Sent after the move, so a failing comment
	// leaves the move done rather than the other way round -- the move is
	// what was asked for and the note explains it.
	if in.Comment != "" {
		if _, err := a.Comment(ctx, key, in.Comment); err != nil {
			return raw, fmt.Errorf("the issue moved, but the comment did not post: %w", err)
		}
	}
	return raw, nil
}

func stateEventFor(to string) string {
	switch strings.ToLower(strings.TrimSpace(to)) {
	case "closed", "close":
		return "close"
	case "opened", "open", "reopen":
		return "reopen"
	}
	return ""
}

func firstNonEmpty(ss ...string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}

// Create files a new issue.
//
// It reads the intent's NAMED fields, not its Fields: those are coerced
// against a Jira screen and mean nothing here, so a non-nil one is refused
// rather than forwarded. GitLab has no custom fields at all (read spec D6).
//
// Measured: `labels` takes either a comma-separated string or an array, and
// this sends the ARRAY -- a label containing a comma survives the array form
// and is split by the other.
//
// With a Parent it is not this REST create at all: GitLab has no parent field
// on /issues, so a child is a GraphQL workItemCreate -- see workitem.go, and
// the UNMEASURED note there.
func (a *Adapter) Create(ctx context.Context, in tracker.CreateIntent) ([]byte, error) {
	if strings.TrimSpace(in.Parent) != "" {
		return a.createChild(ctx, in)
	}
	if in.Fields != nil && len(in.Fields.Keys()) > 0 {
		return nil, fmt.Errorf("GitLab has no custom fields, so --field cannot be supplied on create")
	}
	if len(in.Links) > 0 {
		// A link alongside a create is Jira's; see tracker.IssueLinker for
		// why this adapter has no linking at all.
		return nil, fmt.Errorf("GitLab cannot create a link with an issue: typed issue links are Jira's, " +
			"and GitLab's related issues are a paid-tier feature with a different vocabulary")
	}
	project := in.Project
	if project == "" {
		r, err := a.parseKey("#1") // resolve the configured project, not the issue
		if err != nil {
			return nil, err
		}
		project = r.Project
	}
	body := jsonorder.New().Set("title", in.Summary)
	if in.Description != "" {
		body.Set("description", in.Description)
	}
	if len(in.Labels) > 0 {
		body.Set("labels", in.Labels)
	}
	if in.Type != "" {
		body.Set("issue_type", strings.ToLower(in.Type))
	}
	if in.Assignee != "" {
		id, err := a.userID(ctx, in.Assignee)
		if err != nil {
			return nil, err
		}
		body.Set("assignee_ids", []any{id})
	}
	return a.send(ctx, "POST", base(project)+"/issues", nil, body)
}

// Edit changes fields on an existing issue.
//
// Measured: the PUT is a PATCH -- an omitted field is left alone, so there is
// no rail 11 here and nothing has to be read and re-sent. The other half of
// that is the trap: sending an EMPTY value CLEARS, confirmed against the
// server, which is why EditIntent distinguishes nil from empty and why this
// only sets what was actually given.
func (a *Adapter) Edit(ctx context.Context, key string, in tracker.EditIntent) ([]byte, error) {
	r, err := a.parseKey(key)
	if err != nil {
		return nil, err
	}
	if in.Fields != nil && len(in.Fields.Keys()) > 0 {
		return nil, fmt.Errorf("GitLab has no custom fields, so --field cannot be supplied on an edit")
	}
	body := jsonorder.New()
	if in.Summary != nil {
		body.Set("title", *in.Summary)
	}
	if in.Description != nil {
		body.Set("description", *in.Description)
	}
	if in.Labels != nil {
		// An empty list clears, which is the measured behaviour and is what a
		// caller asking for an empty replacement means.
		body.Set("labels", *in.Labels)
	}
	// GitLab's own verb-based half, which keeps the rest of the list -- the
	// counterpart of Jira's update.labels block.
	if len(in.AddLabels) > 0 {
		body.Set("add_labels", strings.Join(in.AddLabels, ","))
	}
	if len(in.RemoveLabels) > 0 {
		body.Set("remove_labels", strings.Join(in.RemoveLabels, ","))
	}
	if len(body.Keys()) == 0 {
		return nil, fmt.Errorf("nothing to change")
	}
	return a.send(ctx, "PUT", a.issuePath(r), nil, body)
}

func (a *Adapter) issuePath(r issueRef) string {
	return base(r.Project) + "/issues/" + url.PathEscape(r.IID)
}

// Deliberately NOT tracker.IssueVoter or tracker.IssueLinker: GitLab has
// neither a vote nor a typed link, so it does not pretend to. A caller
// reaches those by type assertion and refuses when it fails, which is how a
// capability only one kind has is asked about. tracker.IssueAttacher it
// does satisfy, in attach.go.
var _ tracker.IssueWriter = (*Adapter)(nil)
