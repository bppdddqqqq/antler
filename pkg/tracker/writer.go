package tracker

import (
	"context"
	"fmt"
	"net/url"

	"github.com/bppdddqqqq/antler/pkg/jsonorder"
)

// Sender is the seam every tracker mutation goes through.
//
// Declared here rather than imported from pkg/forge, whose Sender has
// the identical signature: the three abstractions are peers and none is the
// others' base, so one depending on a sibling for a type that merely happened
// to be written there first would be a wrong-direction import. Go's
// interfaces are structural, so the CLI's gating sender satisfies both
// without a new type, an adapter or a conversion (spec D3).
type Sender interface {
	// Send performs one mutating request.
	//
	// sent is false when the gate printed the request and sent nothing
	// (--dry-run). That is not an error, and the adapter must stop rather
	// than decode a nil body. It cannot be signalled by either of the other
	// two returns: an error would make a successful preview look like a
	// failure, and a nil body is also what a 204 returns.
	Send(ctx context.Context, method, path string, q url.Values, body any) (resp []byte, sent bool, err error)
}

// IssueWriter is everything a command can change on an issue tracker AND
// every tracker can actually do.
//
// The membership rule is the important part, and it was arrived at by
// getting it wrong: a method belongs here only when all three trackers this
// programme targets have the concept, not merely something that could be
// read as it. Vote and Link were on this interface for exactly one commit,
// with the GitLab adapter refusing both, which is an interface advertising a
// capability one implementation never has -- the inverse of "an interface
// with no implementation is a claim nothing checks", and just as untrue.
// They are optional interfaces below.
//
// What survived the rule, measured against Jira Data Center, GitLab and
// GitHub on 2026-09-21:
//
//	Comment     all three have comments
//	Assign      all three have an assignee
//	Watch       Jira watchers, GitLab subscribe, GitHub subscription
//	Transition  Jira workflow, GitLab state_event, GitHub state
//	Create      all three
//	Edit        all three
//
// Every method takes an INTENT, never a request the caller assembled, which
// is forge.CodeWriter's rule and is here for the same reason: the adapter
// decides what requests a write is made of, so "is this a mutation the gate
// saw" stays answerable in one place.
//
// The confirmation line is NOT here. Every write prints a summary and asks
// before it sends, and that summary is user-facing prose naming an entity; an
// adapter should know nothing about a terminal. See spec D6.
type IssueWriter interface {
	Issues
	// Comment posts one comment and returns it.
	Comment(ctx context.Context, key, text string) ([]byte, error)
	// Assign sets the assignee. A nil login CLEARS it, which is a different
	// request on some trackers from setting it to an empty string -- hence a
	// pointer rather than a sentinel.
	Assign(ctx context.Context, key string, login *string) ([]byte, error)
	// Watch starts or stops the caller watching. me is the caller's own
	// login, which Data Center needs in the request and GitLab does not;
	// resolving it is the CLI's (it already prints it in the confirmation).
	Watch(ctx context.Context, key, me string, on bool) ([]byte, error)
	// Transition moves the issue. See TransitionIntent.
	Transition(ctx context.Context, key string, in TransitionIntent) ([]byte, error)
	// Create files a new issue.
	Create(ctx context.Context, in CreateIntent) ([]byte, error)
	// Edit changes fields on an existing one.
	Edit(ctx context.Context, key string, in EditIntent) ([]byte, error)
}

// IssueVoter is VOTING, which is Jira's and Jira's alone.
//
// An optional interface, reached by type assertion, which is the pattern
// IssueWithFields and PagesTitled already use here: a capability only one
// kind offers is not part of the shared contract, and a caller that wants it
// asks whether this adapter has it.
//
// Measured on 2026-09-21, and the three are not the same thing:
//
//	Jira    POST /issue/{key}/votes, and `hasVoted` says whether YOU voted.
//	        One signal, no alternatives to it, queryable in JQL.
//	GitLab  no /votes endpoint (404). `upvotes`/`downvotes` count one named
//	        award emoji -- thumbsup sat beside eyes, fire, heart, rocket and
//	        smile on the issue measured.
//	GitHub  no /votes endpoint (404). `reactions` is a fixed bag of eight,
//	        of which "+1" is one.
//
// So "vote" maps onto "add a thumbsup" only by interpretation, and the half
// that breaks it is `hasVoted`: neither other tracker can say whether YOU
// reacted without listing every reaction and filtering it. A reaction is not
// a vote, and an abstraction that pretended otherwise would make
// `antler issue vote` mean something different depending on which server
// answered.
type IssueVoter interface {
	// Vote adds or removes the caller's vote.
	Vote(ctx context.Context, key string, on bool) ([]byte, error)
}

// IssueLinker is TYPED issue links, which is Jira's in practice.
//
// Optional for the same reason IssueVoter is, and measured the same day:
//
//	Jira    first-class typed links (blocks / is blocked by / relates to),
//	        with a link-type vocabulary the server publishes.
//	GitLab  /issues/:iid/links exists, but related issues is a PREMIUM
//	        feature -- the endpoint answered 404 on a free-tier project and
//	        answered normally on a paid one. A tier-gated feature cannot be
//	        part of a contract every source must satisfy.
//	GitHub  no such endpoint at all. A relation shows up as a timeline
//	        cross-reference, which is a record that something was mentioned,
//	        not a link somebody created and can name.
type IssueLinker interface {
	// Link relates two issues, or drops the relation.
	Link(ctx context.Context, key string, in LinkIntent) ([]byte, error)
}

// IssueAttacher is UPLOADING files onto an issue. Optional because GitHub
// cannot, and because the two trackers that can mean different things by it:
//
//	Jira    an attachment is a first-class object on the issue, uploaded as
//	        a form in one request and listed by antler issue attachments.
//	GitLab  an upload is a PROJECT file, one per request, that nothing on the
//	        issue shows until a note links it -- so an attach is N uploads
//	        and one note, and antler issue attachments still has nothing to
//	        list afterwards.
//	GitHub  no upload endpoint for an issue at all: the web UI's drag-and-
//	        drop needs a browser session, not a token (#188).
type IssueAttacher interface {
	// Attach uploads every file. A nil result with a nil error is --dry-run,
	// as it is for every other write.
	Attach(ctx context.Context, key string, files []Upload) (*Attached, error)
}

// Attached is what an attach created, as the server reported it.
type Attached struct {
	Attachments []Attachment `json:"attachments"`
	// Note is the id of the comment linking the files, on a tracker where
	// an upload is not itself on the issue. Empty on Jira.
	Note string `json:"note,omitempty"`
	// Raw is the server's own reply for --json-raw. On GitLab, where one
	// attach is several requests, it is {"uploads": [...], "note": {...}}:
	// each reply, in the order they were sent.
	Raw []byte `json:"-"`
}

// Upload is one file to attach: the name the server is told, and its bytes.
// The bytes are in memory, which is why the command caps their size before
// anything is read.
type Upload struct {
	Name    string
	Content []byte
}

// Fields is an already-coerced, source-specific field payload.
//
// It is an ordered object rather than a map because the ORDER is part of the
// contract: --dry-run prints the bytes a command built, and those bytes are
// graded. A map would reorder them on every run.
//
// It is source-specific and says so. Coercing "--field <id>=<value>" against
// a server's own field schemas needs that server's create or edit screen, so
// it is CLI policy on the tracker that has such screens, and it is nil on one
// that does not -- GitLab has no custom fields at all (read spec D6), which
// is why an adapter must treat a non-nil Fields as something to refuse rather
// than something to forward.
type Fields = jsonorder.Object

// CreateIntent is a new issue.
//
// The named fields are the portable ones -- every tracker has a summary, and
// most have the rest. Fields is the escape hatch for a tracker with custom
// fields, and Links likewise: Jira takes ONE link in the same request, so a bad
// link type fails the whole call instead of leaving a ticket behind unlinked;
// the adapter adds any further link after the create (UnlinkedError when one
// of those fails).
type CreateIntent struct {
	Project     string
	Type        string
	Summary     string
	Description string
	Assignee    string
	Labels      []string
	Parent      string
	// ParentRef is Parent as a ParentResolver resolved it before the
	// confirmation, or nil. Only such a tracker reads it; it is carried here
	// rather than looked up again by the create so the request sent is the
	// one the person confirmed, built from the same reads.
	ParentRef *ParentRef
	Fields    *Fields
	Links     []LinkAdd
}

// ParentRef is a parent issue resolved to what a tracker's create takes, and
// the type the child will be filed as. The two ids are the tracker's own
// opaque identifiers (GitLab's GraphQL global ids); the names are what the
// confirmation prints.
type ParentRef struct {
	Key    string // the parent, in the form `antler issue` takes
	Title  string
	ID     string
	Type   string // the type the new issue is filed as under the parent
	TypeID string
}

// ParentResolver is a tracker whose --parent is not a field a create can
// carry as typed, but an opaque id that has to be READ first -- GitLab, whose
// hierarchy is a work-item feature addressed by GraphQL global id (#263).
//
// Optional, and asked for by type assertion, for the reason IssueVoter is:
// Jira's parent is a key in its own create payload and GitHub's is a second
// request after the create, so neither has anything to resolve. The resolve
// is a read, run before the confirmation, so a missing parent or a type the
// project lacks is refused with nothing filed and the prompt can say what
// the issue will hang under.
//
// It is not FeatureSubIssues, and implementing it declares nothing: GitLab's
// route is reachable through this interface while the feature stays
// undeclared until the hierarchy is measured live.
type ParentResolver interface {
	ResolveParent(ctx context.Context, in CreateIntent) (*ParentRef, error)
}

// LinkAdd is one link created alongside an issue.
type LinkAdd struct {
	Type string
	Key  string
}

// UnlinkedError is a create that filed the issue and then failed to add one
// of its links. The issue exists, so the error has to name it: a caller that
// reported only the failure would invite a second create.
type UnlinkedError struct {
	Key     string    // the issue that was created; "" when the reply named none
	Missing []LinkAdd // the links not added, the failed one first
	Err     error
}

func (e *UnlinkedError) Error() string {
	key := e.Key
	if key == "" {
		key = "an issue"
	}
	return fmt.Sprintf("created %s, but could not link it to %s: %v", key, e.Missing[0].Key, e.Err)
}

func (e *UnlinkedError) Unwrap() error { return e.Err }

// Created is false when the create's reply named no key, so there is no
// issue to link from by name.
func (e *UnlinkedError) Created() bool { return e.Key != "" }

// EditIntent is a change to an existing issue.
//
// Every field distinguishes "not given" from "given empty", because the two
// mean different things to a server: an omitted description is left alone and
// an empty one CLEARS it. That is the same distinction forge.EditIntent
// carries for reviewers, arrived at from the other direction -- GitLab's PUT
// is a patch, so sending nothing is safe and sending "" is destructive
// (measured, spec D8).
type EditIntent struct {
	Summary     *string
	Description *string
	// Labels REPLACES the whole list. A non-nil pointer to an empty slice
	// clears it.
	Labels *[]string
	// AddLabels and RemoveLabels are the verb-based half, which keeps the
	// rest of the list.
	AddLabels    []string
	RemoveLabels []string
	Fields       *Fields
}

// TransitionIntent is a workflow move.
//
// ID is the transition's own identifier on a tracker that has a workflow; To
// is the state asked for on one that does not, and an adapter uses whichever
// its server speaks. GitLab has no transition ids -- there are two moves and
// they are named by the state they reach (read spec D3).
type TransitionIntent struct {
	ID      string
	To      string
	Comment string
	Fields  *Fields
}

// LinkIntent relates two issues.
type LinkIntent struct {
	Type  string
	Other string
	// Remove deletes the link rather than adding it. Jira addresses a link by
	// its own id for that, which is why this carries one.
	Remove   bool
	RemoveID string
}

// IssueType is one kind of issue a project takes. CreateMeta reads its fields
// by ID.
type IssueType struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Subtask bool   `json:"subtask,omitempty"`
}

// IssueTypeLister is a tracker whose projects each choose their issue types.
// Asked for by type assertion: GitHub and GitLab have one kind, fixed.
type IssueTypeLister interface {
	IssueTypes(ctx context.Context, project string) ([]IssueType, error)
}

// AssigneeFinder answers who an issue can be given to, matching text. A User's
// ID is what Assign takes.
type AssigneeFinder interface {
	Assignable(ctx context.Context, key, text string, limit int) ([]User, error)
}

// NewestCommenter is a tracker whose Comments starts at the oldest, and which
// can be asked for the end of a long conversation instead. The answer is
// oldest first; the total is negative where the server gave none and there
// may be more. Jira's Comments already reads the newest, so it has none.
type NewestCommenter interface {
	NewestComments(ctx context.Context, key string, limit int) ([]Comment, int, error)
}
