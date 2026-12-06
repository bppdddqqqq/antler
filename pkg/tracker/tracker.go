// Package tracker is the issue-tracker abstraction: one interface per
// capability, with a per-kind implementation, the same arrangement
// pkg/forge has for code hosts.
package tracker

import "context"

// Feature names a capability a tracker may or may not have.
//
// Three adapters ship: jirav2 declares all four on Data Center (Cloud has no
// logins, so not assignee-by-login), gitlabv4 and githubv3 one each. They
// are declared rather than assumed because the alternative is a call site
// that discovers the answer as a 400 naming an internal field id -- see
// Capabilities. The second adapter is what made the set start earning its
// keep, and every absence it declares is a command that refuses by name
// instead of sending a request its server was never going to understand.
const (
	// FeatureRawQuery: Search honours Query.Raw, in the language
	// Capabilities.Language names.
	FeatureRawQuery = "raw-query"
	// FeatureAssigneeByLogin: Query.Assignee may be a login rather than an
	// account identifier. A tracker that identifies accounts only by an
	// opaque id would leave this out and resolve the login itself, or refuse
	// by name.
	FeatureAssigneeByLogin = "assignee-by-login"
	// FeatureIssueLinks: LinkTypes and issue linking exist at all.
	FeatureIssueLinks = "issue-links"
	// FeatureSprint: a listing can be narrowed to the project's open sprint
	// (Query.Sprint). Jira declares it and answers it in JQL, `sprint in
	// openSprints()`, which its JQL-speaking callers build. A tracker that
	// cannot declares nothing and refuses Query.Sprint by name before any
	// request -- GitLab (an iteration is not modelled) and GitHub (a
	// milestone is not a sprint, #145). The two must agree, which
	// internal/cli's TestEveryTrackerDecidesAboutSprint checks.
	FeatureSprint = "sprint"
	// FeatureIssueWithComments: IssueWithCommentsReader answers in ONE
	// request. Declared separately from implementing the interface because
	// the method can exist on an adapter whose deployment has not been
	// measured: jirav2 serves Cloud too, and only Data Center's embedded
	// comment page has been looked at. A caller asks for both.
	FeatureIssueWithComments = "issue-with-comments"
	// FeatureSubIssues: CreateIntent.Parent files the new issue as a child
	// of another one that is not a sub-task screen -- GitHub's sub-issues.
	// Jira does not declare it: its --parent is a field in the create's own
	// payload -- `parent` for a sub-task type (and for every type on Cloud),
	// Epic Link under a Data Center epic -- planned against the create
	// screen before any adapter is asked.
	// GitLab does not either, until its work-item hierarchy is measured live
	// (#263): its --parent is a GraphQL workItemCreate reached through the
	// optional ParentResolver, written from GitLab's documentation. A tracker
	// with neither has --parent refused by name before a request.
	FeatureSubIssues = "sub-issues"
	// FeatureBoards: BoardReader answers. Declared separately from
	// implementing the interface for FeatureIssueWithComments' reason: jirav2
	// serves Cloud too, and only Data Center's agile API has been measured,
	// so Cloud implements the methods and declares nothing. A caller asks
	// for both, and a tracker with neither has a board refused by name.
	FeatureBoards = "boards"
)

// The query languages a tracker's Query.Raw can be written in.
//
// Named, and not folded into FeatureRawQuery, because "has a query language"
// and "speaks JQL" stopped being one fact when GitLab and GitHub started
// honouring Raw (#162): internal/cli builds JQL for antler issues and antler mine,
// and handing that string to GLQL would be a 400 at best and a different set
// at worst. A caller that builds a query asks for the language it builds in.
const (
	LanguageJQL = "jql"
	// LanguageGLQL is GitLab Query Language, sent to POST /api/v4/glql.
	LanguageGLQL = "glql"
	// LanguageGitHub is GitHub's issue search syntax, sent to /search/issues.
	LanguageGitHub = "github"
)

// Capabilities declares what a tracker can express, so a refusal is declared
// rather than discovered as a 400 naming an internal field id.
type Capabilities struct {
	Features []string
	// Language is what Query.Raw is written in, "" when FeatureRawQuery is
	// absent.
	Language string
}

// Speaks reports whether Query.Raw is honoured in this language.
func (c Capabilities) Speaks(language string) bool {
	return c.Can(FeatureRawQuery) && c.Language == language
}

// Can reports whether a feature is one this tracker has.
func (c Capabilities) Can(feature string) bool {
	for _, f := range c.Features {
		if f == feature {
			return true
		}
	}
	return false
}

// ProjectDefaulter is a tracker whose Search addresses ONE project and, given a
// Query naming none, picks it from its own configuration -- or refuses.
//
// Optional, and asked for by type assertion, because it is not universal: Jira
// searches across projects and needs no default. GitLab and GitHub address one
// project (one repository) per search, which is unambiguous with one
// configured and a refusal by name with several.
//
// It exists so antler tui can ask the question at LOAD (#151). The shipped
// "Assigned to me" names no project; on a multi-repo GitLab or GitHub
// organisation it would otherwise launch as a tab that refuses when fetched.
// Search calls DefaultProject itself, so the two cannot give different
// answers; internal/cli's TestEveryTrackerSaysWhetherItCanSearchWithNoProject
// checks that a tracker refusing a no-project search implements this.
type ProjectDefaulter interface {
	// DefaultProject is the project a Query naming none is searched in, or
	// the refusal Search returns for such a Query, before any request.
	DefaultProject() (string, error)
}

// NoDefaultProjectError is DefaultProject's refusal when the source
// configures no project or repository at all. It is a type so a caller can
// add the step that configures one in its own terms -- the command line names
// a command, which pkg/ never does -- without matching on the wording.
type NoDefaultProjectError struct{ Msg string }

func (e *NoDefaultProjectError) Error() string { return e.Msg }

// IssueWithCommentsReader reads an issue and its comments in one request.
//
// Optional, and asked for by type assertion, because it is a property of a
// wire format rather than of trackers: Jira Data Center embeds the comment
// page in the issue's own response when asked for the field (measured
// 2026-09-25: a page of up to 1000, total matching on every issue checked),
// where GitLab's notes are the activity stream and a separate endpoint. The
// caller is antler tui's detail pane, which is the issue and its comments
// together -- two requests per row the cursor rests on, where this is one.
//
// total is the server's own count, which can exceed len(comments) when the
// embedded page is full -- and that page is the OLDEST comments, which is the
// opposite end from the one Issues.Comments keeps, so a caller saying which
// comments are missing says the newer ones here.
type IssueWithCommentsReader interface {
	IssueWithComments(ctx context.Context, key string) (*Issue, []Comment, int, error)
}

// HistoryReader lists an issue's history: assignments, status moves, edits.
//
// Optional, and asked for by type assertion, for ProjectDefaulter's reason:
// every tracker shipped today keeps one, but in three unrelated shapes (see
// Change), and a tracker added later that keeps none should refuse by name
// rather than be made to answer with an empty list that reads as "nothing
// ever changed here".
//
// The history comes back oldest first, plus the server's own count of how
// many entries exist -- which can exceed len(changes) when the server
// answered with one page of a longer history -- or -1 when the server did
// not say. The count is separate for Comments' reason: a truncated history
// must not read as a complete one.
type HistoryReader interface {
	History(ctx context.Context, key string) ([]Change, int, error)
}

// Issues is the read interface. Every method addresses ONE source.
type Issues interface {
	// Issue fetches one issue. fields names extra custom fields to ask for by
	// ID, resolved by the caller -- CLI policy, because --field is a flag and
	// the adapter has no business knowing about it.
	Issue(ctx context.Context, key string, fields []string) (*Issue, error)
	// Search returns issues matching q, newest first, at most limit of them,
	// plus the server's own reported total.
	//
	// limit reaches the request rather than filtering after: the Python implementation's own
	// -n is the server's page size, and hardcoding one here would silently
	// ignore every -n but the adapter's default -- the trap forge.Code.Diff's
	// contextLines fell into before it was made a parameter.
	//
	// The total is a second return value for the exact reason Comments' own
	// is: once limit bounds a page, len(issues) and "how many actually match"
	// are different questions, and printing len() as the total understates
	// every project with more open issues than fit on one page -- "5
	// matching; showing 5" where the truth is "214 matching; showing 5".
	// This is not how the interface was first cut; Comments hit the identical
	// gap one task earlier; see the antler jql/issues/mine rewire.
	Search(ctx context.Context, q Query, limit int) ([]Issue, int, error)
	// Comments lists an issue's comments, oldest first, plus the server's own
	// reported total.
	//
	// A total above len(comments) means the comments NOT read are the older
	// ones: an adapter that reports one holds the newest limit, which is what
	// a person opening an issue reads for (D8), and antler tui and `antler
	// issue comments` say "older ones not loaded" on the strength of it. An
	// adapter that can only read the oldest page reports len(comments) or
	// TotalUnknown rather than a total that would say the wrong end is
	// missing.
	//
	// The total is returned separately rather than left for a caller to
	// compute as len(comments), because those two answer different
	// questions the moment limit bounds the page: len() is how many arrived,
	// the server's total is how many exist. Printing len() as if it were the
	// total understates a busy issue -- "20 of 20" instead of "20 of 143" --
	// which is exactly the mistake this signature exists to make impossible
	// to write by accident. A source with no such count of its own reports
	// len(comments), the same fallback the Python implementation's own cmd_comments uses
	// when the server response omits "total".
	Comments(ctx context.Context, key string, limit int) ([]Comment, int, error)
	// Attachments lists an issue's attachments. Fetching the bytes is not here;
	// see Attachment's own comment.
	Attachments(ctx context.Context, key string) ([]Attachment, error)
	// Transitions lists the workflow moves the issue can currently make.
	Transitions(ctx context.Context, key string) ([]Transition, error)
	// CreateMeta is what an issue type requires before it can be created.
	CreateMeta(ctx context.Context, project, issueType string) ([]FieldSchema, error)
	// LinkTypes lists the ways two issues may be related.
	LinkTypes(ctx context.Context) ([]LinkType, error)
	// FieldMap maps a custom field's display name to its id on this source.
	//
	// Per source, never global: the same name is a different id on every
	// deployment, which is why no id is hardcoded anywhere in this tool.
	FieldMap(ctx context.Context) (map[string]string, error)
	// Me is the account this source's credential belongs to.
	//
	// An adapter guarantees DisplayName is identifying or returns an error.
	// antler whoami treats a response that identifies nobody as a failure on
	// purpose -- printing OK beside "None (None)" is how a dead VPN once read
	// as a working setup -- and Cloud returns no name field at all, so the
	// adapter chooses what identifies an account on ITS source.
	Me(ctx context.Context) (User, error)
	// Capabilities declares what this tracker can express.
	Capabilities() Capabilities
}

// Project is one project a tracker lists: the key an issue key starts with,
// and the name a person knows it by.
type Project struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

// ProjectLister lists the projects the credential can see, at most limit of
// them; more is whether the server had others past the limit, so a count
// read from the list is said as "N+" rather than as a total it is not.
//
// Optional, and asked for by type assertion: `antler setup` offers the list
// when it asks which project a person works in, and only Jira has one to
// offer -- a GitLab or GitHub project is a repository, which the code role
// already names. A tracker without it is asked for a key by name instead.
type ProjectLister interface {
	Projects(ctx context.Context, limit int) (projects []Project, more bool, err error)
}

// CustomField is one custom field an issue has a value in: its id, the name
// the tracker gives it, and the value as text.
type CustomField struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Value string `json:"value"`
	// ValueIDs is, where the value is an object with an id beside its name
	// (or a list of them), each such id, as Issue.ExtraIDs says it. Value
	// keeps the name.
	ValueIDs []string `json:"valueIds,omitempty"`
}

// CustomFieldReader lists every custom field an issue has set (#216). Optional,
// and asked for by type assertion: only Jira has custom fields, so GitLab and
// GitHub refuse by name rather than answering an empty list that would read as
// "this issue sets none".
type CustomFieldReader interface {
	CustomFields(ctx context.Context, key string) ([]CustomField, error)
}
