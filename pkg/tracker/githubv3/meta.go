package githubv3

import (
	"context"
	"fmt"

	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// Me identifies the credential.
func (a *Adapter) Me(ctx context.Context) (tracker.User, error) {
	w, err := a.me(ctx)
	if err != nil {
		return tracker.User{}, err
	}
	u := w.toUser(a.source)
	if u == nil {
		return tracker.User{}, fmt.Errorf("GitHub returned no login for this credential")
	}
	return *u, nil
}

// FieldMap: GitHub has no custom fields, so every name a caller asks for is
// ABSENT. An empty map says exactly that, and absent has to stay
// distinguishable from empty -- which it is, because a name that is not a key
// does not resolve.
func (a *Adapter) FieldMap(ctx context.Context) (map[string]string, error) {
	return map[string]string{}, nil
}

// LinkTypes: GitHub has no typed links. Issues reference each other in prose
// and by closing keywords, which is not a link type in Jira's sense, so
// reporting none is the honest answer -- the same one gitlabv4 gives.
func (a *Adapter) LinkTypes(ctx context.Context) ([]tracker.LinkType, error) {
	return nil, nil
}

// The two transitions GitHub has. Modelled as data rather than inline because
// Transitions and any refusal must agree about what exists, and two spellings
// of that is how they stop agreeing.
// Neither carries Fields: a close takes no screen, so Requires() is empty,
// which is the true answer rather than an unfilled one.
var (
	transitionClose  = tracker.Transition{ID: "close", Name: "Close", ToName: "closed"}
	transitionReopen = tracker.Transition{ID: "reopen", Name: "Reopen", ToName: "open"}
)

// Transitions lists what this issue can move to. GitHub has two states, so
// exactly one move is available from either.
func (a *Adapter) Transitions(ctx context.Context, key string) ([]tracker.Transition, error) {
	iss, err := a.Issue(ctx, key, nil)
	if err != nil {
		return nil, err
	}
	if iss.Status == "closed" {
		return []tracker.Transition{transitionReopen}, nil
	}
	return []tracker.Transition{transitionClose}, nil
}

// CreateMeta is what `antler issue create` needs. GitHub has no createmeta
// endpoint -- there is nothing to ask -- so the fields are declared here, and
// declaring them is honest in a way an empty list would not be: these are the
// fields the create endpoint actually accepts.
func (a *Adapter) CreateMeta(ctx context.Context, project, issueType string) ([]tracker.FieldSchema, error) {
	return []tracker.FieldSchema{
		{ID: "title", Name: "Title", Required: true, Type: "string", Operations: []string{"set"}},
		{ID: "body", Name: "Body", Type: "string", Operations: []string{"set"}},
		{ID: "labels", Name: "Labels", Type: "string", Array: true, Operations: []string{"set", "add", "remove"}},
		{ID: "assignees", Name: "Assignees", Type: "user", Array: true, Operations: []string{"set"}},
		{ID: "milestone", Name: "Milestone", Type: "milestone", Operations: []string{"set"}},
	}, nil
}

// me is the credential's own account, as GitHub spells it.
func (a *Adapter) me(ctx context.Context) (wireUser, error) {
	var w wireUser
	if _, _, err := a.c.JSONRaw(ctx, "/user", nil, &w); err != nil {
		return wireUser{}, err
	}
	if w.Login == "" {
		return wireUser{}, fmt.Errorf("GitHub returned no login for this credential")
	}
	return w, nil
}
