package githubv3

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"

	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// NewWriter builds the writing adapter. Every mutation goes through the
// Sender, which is what keeps write.Call the single funnel.
func NewWriter(c *transport.Client, source string, repos []string, s tracker.Sender) *Adapter {
	a := New(c, source, repos)
	a.sender = s
	return a
}

func (a *Adapter) send(ctx context.Context, method, path string, q url.Values, body any) ([]byte, error) {
	if a.sender == nil {
		return nil, fmt.Errorf("this GitHub adapter was built for reads only; no Sender was supplied")
	}
	raw, _, err := a.sender.Send(ctx, method, path, q, body)
	return raw, err
}

func (a *Adapter) issueBase(key string) (string, issueRef, error) {
	ref, err := a.parseKey(key)
	if err != nil {
		return "", issueRef{}, err
	}
	base, err := ref.base()
	if err != nil {
		return "", issueRef{}, err
	}
	return base + "/issues/" + url.PathEscape(ref.Number), ref, nil
}

func (a *Adapter) Comment(ctx context.Context, key, text string) ([]byte, error) {
	base, _, err := a.issueBase(key)
	if err != nil {
		return nil, err
	}
	return a.send(ctx, "POST", base+"/comments", nil, map[string]any{"body": text})
}

// Assign sets or clears the assignee.
//
// GitHub has no "set the assignee" field on the issue PATCH that can also
// clear it: `assignees` replaces the whole list, so clearing is sending an
// empty one. That is why a nil login and an empty string are different things
// here, exactly as the interface says.
func (a *Adapter) Assign(ctx context.Context, key string, login *string) ([]byte, error) {
	base, _, err := a.issueBase(key)
	if err != nil {
		return nil, err
	}
	assignees := []string{}
	if login != nil && *login != "" {
		assignees = []string{*login}
	}
	return a.send(ctx, "PATCH", base, nil, map[string]any{"assignees": assignees})
}

// Watch is refused by name, for the reason forge/githubv3.Watch gives in full:
// a per-issue subscription endpoint is not in GitHub's published description,
// and probing it returned a 404 that means "not subscribed" as readily as "no
// such endpoint". Two ambiguous signals is not enough to ship a write on.
//
// `me` is unused here regardless: GitHub subscribes whoever the credential is,
// and there is no way to subscribe somebody else. Data Center needs the login
// in the request, which is why the parameter exists at all.
func (a *Adapter) Watch(ctx context.Context, key, _ string, on bool) ([]byte, error) {
	if _, _, err := a.issueBase(key); err != nil {
		return nil, err
	}
	verb := "watch"
	if !on {
		verb = "unwatch"
	}
	return nil, fmt.Errorf("antler cannot %s a single GitHub issue.\n"+
		"  a per-issue subscription is not in GitHub's published API, and watching the whole\n"+
		"  repository is a different thing -- do it from the issue's page", verb)
}

// Transition moves the issue between GitHub's two states.
//
// Anything that is not one of them is refused BEFORE a request is made. GitHub
// has no workflow, so `antler issue transition <KEY> "In Review"` would otherwise
// reach the server and come back as a 422 about a field the user never typed.
func (a *Adapter) Transition(ctx context.Context, key string, in tracker.TransitionIntent) ([]byte, error) {
	base, _, err := a.issueBase(key)
	if err != nil {
		return nil, err
	}
	var state string
	switch {
	case in.ID == transitionClose.ID || in.To == transitionClose.ToName:
		state = "closed"
	case in.ID == transitionReopen.ID || in.To == transitionReopen.ToName:
		state = "open"
	default:
		return nil, fmt.Errorf("GitHub has no workflow: an issue is open or closed, and %q is neither.\n"+
			"  try:  %s, %s", firstNonEmpty(in.To, in.ID), transitionClose.ID, transitionReopen.ID)
	}
	return a.send(ctx, "PATCH", base, nil, map[string]any{"state": state})
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// Create files a new issue, and with a Parent attaches it as a sub-issue.
//
// Type, Fields and Links are refused rather than dropped. GitHub has no issue
// type, no custom fields and no typed links, and a create that silently
// ignored them would file an issue missing what the caller asked for -- which
// is worse than not filing one, because it looks like it worked.
func (a *Adapter) Create(ctx context.Context, in tracker.CreateIntent) ([]byte, error) {
	if in.Type != "" && in.Type != "issue" {
		return nil, fmt.Errorf("GitHub has no issue types, so %q cannot be set. Labels are the nearest thing", in.Type)
	}
	if len(in.Links) > 0 {
		return nil, fmt.Errorf("GitHub has no typed issue links, so they cannot be set at creation")
	}
	repo := in.Project
	if repo == "" {
		switch len(a.repos) {
		case 1:
			repo = a.repos[0]
		default:
			return nil, fmt.Errorf("no repository was named and source %q has %d configured", a.source, len(a.repos))
		}
	}
	ref := issueRef{Repo: repo}
	base, err := ref.base()
	if err != nil {
		return nil, err
	}
	body := map[string]any{"title": in.Summary}
	if in.Description != "" {
		body["body"] = in.Description
	}
	if len(in.Labels) > 0 {
		body["labels"] = in.Labels
	}
	if in.Assignee != "" {
		body["assignees"] = []string{in.Assignee}
	}
	if in.Parent == "" {
		return a.send(ctx, "POST", base+"/issues", nil, body)
	}
	return a.createChild(ctx, ref, body, in.Parent)
}

// createChild is a create and then an attach: GitHub has no parent field on
// an issue, only a sub-issues list on the parent, so a child is TWO writes and
// cannot be one.
//
// The parent is READ before either is sent. Otherwise a mistyped parent files
// the child and only then fails to attach it -- an orphan made by a command
// that looked like it refused. A pull request is refused by that read too,
// since GitHub numbers both in one sequence.
//
// The attach names the child by its DATABASE id, not by its number. The
// number is what a person types, the id is what this endpoint takes, and the
// two are both plain integers -- so sending the number is accepted or refused
// depending on whose issue happens to hold that id, never on whether it is
// the one just filed.
//
// base is derived here from ref rather than handed in, so the conformance
// walk can read the path's template off this function as it does off Create.
func (a *Adapter) createChild(ctx context.Context, ref issueRef, body map[string]any, parentKey string) ([]byte, error) {
	base, err := ref.base()
	if err != nil {
		return nil, err
	}
	parent, err := a.parseKey(parentKey)
	if err != nil {
		return nil, err
	}
	parentBase, err := parent.base()
	if err != nil {
		return nil, err
	}
	if _, err := a.Issue(ctx, parent.String(), nil); err != nil {
		return nil, fmt.Errorf("the parent %s could not be read, so nothing was filed: %w", parent, err)
	}
	if a.sender == nil {
		return nil, fmt.Errorf("this GitHub adapter was built for reads only; no Sender was supplied")
	}
	raw, sent, err := a.sender.Send(ctx, "POST", base+"/issues", nil, body)
	if err != nil {
		return nil, err
	}
	attach := parentBase + "/issues/" + url.PathEscape(parent.Number) + "/sub_issues"
	if !sent {
		// --dry-run: nothing was filed, so there is no id. The attach is
		// still shown, with a stand-in where the id would stand.
		_, _, err := a.sender.Send(ctx, "POST", attach, nil, map[string]any{"sub_issue_id": "<id of the new issue>"})
		return nil, err
	}
	var made struct {
		ID     json.Number `json:"id"`
		Number json.Number `json:"number"`
	}
	_ = json.Unmarshal(raw, &made)
	child := issueRef{Repo: ref.Repo, Number: made.Number.String()}
	id, err := made.ID.Int64()
	if err != nil {
		return nil, fmt.Errorf("%s was filed, but GitHub's reply carried no id to attach it by, so it is "+
			"NOT under %s; attach it in the web UI, and do not run the create again -- that files a duplicate",
			child, parent)
	}
	if _, _, err := a.sender.Send(ctx, "POST", attach, nil, map[string]any{"sub_issue_id": id}); err != nil {
		return nil, fmt.Errorf("%s was filed, but attaching it under %s failed: %w\n"+
			"  it exists unattached; attach it in the web UI, and do not run the create again -- that files a duplicate",
			child, parent, err)
	}
	return raw, nil
}

// Edit changes an existing issue.
//
// A nil field means "leave alone", which GitHub's PATCH honours directly --
// there is no rail 11 here, the same way there is none on GitLab. Labels are
// the exception worth knowing: `labels` REPLACES the list, so AddLabels and
// RemoveLabels need the current set read first rather than being sent as a
// delta the server does not understand.
func (a *Adapter) Edit(ctx context.Context, key string, in tracker.EditIntent) ([]byte, error) {
	base, _, err := a.issueBase(key)
	if err != nil {
		return nil, err
	}
	if in.Fields != nil && len(in.Fields.Keys()) > 0 {
		return nil, fmt.Errorf("GitHub has no custom fields, so --field cannot be set on an issue")
	}
	body := map[string]any{}
	if in.Summary != nil {
		body["title"] = *in.Summary
	}
	if in.Description != nil {
		body["body"] = *in.Description
	}
	switch {
	case in.Labels != nil:
		body["labels"] = *in.Labels
	case len(in.AddLabels) > 0 || len(in.RemoveLabels) > 0:
		// GitHub replaces rather than merges, so a delta has to be resolved
		// against what is there. Reading first is the only honest way to add
		// one label without dropping the others.
		iss, err := a.Issue(ctx, key, nil)
		if err != nil {
			return nil, err
		}
		body["labels"] = mergeLabels(iss.Labels, in.AddLabels, in.RemoveLabels)
	}
	if len(body) == 0 {
		return nil, fmt.Errorf("nothing to change")
	}
	return a.send(ctx, "PATCH", base, nil, body)
}

func mergeLabels(current, add, remove []string) []string {
	drop := map[string]bool{}
	for _, r := range remove {
		drop[r] = true
	}
	out := make([]string, 0, len(current)+len(add))
	seen := map[string]bool{}
	for _, l := range append(append([]string{}, current...), add...) {
		if drop[l] || seen[l] {
			continue
		}
		seen[l] = true
		out = append(out, l)
	}
	return out
}
