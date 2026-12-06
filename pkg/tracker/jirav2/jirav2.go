// Package jirav2 speaks Jira's /rest/api/2: a bearer PAT, descriptions in wiki
// markup, and a login for an identity.
//
// Named for the REST contract rather than the deployment. jiradc and jiracloud
// would be two names for something that is not the axis: Cloud's /rest/api/3 is
// a different contract -- ADF descriptions, accountId identity -- and if Cloud
// also serves /rest/api/2 then a Cloud source configured for it reuses THIS
// package wholesale. Which deployment answered is not what a caller needs to
// know; which contract it speaks is.
package jirav2

import (
	"errors"

	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// errNoSender is what an adapter built for reads answers when a write is
// attempted through it. It is a programming error rather than a user-facing
// one -- internal/cli builds a writer through issueWriter(), which always
// supplies a Sender -- so it says so plainly rather than suggesting a fix.
var errNoSender = errors.New("this tracker adapter was built for reads: no Sender, so no write can reach the gate")

// Adapter implements tracker.Issues. Writes stay in internal/cli for Phase 1.
type Adapter struct {
	c *transport.Client
	// deployment is "cloud" or "" (Data Center), decided by the contract the
	// source declared and passed in. Three things hang off it -- the search
	// endpoint, the user field, and whether an assignee can be a login -- and
	// all three used to be derived here from the hostname.
	deployment string
	me         *tracker.User // memoised; one process is one run
	features   []string
	// lastRaw is the bytes of the most recent GET, kept for LastRaw(). See
	// its own doc comment in issue.go.
	lastRaw []byte
	// sender is nil on a read-only adapter. Every mutation goes through it,
	// which is what keeps write.Call the single funnel.
	sender tracker.Sender
}

// New builds the adapter around an already-authenticated client.
// DeploymentCloud is the deployment string an Atlassian Cloud source carries.
// It arrives from the contract the source declared; this package does not
// derive it from a hostname, because doing so was one of four copies of the
// same guess.
const DeploymentCloud = "cloud"

// New builds the adapter for a deployment. An empty deployment is Data
// Center, which is what every unpinned source is and what every test that
// constructs this adapter by hand means.
//
// Cloud does NOT declare FeatureAssigneeByLogin, and that is the point of
// passing the deployment in rather than defaulting it: Cloud has no usernames
// on any API version -- a user object carries accountId, accountType, active,
// avatarUrls, displayName, self and timeZone, and no name at all. A tracker
// claiming it can take a login in an assignee clause, on a server with no
// logins, is a claim that fails at the server with a 400 naming a field the
// user never typed.
func New(c *transport.Client, deployment string) *Adapter {
	features := []string{
		tracker.FeatureRawQuery,
		tracker.FeatureIssueLinks,
		// Both deployments, because the answer is a JQL clause the callers
		// build (`sprint in openSprints()`), not a parameter this adapter
		// maps. That clause has only been run against Data Center; whether
		// a given Jira has sprints at all is the server's to answer.
		tracker.FeatureSprint,
	}
	if deployment != DeploymentCloud {
		features = append(features, tracker.FeatureAssigneeByLogin,
			// Measured on Data Center only; see IssueWithComments.
			tracker.FeatureIssueWithComments,
			// The agile API was measured on Data Center (2026-11-12), and only
			// there; see board.go. Cloud's has not been, so it declares none.
			tracker.FeatureBoards)
	}
	return &Adapter{c: c, deployment: deployment, features: features}
}

// Capabilities: Data Center speaks JQL, takes a login in an assignee clause,
// has issue links, and has sprints.
//
// The set is a field rather than a literal so a test can vary it: a refusal
// that is never exercised is a refusal nobody knows works.
func (a *Adapter) Capabilities() tracker.Capabilities {
	return tracker.Capabilities{Features: a.features, Language: tracker.LanguageJQL}
}

// Me is real from Task 5 -- the smallest method through the seam, chosen
// because whoami is one line of output and a Go-side golden already covers
// it. Issue and Attachments are real from Task 6; see issue.go. Comments is
// real from Task 7; see comment.go. Search is real from Task 8; see
// search.go. FieldMap is real from Task 9; see meta.go. Transitions,
// CreateMeta and LinkTypes are real from Task 10, completing the adapter;
// see meta.go.

var _ tracker.Issues = (*Adapter)(nil)

var _ tracker.BoardReader = (*Adapter)(nil)
