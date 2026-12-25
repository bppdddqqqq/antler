// Package gitlabv4 implements tracker.Issues over GitLab's /api/v4 issues:
// reads only.
//
// Named for the REST contract rather than the deployment, like its siblings
// and like pkg/forge/gitlabv4, which speaks the same contract for the
// code role. They are separate packages rather than one because they
// implement different interfaces over different endpoints and share nothing
// but a hostname -- merging them would put forge's ten writes in the import
// graph of every command that reads a ticket.
//
// The contract here was MEASURED against gitlab.com rather than read, for the
// reason the repo already had: GitLab's documented line_code example was
// wrong. Two of the measurements contradict what the documentation implies,
// and each is recorded where the code depends on it -- see totalOf in
// search.go and isSystem in comment.go.
package gitlabv4

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/transport"
	"github.com/bppdddqqqq/antler/pkg/transport/web"
)

// Adapter reads one GitLab source's issues.
type Adapter struct {
	c *transport.Client
	// source is the configured source's NAME, for the same reason the forge
	// adapter takes one: a login decoded without it is a login nobody can
	// place (#45). tracker.User carries no Source field of its own, so this
	// is not stamped onto one today -- it is here so the refusals can say
	// which source refused, which is the other half of the same problem.
	source string
	// projects is the configured project list, in configuration order. It is
	// what a bare "#42" resolves against and what Spaces' sibling in the wiki
	// adapter lists: a GitLab project is the container for all three roles, so
	// the issues role addresses the same repos the code role does, with no new
	// configuration key (spec D9).
	projects []string
	me       *tracker.User // memoised; one process is one run
	lastRaw  []byte
	// sender is nil on a read-only adapter. Every mutation goes through it,
	// which is what keeps write.Call the single funnel.
	sender tracker.Sender
}

// New builds the adapter around an already-authenticated client.
func New(c *transport.Client, source string, projects []string) *Adapter {
	return &Adapter{c: c, source: source, projects: projects}
}

// Capabilities declares two features and, by omission, two absences.
//
// GitLab takes assignee_username directly, so a login needs no lookup. Its
// query language is GLQL, not JQL, so it declares FeatureRawQuery in that
// language (#162) and a caller building JQL never reaches it -- see
// tracker.LanguageJQL. It has related issues, but with no link TYPE in Jira's
// sense, so declaring FeatureIssueLinks would be the false equivalence
// Capabilities exists to prevent (spec D2).
func (a *Adapter) Capabilities() tracker.Capabilities {
	return tracker.Capabilities{
		Features: []string{tracker.FeatureAssigneeByLogin, tracker.FeatureRawQuery},
		Language: tracker.LanguageGLQL,
	}
}

// LastRaw is the bytes of the most recent read, for --json-raw.
func (a *Adapter) LastRaw() []byte { return a.lastRaw }

// base is one project's own API root. The whole namespace path goes in as ONE
// escaped segment, which transport.Client.Do is documented to preserve.
func base(project string) string {
	return "/api/v4/projects/" + url.PathEscape(project)
}

// issueRef is an issue addressed the way GitLab names one.
type issueRef struct {
	Project string
	IID     string
}

func (r issueRef) String() string { return r.Project + "#" + r.IID }

// parseKey reads "group/project#42", "#42" or "42".
//
// An iid is per project, not global -- "#42" exists in every project GitLab
// hosts -- so the key a caller passes carries the project, which is exactly
// what GitLab's own references.full prints (spec D1). A bare number resolves
// against the configured project because the common case is working in one and
// the CLI already knows which; with more than one configured it is REFUSED by
// name rather than guessed at, because guessing which project a number belongs
// to is how somebody comments on the wrong issue.
func (a *Adapter) parseKey(key string) (issueRef, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return issueRef{}, fmt.Errorf("no issue was named")
	}
	if project, iid, found := strings.Cut(key, "#"); found && project != "" {
		if err := validIID(iid); err != nil {
			return issueRef{}, fmt.Errorf("%q is not a GitLab issue: %w", key, err)
		}
		return issueRef{Project: project, IID: iid}, nil
	}
	bare := strings.TrimPrefix(key, "#")
	if err := validIID(bare); err != nil {
		return issueRef{}, fmt.Errorf("%q is not a GitLab issue: %w. "+
			"A GitLab issue is <group>/<project>#<iid>, and an iid is per project", key, err)
	}
	switch len(a.projects) {
	case 0:
		return issueRef{}, fmt.Errorf("%q names no project, and source %q has none configured. "+
			"Write it as <group>/<project>#%s", key, a.source, bare)
	case 1:
		return issueRef{Project: a.projects[0], IID: bare}, nil
	}
	return issueRef{}, fmt.Errorf("%q names no project, and source %q has %d configured, so #%s is ambiguous.\n"+
		"  write it as one of:  %s",
		key, a.source, len(a.projects), bare, strings.Join(suffixed(a.projects, "#"+bare), "  "))
}

func suffixed(ss []string, suffix string) []string {
	out := make([]string, len(ss))
	for i, s := range ss {
		out[i] = s + suffix
	}
	return out
}

func validIID(s string) error {
	if s == "" {
		return fmt.Errorf("it has no number after its #")
	}
	if n, err := strconv.Atoi(s); err != nil || n <= 0 {
		return fmt.Errorf("%q is not an issue number", s)
	}
	return nil
}

// featureRefusal turns a 403 on a feature endpoint into a sentence naming the
// two things it can be.
//
// This is the one a user meets first, and it is the measurement that prompted
// it: a GitLab project with issues or the wiki switched off answers 403, not
// 404 and not an empty list -- indistinguishable from a token lacking scope
// unless somebody says so, and the configured project has BOTH disabled (spec
// D8). The adapter does not guess which of the two it is: it has no way to
// know, and a wrong guess sends the reader to the wrong place.
//
// Exported because the wiki adapter in pkg/wiki/gitlabv4 needs the
// identical sentence for the identical reason, and two copies of a refusal
// are two refusals that drift.
func FeatureRefusal(err error, project, feature string) error {
	if transport.StatusOf(err) != web.StatusForbidden {
		return err
	}
	return fmt.Errorf("GitLab refused %s for %s (HTTP 403).\n"+
		"  either %s is disabled for that project, or this credential cannot see it --\n"+
		"  the server does not say which, so check the project's settings first",
		feature, project, feature)
}

// DisabledRefusal is the sentence for a feature the project itself reports as
// switched off.
//
// Separate from FeatureRefusal because this one is CERTAIN: the project
// endpoint said so, so there is no "or the credential cannot see it" to hedge
// with. Exported for the same reason FeatureRefusal is.
func DisabledRefusal(project, feature string) error {
	return disabledError{project: project, feature: feature}
}

// disabledError is DisabledRefusal's sentence as a type, so a search across
// several projects can tell "this one has its issues off" -- an answer, and
// an empty one -- from a failure (tracker.ErrSkipProject).
type disabledError struct{ project, feature string }

func (e disabledError) Error() string {
	return fmt.Sprintf("%s are disabled for %s, so it has none to show.\n"+
		"  enable them in the project's settings, or point antler at another project",
		e.feature, e.project)
}

func (e disabledError) Unwrap() error { return tracker.ErrSkipProject }

// accessLevel asks the project itself whether a feature is switched on.
//
// This exists because of a measurement that CONTRADICTS the phase's own spec,
// and the contradiction is the dangerous shape rather than a detail. D8 says a
// project with the feature disabled answers 403. The wiki does. **Issues do
// not**: GET /projects/:p/issues on a project with issues_access_level
// "disabled" returns 200, an empty array and X-Total: 0 -- indistinguishable
// from a project that simply has no issues, which is exactly the silent wrong
// answer this phase was measured to avoid. Measured against the configured
// project on 2026-09-21; the spec's own evidence row cites the wikis endpoint
// for both, which is how the gap got in.
//
// It returns "" when the question cannot be answered -- the request failed, or
// the field is absent -- because a probe that fails must not turn a working
// read into an error. The caller then reports what it had.
func (a *Adapter) accessLevel(ctx context.Context, project, field string) string {
	var proj map[string]any
	if _, _, err := a.c.JSONRaw(ctx, "/api/v4/projects/"+url.PathEscape(project), nil, &proj); err != nil {
		return ""
	}
	s, _ := proj[field].(string)
	return s
}

// explainRefusal turns a failed issues request into the best sentence
// available for it.
//
// A 403 is FeatureRefusal's hedged one. A 404 is the other half of the same
// measurement: on a project with issues disabled, one issue answers 404, which
// reads as "no such issue" and sends the reader to look for a typo that is not
// there. Asking the project settles it, and only on a path that has already
// failed -- so the extra request costs nothing a working read would notice.
func (a *Adapter) explainRefusal(ctx context.Context, err error, project string) error {
	switch transport.StatusOf(err) {
	case web.StatusForbidden:
		return FeatureRefusal(err, project, "issues")
	case 0:
		// Not an HTTP status at all: a transport failure, or HTML from an SSO
		// portal. Those have their own sentences already.
		if !errors.Is(err, transport.ErrNotFound) {
			return err
		}
	}
	if a.accessLevel(ctx, project, "issues_access_level") == "disabled" {
		return DisabledRefusal(project, "issues")
	}
	return err
}

var _ tracker.Issues = (*Adapter)(nil)
