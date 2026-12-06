package gitlabv4

import (
	"context"
	"fmt"

	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// Me is the account this source's credential belongs to.
//
// GET /api/v4/user answers for the token, and DisplayName is "name", which
// GitLab always populates. tracker.Issues.Me requires an adapter to guarantee
// DisplayName identifies somebody or to return an error, so a response with
// neither a name nor a username is a failure rather than an OK beside a blank
// -- the way a dead VPN once read as a working setup.
func (a *Adapter) Me(ctx context.Context) (tracker.User, error) {
	if a.me != nil {
		return *a.me, nil
	}
	var w wireUser
	raw, _, err := a.c.JSONRaw(ctx, "/api/v4/user", nil, &w)
	if err != nil {
		return tracker.User{}, err
	}
	a.lastRaw = raw
	if w.Name == "" && w.Username == "" {
		return tracker.User{}, fmt.Errorf("GitLab answered without naming an account, so this credential identifies nobody")
	}
	u := tracker.User{ID: w.Username, DisplayName: w.Name, Email: w.Email}
	if u.DisplayName == "" {
		u.DisplayName = w.Username
	}
	a.me = &u
	return u, nil
}

// FieldMap is empty, and empty is the answer rather than an error.
//
// GitLab has no custom fields, so no display name resolves to an id. A caller
// asking to resolve one by name gets ABSENT, which is already the contract
// when a name does not resolve on a tracker that does have them -- and absent
// has to stay distinguishable from empty, which is why this is not an error
// (spec D6). No request is made: there is no endpoint to make one against,
// and a nil map returned from a round trip would be the same answer bought
// with a request.
func (a *Adapter) FieldMap(ctx context.Context) (map[string]string, error) {
	return map[string]string{}, nil
}

// LinkTypes is empty, because GitLab's related issues have no type.
//
// This is not the same absence as FieldMap's. A link on GitLab exists -- two
// issues can be related -- but there is no vocabulary of "blocks" / "is
// blocked by" to choose from, so there is nothing to list. Capabilities leaves
// FeatureIssueLinks out for that reason, and a caller that checks it refuses
// before reaching here; one that does not gets an empty list rather than an
// invented one.
func (a *Adapter) LinkTypes(ctx context.Context) ([]tracker.LinkType, error) {
	return nil, nil
}

// The two transitions GitLab has. Modelled as data rather than built inline
// because Transitions and the refusal below must agree about what exists, and
// two spellings of that is how they stop agreeing.
var (
	transitionClose  = tracker.Transition{ID: "close", Name: "Close", ToName: "closed"}
	transitionReopen = tracker.Transition{ID: "reopen", Name: "Reopen", ToName: "opened"}
)

// Transitions is at most one move: the opposite of the issue's current state.
//
// GitLab has no workflow. Modelling this as "any state string" would let
// `antler issue transition <KEY> "In Review"` reach the server and come back as a
// 400 about state_event, so the two that exist are named here and anything
// else is refused before a request is made (spec D3).
//
// Neither carries Fields: a close takes no screen, so Requires() is empty,
// which is the true answer rather than an unfilled one.
func (a *Adapter) Transitions(ctx context.Context, key string) ([]tracker.Transition, error) {
	iss, err := a.Issue(ctx, key, nil)
	if err != nil {
		return nil, err
	}
	switch iss.Status {
	case "opened":
		return []tracker.Transition{transitionClose}, nil
	case "closed":
		return []tracker.Transition{transitionReopen}, nil
	}
	// A state this adapter has not met: say so rather than offering a move
	// that may not apply.
	return nil, nil
}

// CreateMeta is what GitLab actually requires to create an issue, and no
// more.
//
// It makes no request: GitLab has no create-screen endpoint, and the required
// set is fixed by the API rather than configured per project. It does not
// invent an issue-type taxonomy either -- issue_type is a fixed enum, declared
// here as its four allowed values, and that is all the choice there is (spec
// D6).
//
// project and issueType are accepted and ignored, because the answer does not
// vary by either. A future GitLab that made it vary would make a request here
// and the signature would already fit.
func (a *Adapter) CreateMeta(ctx context.Context, project, issueType string) ([]tracker.FieldSchema, error) {
	return []tracker.FieldSchema{
		{ID: "title", Name: "Title", Required: true, Type: "string", Operations: []string{"set"}},
		{ID: "description", Name: "Description", Type: "string", Operations: []string{"set"}},
		{ID: "labels", Name: "Labels", Type: "string", Array: true, Operations: []string{"set", "add", "remove"}},
		{ID: "assignee_ids", Name: "Assignees", Type: "user", Array: true, Operations: []string{"set"}},
		{ID: "milestone_id", Name: "Milestone", Type: "milestone", Operations: []string{"set"}},
		{
			ID: "issue_type", Name: "Type", Type: "option", HasDefaultValue: true,
			Operations: []string{"set"},
			// Key is "value" on every one: a caller building a request sends
			// the label itself, which is what tracker.AllowedValue.Key exists
			// to say. The four are GitLab's own closed set.
			AllowedValues: []tracker.AllowedValue{
				{Label: "issue", Key: "value"},
				{Label: "incident", Key: "value"},
				{Label: "test_case", Key: "value"},
				{Label: "task", Key: "value"},
			},
		},
	}, nil
}
