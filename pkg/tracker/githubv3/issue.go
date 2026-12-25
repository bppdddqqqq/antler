package githubv3

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/bppdddqqqq/antler/pkg/markup"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// wireUser is GitHub's user object. It carries a login, which Jira Cloud does
// not carry at all -- see Capabilities.
type wireUser struct {
	Login string `json:"login"`
	ID    int64  `json:"id"`
}

func (u *wireUser) toUser(source string) *tracker.User {
	if u == nil || u.Login == "" {
		return nil
	}
	// The ID is qualified by the source, because a login is source-local and
	// two servers can each have a "bppdddqqqq" who are not the same person
	// (#45). DisplayName is the bare login: GitHub's /issues payload carries
	// no real name, and fetching one per row would be a request per author.
	return &tracker.User{ID: source + ":" + u.Login, DisplayName: u.Login}
}

type wireLabel struct {
	Name string `json:"name"`
}

type wireMilestone struct {
	Title string `json:"title"`
}

// wireIssue is one item from /issues or /issues/{n}.
type wireIssue struct {
	Number    int64          `json:"number"`
	Title     string         `json:"title"`
	State     string         `json:"state"`
	Body      string         `json:"body"`
	User      *wireUser      `json:"user"`
	Assignee  *wireUser      `json:"assignee"`
	Labels    []wireLabel    `json:"labels"`
	Milestone *wireMilestone `json:"milestone"`
	CreatedAt string         `json:"created_at"`
	UpdatedAt string         `json:"updated_at"`
	HTMLURL   string         `json:"html_url"`
	// PullRequest is the discriminator, and it is why this field exists at
	// all: GET /issues returns pull requests as well as issues, and the ONLY
	// thing distinguishing them in the payload is the presence of this key.
	// Measured at 54 pull requests among 68 items on this toolchain's own
	// repository. See isPullRequest.
	PullRequest *struct {
		URL string `json:"url"`
	} `json:"pull_request"`
}

// isPullRequest reports whether this item is a pull request rather than an
// issue.
//
// This is the single most consequential line in the package. GET
// /repos/{owner}/{repo}/issues returns both, and 79% of what it returned when
// measured was not an issue. An unfiltered listing is not subtly wrong; it is
// mostly wrong, and every wrong row looks exactly like a right one.
func (w wireIssue) isPullRequest() bool { return w.PullRequest != nil }

// statusCategory maps GitHub's two states onto the coarse bucket `antler issue`
// colours by. GitHub has no workflow of Jira's kind, so there is no
// "indeterminate" to report and claiming one would be an invention.
func statusCategory(state string) string {
	if strings.EqualFold(state, "closed") {
		return "done"
	}
	return "new"
}

func (w wireIssue) toIssue(source, repo string) *tracker.Issue {
	labels := make([]string, 0, len(w.Labels))
	for _, l := range w.Labels {
		labels = append(labels, l.Name)
	}
	var fixVersions []string
	if w.Milestone != nil && w.Milestone.Title != "" {
		// A milestone is the nearest thing GitHub has to a fix version: a
		// named bucket a maintainer puts an issue in for a release. Mapping it
		// there beats dropping it, and beats inventing a field for it.
		fixVersions = []string{w.Milestone.Title}
	}
	return &tracker.Issue{
		Key:            repo + "#" + strconv.FormatInt(w.Number, 10),
		Summary:        w.Title,
		Type:           "issue",
		Status:         w.State,
		StatusCategory: statusCategory(w.State),
		Assignee:       w.Assignee.toUser(source),
		Reporter:       w.User.toUser(source),
		Labels:         labels,
		FixVersions:    fixVersions,
		Created:        w.CreatedAt,
		Updated:        w.UpdatedAt,
		Description:    tracker.Doc{Rows: markup.MarkdownToLines(w.Body), Source: w.Body},
	}
}

// Issue fetches one issue.
//
// It refuses a pull request by name rather than returning it as an issue.
// /issues/{n} answers for both -- the numbering is shared -- so asking for a
// pull request's number here succeeds at the server and would hand back
// something the caller did not ask for.
func (a *Adapter) Issue(ctx context.Context, key string, _ []string) (*tracker.Issue, error) {
	ref, err := a.parseKey(key)
	if err != nil {
		return nil, err
	}
	base, err := ref.base()
	if err != nil {
		return nil, err
	}
	var w wireIssue
	raw, _, err := a.c.JSONRaw(ctx, base+"/issues/"+url.PathEscape(ref.Number), nil, &w)
	if err != nil {
		return nil, err
	}
	a.lastRaw = raw
	if w.isPullRequest() {
		return nil, fmt.Errorf("%s is a pull request, not an issue.\n"+
			"  GitHub numbers both in one sequence; read it with:  antler pr %s", ref, ref)
	}
	return w.toIssue(a.source, ref.Repo), nil
}

// Attachments: GitHub has none as a first-class concept. An image in a body is
// a markdown link to user-content, which is not a file on the issue, so
// reporting an empty list is the honest answer rather than scraping the body
// for URLs and calling them attachments.
func (a *Adapter) Attachments(ctx context.Context, key string) ([]tracker.Attachment, error) {
	if _, err := a.parseKey(key); err != nil {
		return nil, err
	}
	return nil, nil
}
