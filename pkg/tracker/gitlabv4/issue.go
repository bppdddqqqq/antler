package gitlabv4

import (
	"context"
	"fmt"

	"github.com/bppdddqqqq/antler/pkg/markup"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// wireIssue is one GET /projects/:p/issues/:iid response, decoded as far as
// tracker.Issue needs.
//
// The shapes here were taken from real responses (gitlab-org/gitlab,
// gnutls/gnutls). Fields the payload carries and no abstraction models --
// epic, iteration, weight, health_status, task_completion_status -- are
// deliberately absent: inventing a model field for one tracker is how an
// abstraction becomes one product's API with extra steps.
type wireIssue struct {
	IID         int64      `json:"iid"`
	Title       string     `json:"title"`
	Description string     `json:"description"`
	State       string     `json:"state"`
	IssueType   string     `json:"issue_type"`
	Labels      []string   `json:"labels"`
	Milestone   *wireNamed `json:"milestone"`
	Author      *wireUser  `json:"author"`
	// Assignees is the real field: GitLab allows several, and "assignee" is a
	// deprecated convenience carrying the first of them. Reading only the
	// singular one would show no assignee on an issue assigned to two people.
	Assignees []wireUser `json:"assignees"`
	Assignee  *wireUser  `json:"assignee"`
	CreatedAt string     `json:"created_at"`
	UpdatedAt string     `json:"updated_at"`
	Upvotes   int64      `json:"upvotes"`
	// Subscribed is whether THIS credential follows the issue -- GitLab's
	// word for watching, and present on a single-issue read. There is no
	// watcher COUNT to go with it, which is why WatchCount stays zero.
	Subscribed bool `json:"subscribed"`
	// References.Full is "group/project#iid" -- GitLab's own spelling of the
	// key this adapter uses, which is why it is read rather than rebuilt. The
	// fallback when it is absent is the rebuild; see key().
	References struct {
		Full string `json:"full"`
	} `json:"references"`
}

type wireNamed struct {
	Title string `json:"title"`
	Name  string `json:"name"`
}

// wireUser is GitLab's account shape. Username is the login -- tracker.User
// documents ID as source-local, and here that is this field.
type wireUser struct {
	Username string `json:"username"`
	Name     string `json:"name"`
	Email    string `json:"public_email"`
}

func (u *wireUser) toUser() *tracker.User {
	if u == nil || u.Username == "" {
		return nil
	}
	return &tracker.User{ID: u.Username, DisplayName: u.Name, Email: u.Email}
}

// statusCategory is the coarse bucket `antler issue` colours a status by.
//
// GitLab has exactly two states and no workflow, so this is a two-entry map
// rather than a server-supplied field: "opened" is Jira's to-do bucket and
// "closed" is its done bucket. Anything else -- a state this adapter has not
// met -- falls through to the empty string, which statusText already renders
// in its own neutral colour.
func statusCategory(state string) string {
	switch state {
	case "opened":
		return "new"
	case "closed":
		return "done"
	}
	return ""
}

// key is the issue's ref as this adapter names one, preferring the server's
// own references.full over rebuilding it.
func (w *wireIssue) key(project string) string {
	if w.References.Full != "" {
		return w.References.Full
	}
	return fmt.Sprintf("%s#%d", project, w.IID)
}

// toIssue normalises one decoded response.
//
// The description goes through markup.MarkdownToLines, not WikiToLines:
// GitLab stores Markdown, and the Jira parser would read "!diagram.png!" as
// an image macro and "{code}" as a fence. See that function's own comment.
func (w *wireIssue) toIssue(project string) *tracker.Issue {
	iss := &tracker.Issue{
		Key:            w.key(project),
		Summary:        w.Title,
		Type:           w.IssueType,
		Status:         w.State,
		StatusCategory: statusCategory(w.State),
		Reporter:       w.Author.toUser(),
		Labels:         w.Labels,
		Updated:        w.UpdatedAt,
		Created:        w.CreatedAt,
		Description:    tracker.Doc{Rows: markup.MarkdownToLines(w.Description), Source: w.Description},
		Watching:       w.Subscribed,
		// VoteCount is deliberately NOT filled from `upvotes`.
		//
		// It was, until the three trackers were measured side by side. An
		// upvote is one named award emoji -- thumbsup, sitting beside eyes,
		// fire, heart and rocket -- and printing its count as "votes=" says
		// something the server did not: that somebody cast a vote, when what
		// they did was react. tracker.Issue.VoteCount's own comment already
		// says a tracker without votes answers zero and that this is
		// indistinguishable from nobody having voted, deliberately. So zero
		// is the honest answer here, and tracker.IssueVoter is where the
		// whole concept lives.
	}
	if len(w.Assignees) > 0 {
		iss.Assignee = (&w.Assignees[0]).toUser()
	} else {
		iss.Assignee = w.Assignee.toUser()
	}
	// A milestone lands in FixVersions because that is the field `antler issue`
	// prints for "which release carries this", and a milestone is GitLab's
	// answer to that question. It is the one mapping here that is a judgement
	// rather than a rename, and it is not free: teams also use a milestone as
	// a sprint, so a row under "fixVersions:" may be reading as a release
	// something its author meant as an iteration. Dropping it instead would
	// lose the field entirely, which is the worse of the two.
	if w.Milestone != nil && w.Milestone.Title != "" {
		iss.FixVersions = []string{w.Milestone.Title}
	}
	return iss
}

// Issue fetches one issue.
//
// fields is ignored, and that is the contract rather than a gap: GitLab has no
// custom fields at all, so there are no ids for a caller to have resolved. See
// FieldMap, which returns an empty map for the same reason.
func (a *Adapter) Issue(ctx context.Context, key string, _ []string) (*tracker.Issue, error) {
	r, err := a.parseKey(key)
	if err != nil {
		return nil, err
	}
	var w wireIssue
	raw, _, err := a.c.JSONRaw(ctx, a.issuePath(r), nil, &w)
	if err != nil {
		return nil, a.explainRefusal(ctx, err, r.Project)
	}
	a.lastRaw = raw
	return w.toIssue(r.Project), nil
}

// Attachments is refused by name, because GitLab has no such thing.
//
// An upload on GitLab is a project-level file referenced by a Markdown link in
// a description or a note; there is no per-issue attachment listing to read
// and no id to fetch one by. Returning an empty slice would say "this issue
// has none", which is a different claim and the one a person acts on.
func (a *Adapter) Attachments(ctx context.Context, key string) ([]tracker.Attachment, error) {
	if _, err := a.parseKey(key); err != nil {
		return nil, err
	}
	return nil, fmt.Errorf("GitLab has no issue attachments: an upload is a project file "+
		"linked from the description or a note, so %q has no attachment list to read", key)
}
