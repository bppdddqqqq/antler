package tracker

import (
	"encoding/json"
	"strings"

	"github.com/bppdddqqqq/antler/pkg/markup"
)

// Doc is a rich-text body -- an issue description, a comment.
//
// It carries rows rather than a string because the two kinds disagree about
// the wire format and agree about nothing else: Data Center sends wiki markup,
// Cloud sends an ADF tree. The (text, style) row is markup.WikiToLines' own
// shape, chosen so a pane can style a heading while a pipe cannot tell the
// difference, and so that deciding what a heading IS happens once.
type Doc struct {
	Rows []markup.Row
	// Source is the text as the server stores it, which is what an editor must
	// start from: Rows have lost the marks a heading or a code block was made
	// with, and writing them back would strip the original. No --json output
	// carries it.
	Source string
}

// Text is the rows' text half joined, and is what --json emits.
func (d Doc) Text() string {
	parts := make([]string, len(d.Rows))
	for i, r := range d.Rows {
		parts[i] = r.Text
	}
	return strings.Join(parts, "\n")
}

// MarshalJSON emits Text(), not Rows: the row/style split is a rendering
// detail (how a pane draws a heading versus a bullet), and the flattened
// text is the one shape an agent reading --json can rely on across both
// kinds of Jira, whose wire formats agree about nothing (wiki markup versus
// an ADF tree). --json-raw is still how the wire format itself is reached,
// unaffected by this: it prints the server's own bytes, never this type.
func (d Doc) MarshalJSON() ([]byte, error) {
	return json.Marshal(d.Text())
}

// User is an account on ONE source.
//
// There is no Username field, and that is the design rather than an omission.
// Atlassian Cloud has no usernames at all -- only opaque account ids -- so a
// login identifies an account on one source and never a person. ID is
// therefore documented as source-local: Cloud's accountId, Data Center's name.
// Code that wants to carry a login across a source boundary cannot be written
// against this type, which is the point (#45).
type User struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
	Email       string `json:"email,omitempty"`
}

// Issue is one ticket, normalised.
//
// Every field here is something `antler issue` actually prints. That is a
// deliberate bar, not a coincidence: a field that only some future caller
// might want belongs on that caller's own type, not on the one thing every
// tracker kind has to answer identically. StatusCategory, Links, Subtasks,
// WatchCount/Watching/VoteCount/HasVoted and Extra were added after the
// model's first cut specifically because internal/cli was reading them off a
// raw response it had no business decoding -- see each field's own comment
// for why it earns its place.
type Issue struct {
	Key      string `json:"key"`
	Summary  string `json:"summary"`
	Type     string `json:"type"`
	Status   string `json:"status"`
	Priority string `json:"priority"`
	// StatusCategory is Jira's own coarse bucket for Status -- "new",
	// "indeterminate", "done", or something else entirely on a tracker with
	// no such concept. `antler issue` colours the status line by it, which is
	// the only reason it is here: nothing else on the model needs a tracker's
	// internal categorisation of its own workflow.
	StatusCategory string `json:"statusCategory,omitempty"`
	Assignee       *User  `json:"assignee,omitempty"`
	Reporter       *User  `json:"reporter,omitempty"`
	// Creator is who filed the issue, which Jira keeps apart from Reporter:
	// the reporter is a field anyone can edit, the creator is not (#215).
	// Nil where a tracker has no such distinction -- GitLab's and GitHub's
	// author is the reporter.
	Creator     *User    `json:"creator,omitempty"`
	ParentKey   string   `json:"parentKey,omitempty"`
	ParentTitle string   `json:"parentTitle,omitempty"`
	Labels      []string `json:"labels,omitempty"`
	Components  []string `json:"components,omitempty"`
	FixVersions []string `json:"fixVersions,omitempty"`
	// AffectsVersions is Jira's Affects Version field (`versions` on the
	// wire): the releases a defect was found in. Only Jira has one.
	AffectsVersions []string `json:"affectsVersions,omitempty"`
	Updated         string   `json:"updated"`
	Created         string   `json:"created"`
	Description     Doc      `json:"description"`
	// URL is where a person opens the issue. The adapter leaves it empty:
	// the browse route is decided in internal/cli (jiraURL), which fills it
	// for `antler issue` alone, so a listing's rows stay as they were.
	URL string `json:"url,omitempty"`
	// Extra holds the already-rendered text of each custom field id a caller
	// asked Issue for, keyed by that id. Resolving a --field NAME to an id is
	// CLI policy (Issues.Issue's own doc comment says why), but a value's
	// wire shape -- a string, a list, an object carrying the human-readable
	// part under one of a few keys -- is exactly the kind of thing an adapter
	// exists to interpret, the same as Description.
	Extra map[string]string `json:"extra,omitempty"`
	// ExtraIDs is, for each of those ids whose value is an object with an id
	// beside its name -- an Advanced Roadmaps Team, a version or component
	// picker -- that id, or one per object of a list, in the order Extra's
	// text names them. Extra keeps the name, which is what a version or a
	// component is written back by; a Team is written by its id, and this is
	// where a reader finds it. Absent for any field with no such value.
	ExtraIDs map[string][]string `json:"extraIds,omitempty"`
	// Links is what `antler issue` prints under "related:": one entry per linked
	// issue, from THIS issue's own side of the relation. A raw Jira
	// issuelink carries both directions' phrasing (a LinkType's Inward and
	// Outward) and only one populated side; picking the right phrasing for
	// the side that's actually there is wire interpretation, so it happens
	// once, in the adapter, rather than by every caller that wants to print
	// a related-issues list.
	Links []IssueLink `json:"links,omitempty"`
	// Subtasks is what `antler issue` prints under "subtasks:".
	Subtasks []Subtask `json:"subtasks,omitempty"`
	// WatchCount, Watching, VoteCount and HasVoted are `antler issue`'s own
	// summary line ("watchers=3 (incl. you)  votes=1"). A tracker without
	// watches or votes at all answers zero and false, which prints exactly
	// as an issue nobody is watching or has voted for -- indistinguishable,
	// and deliberately so: there is no separate "unsupported" state to carry.
	WatchCount  int64        `json:"watchCount"`
	Watching    bool         `json:"watching"`
	VoteCount   int64        `json:"voteCount"`
	HasVoted    bool         `json:"hasVoted"`
	Attachments []Attachment `json:"attachments,omitempty"`
}

// IssueLink is one related issue, already resolved to this issue's own side
// of the relation.
type IssueLink struct {
	// Label is the relation as read from this side -- "blocks", "is blocked
	// by", and so on -- not the LinkType's Inward/Outward pair a raw payload
	// carries, because only one of those two ever applies to a given link and
	// picking it is the adapter's job, not a caller's.
	Label   string `json:"label"`
	Key     string `json:"key"`
	Summary string `json:"summary"`
}

// Subtask is one child issue, as `antler issue` lists it under its parent.
type Subtask struct {
	Key    string `json:"key"`
	Status string `json:"status"`
	// StatusCategory mirrors Issue's own field, for the same reason: `antler
	// issue` colours a subtask's status the same way it colours the parent's.
	StatusCategory string `json:"statusCategory,omitempty"`
	Summary        string `json:"summary"`
}

// Comment is one comment on an issue.
type Comment struct {
	ID      string `json:"id"`
	Author  User   `json:"author"`
	Created string `json:"created"`
	Updated string `json:"updated"`
	Body    Doc    `json:"body"`
}

// Change is one entry of an issue's history: who changed what, and when.
//
// Two shapes, because the trackers record history two different ways.
// Jira and GitHub say WHICH field moved, from what and to what, so Items
// carries that. GitLab says it in a sentence -- a system note reading
// "assigned to @x" or "changed title from ..." -- and parsing that prose back
// into fields would be a second, drifting answer to what GitLab meant, so
// Text carries the sentence as GitLab wrote it and Items stays empty.
type Change struct {
	// When is the server's own stamp, as sent, like Comment.Created.
	When   string       `json:"when"`
	Author User         `json:"author"`
	Items  []ChangeItem `json:"items,omitempty"`
	Text   string       `json:"text,omitempty"`
}

// ChangeItem is one field's move within a Change. From and To are what the
// server DISPLAYS for the value -- a person's name rather than an account
// key, a status's name rather than its id -- because the id is source-local
// and the display is what anybody reading a history wants. Either is empty
// when the field had no value on that side: an assignment from nobody has
// no From.
type ChangeItem struct {
	Field string `json:"field"`
	From  string `json:"from,omitempty"`
	To    string `json:"to,omitempty"`
}

// Attachment is a file on an issue. Fetching its bytes is deliberately not an
// interface method: that streams to a .part sibling and renames on success,
// which is transport.Stream's contract and not an issue-model concern.
type Attachment struct {
	ID       string `json:"id"`
	Filename string `json:"filename"`
	Size     *int64 `json:"size,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
	Author   *User  `json:"author,omitempty"`
	Created  string `json:"created"`
	// ContentPath is the already-escaped path to fetch the bytes from, on
	// this source's own host. The adapter derives it: the server supplies a
	// content URL, and the fallback when it does not is host-specific --
	// Data Center's is /secure/attachment/{id}/{filename}, which is not a
	// path Cloud has. Without this field the caller would have to guess one,
	// which is how attachment-get would quietly start downloading 404s.
	ContentPath string `json:"-"`
	// URL is where a person opens the file, when the adapter knows one that
	// the issue's own link does not already give. GitLab's uploads set it,
	// being project files; nothing else does yet.
	URL string `json:"url,omitempty"`
}

// Transition is a workflow move an issue can currently make.
type Transition struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	ToName string `json:"to"`
	// Fields is this transition's own screen, in the server's own key order
	// -- the same FieldSchema the create screen is made of, because they are
	// the same thing: a list of what a value may be supplied for and what
	// each one will accept.
	//
	// It carries the whole screen rather than just the required ids because
	// this is what --json answers with, and `antler issue transition <KEY>` is
	// the command an agent reads to learn what --field will take on the move
	// it is about to make. Requires() is the required half, which is all the
	// text listing prints.
	//
	// The WRITE half of the same command still re-reads the raw response for
	// coercion: a value is coerced against allowedValues' own wire objects
	// ({"name": x} versus {"value": x} versus {"key": x}), and that is a
	// request-building concern rather than something this model describes.
	Fields []FieldSchema `json:"fields,omitempty"`
	// ToID is the target status's id where the tracker has one, which is what
	// a board's column holds: two statuses may share a name. Not in --json.
	ToID string `json:"-"`
}

// Requires is the field ids this transition's screen marks required, in the
// order the screen carries them -- what the no-target listing prints as its
// "requires:" hint.
func (t Transition) Requires() []string {
	var ids []string
	for _, f := range t.Fields {
		if f.Required {
			ids = append(ids, f.ID)
		}
	}
	return ids
}

// LinkType is one way two issues may be related.
type LinkType struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Inward  string `json:"inward"`
	Outward string `json:"outward"`
}

// FieldSchema is one field on a screen -- an issue type's create screen, or a
// transition's.
//
// Every field here is something a caller of `antler issue fields` needs to build
// a --field argument the server will accept, which is the bar this type is
// held to: it is the command an agent reads to learn what --field takes, so a
// detail it cannot express is a question that command can no longer answer.
// That is why Array, HasDefaultValue, Operations and AllowedValue's Key are
// here and not left to --json-raw: each is read off the payload by anyone
// coercing a value, and a normalised model that drops them sends its consumer
// back to the wire format the model exists to hide.
type FieldSchema struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Required bool   `json:"required"`
	// Type is the kind ONE value is coerced to. For an array-valued field
	// that is the item's kind, not "array": the field's own type says
	// nothing about what may go in it, and it is the item kind a value has
	// to match. Array is how the two are told apart.
	Type string `json:"type"`
	// Array is true when the field takes a list -- which on the CLI side is
	// what makes a --field value comma-separated rather than a single
	// scalar.
	Array bool `json:"array,omitempty"`
	// HasDefaultValue reports whether the screen fills this field in by
	// itself when nothing is supplied. It is what tells a required field
	// that still needs a value from one that does not.
	HasDefaultValue bool `json:"hasDefaultValue"`
	// Operations is what the screen permits on the field -- "set", "add",
	// "remove" and so on. A field that lists none accepts no edit through
	// this screen at all, which is not something its other fields say.
	Operations []string `json:"operations,omitempty"`
	// AllowedValues is the closed set of options, where the field has one.
	AllowedValues []AllowedValue `json:"allowedValues,omitempty"`
}

// AllowedValue is one option a field with a closed set will accept.
type AllowedValue struct {
	// Label is the option as a person reads it, and as the text screen
	// prints it. An option naming nothing renders as the literal "None",
	// which is what a value screen has always meant when it could name
	// nothing.
	Label string `json:"label"`
	// Key is WHICH wire key carried Label -- "value", "name" or "key". It is
	// on the model rather than reduced away because an accepted value is
	// sent as {Key: Label}, so a caller holding only the label cannot build
	// one: the same option is {"name": "Bug"} on an issuetype field and
	// {"value": "Bug"} on an option field, and nothing else here says which.
	Key string `json:"key,omitempty"`
	// ID is the option's own identifier where the server gives one.
	ID string `json:"id,omitempty"`
}

// Query is what Search narrows on.
//
// Raw is a tracker's own query language, passed through -- both Jira kinds
// speak JQL and `antler jql` exists to send one. The structured fields are what a
// tracker without a query language can still answer; a tracker that cannot
// honour Raw declares FeatureRawQuery absent rather than ignoring it. This is
// forge.PRFilter's idiom: the user-facing name, mapped by each adapter.
type Query struct {
	Raw     string
	Project string
	// Assignee is a login, on a tracker that declares
	// FeatureAssigneeByLogin. Mine is "whoever this credential is", which is
	// NOT the same question and is not answered by resolving a login here:
	// both trackers have it as a first-class filter of their own --
	// currentUser() in JQL, scope/assignee_username on GitLab -- so an
	// adapter answers it the way its server does rather than being handed a
	// login the CLI had to fetch first. Unassigned is separate from Assignee
	// for the reason issuesJQL gives: "nobody" is not a login, and folding it
	// in would need a sentinel string some real user could one day be called.
	Assignee   string
	Mine       bool
	Unassigned bool
	Sprint     bool
	// Status is a workflow state. What counts as one is the tracker's own
	// vocabulary -- a Jira status name, or one of GitLab's two states -- so
	// an adapter that cannot express the value refuses it by name rather
	// than sending it and being answered with a 400.
	Status string
	// OrderBy is the user-facing sort NAME, mapped by each adapter, which is
	// forge.PRFilter's idiom. A name a tracker cannot order by is refused by
	// name, with the ones it has listed.
	OrderBy string
	// Fields are custom field ids to fetch with each issue, rendered into its
	// Extra, as Issues.Issue does for one issue. Resolving a name to an id is
	// CLI policy, as there. A tracker with no custom fields is never handed
	// any: the CLI's resolution answers every name absent there first.
	Fields []string
}
