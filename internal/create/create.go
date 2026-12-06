// Package create holds what a create is asked for and what planning it
// decided, for both `antler pr create` and `antler tui`.
//
// It is a leaf because both of those need the types and internal/cli
// imports internal/tui: put here, neither has to import the other to agree
// on what a create is. It holds data only. The deciding is
// internal/cli's planPRCreate, which is the one place the default branch,
// the refs and the default reviewers are worked out -- the TUI calling
// CreatePR without it sent an empty target (spec
// 2026-10-10-tui-create-issues-and-prs-design.md).
package create

import (
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// PRRequest is a pull-request create as asked for, before any default is
// filled in.
type PRRequest struct {
	Repo forge.RepoRef
	// Source is the bare branch name, never refs/heads/...; the plan adds
	// the prefix.
	Source string
	// Target is the bare branch to merge into; "" means the repository's
	// default branch.
	Target string
	// Title "" falls back to Source.
	Title string
	Body  string
	// Reviewers, Tags and Groups are --reviewer, --reviewer-tag and
	// --reviewer-group.
	Reviewers []string
	Tags      []string
	Groups    []string
	// NoDefaultReviewers is --no-default-reviewers: when nobody is named,
	// do not ask the server for its defaults.
	NoDefaultReviewers bool
	// Draft is --draft: open it as a draft, so the reviewers it names are
	// not asked for a review the moment it exists (#217).
	Draft bool
}

// PRPlan is what planning decided: the intent to send, and the summary the
// confirmation shows.
type PRPlan struct {
	Intent forge.CreateIntent
	// Summary is the text `antler pr create` prints before it asks, byte for
	// byte. The TUI's modal shows the same text, so neither paraphrases.
	Summary string
	// Warning is the reviewer warning `antler pr create` prints to stderr
	// before it asks, byte for byte, or "". It is filled for the TUI only,
	// which shows it above the summary: under the alt screen a line on
	// stderr would scribble over the frame, and the CLI keeps printing it
	// where it always has.
	Warning string
}

// PRDefaults is what a pull-request template is pre-filled with, read before
// the editor opens so that what the person saves is exactly what is sent:
// no default is left to be resolved behind their back.
//
// A read that failed is a Problems line, never an error. The template still
// opens; it says what could not be read, and the planner resolves that
// default at plan time instead.
type PRDefaults struct {
	// Target is the repository's default branch; "" when it could not be
	// read.
	Target string
	// Reviewers are the server's default reviewers for this source and
	// Target, without the caller.
	Reviewers []string
	// ReviewersKnown says Reviewers is an answer. It is false when the read
	// failed, and the template then leaves its Reviewers line out (server
	// defaults at plan time) rather than writing it empty, which would mean
	// nobody.
	ReviewersKnown bool
	// HasGroups is whether this code host has reviewer groups at all.
	HasGroups bool
	Groups    []forge.ReviewerGroup
	// Problems are the reads that failed, one line each, phrased to follow
	// "could not read".
	Problems []string
}

// IssueRequest is an issue create as asked for, the `antler issue create` flags
// as values. Labels is the raw comma-separated --labels text rather than a
// list, because the Jira payload has always carried splitCommas of it -- an
// empty list included -- and the request must not change shape on the way.
type IssueRequest struct {
	Project     string
	Type        string
	Summary     string
	Description string
	Assignee    string
	Parent      string
	Labels      string
	RelatedTo   []string
	LinkType    string
	Fields      []string
}

// IssuePlan is what planning an issue create decided: the intent to send and
// the summary the confirmation shows, byte for byte what `antler issue create`
// prints before it asks.
type IssuePlan struct {
	Intent  tracker.CreateIntent
	Summary string
}

// IssueType is one of a project's issue types, as the template lists them.
type IssueType struct {
	Name    string
	Subtask bool
}

// RequiredField is a create-screen field the pre-filled type requires beyond
// what the template has a line for.
type RequiredField struct {
	ID   string
	Name string
}

// IssueDefaults is what an issue template is pre-filled with, read before the
// editor opens. A read that failed is a Problems line, never an error, for
// the reason PRDefaults gives.
type IssueDefaults struct {
	// Project is the project the issue goes to, as resolved.
	Project string
	// HasTypes is whether this tracker has issue types, sub-tasks and custom
	// fields at all (Jira). Without them the template offers no Type,
	// Parent or Field line, because the planner would refuse each.
	HasTypes bool
	Types    []IssueType
	// Type is the pre-filled type; "" when none could be picked.
	Type     string
	Required []RequiredField
	Problems []string
}
