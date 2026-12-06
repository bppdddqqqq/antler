package forge

import (
	"context"
	"fmt"
	"net/url"
	"time"
)

// Code is everything a command can READ from a code host.
//
// Read and write are two interfaces rather than one, and the split is
// load-bearing: an adapter can satisfy Code without satisfying CodeWriter, so
// "this forge cannot write yet" is a type assertion at one call site rather
// than a list somebody has to remember to update.
// ListTruncation is the optional half of a listing: whether the rows returned
// were bounded by the caller's limit rather than by the server running out.
//
// Optional rather than a method on Code, and asked for by type assertion, for
// the reason LastRaw is shaped that way: it is a fact about the LAST call, not
// a capability, and an adapter that cannot answer stays silent instead of
// lying with a false.
//
// It matters because a state filter runs client-side over whatever was
// fetched. `pr list --state merged -n 300` can answer 0 on a repository that
// has merged pull requests, purely because they sit past the window -- a
// wrong answer with no error, which is the shape this repo treats as worst.
type ListTruncation interface {
	// ListTruncated reports whether the most recent listing stopped at the
	// limit. It is deliberately "there may be more" rather than "there is
	// more": a list whose length is exactly the limit is indistinguishable
	// from one with a further page, and confirming would cost a request to
	// answer a question the caller can resolve by raising the limit.
	ListTruncated() bool
}

// Bound is where a walk bounded by its caller's limit stopped.
type Bound struct {
	// Truncated reports that the walk stopped at the limit -- or at the
	// adapter's own page cap -- while the server listed more after it. It is
	// the server's word wherever the server gives one (isLastPage,
	// X-Next-Page, Link); a listing whose host says nothing more than a full
	// page reads one at the limit as "there may be more", ListTruncated's
	// reasoning.
	Truncated bool
	// NewestFirst reports the order the server lists in, which says what a
	// truncated walk left unread: the oldest entries when true, the newest
	// when false.
	NewestFirst bool
}

// PRPager is PRs with whether the listing stopped at its limit, handed back
// beside the list: ListTruncation's answer without "the last call", for
// CommentPager's reason -- antler tui lists several repositories' pull
// requests at once through one adapter, so the last call is whichever
// finished last. Optional for ListTruncation's reason; every shipped code
// adapter implements it. Truncated here is ListTruncated's "there may be
// more", for the reason that method's doc gives.
type PRPager interface {
	PagedPRs(ctx context.Context, repo RepoRef, f PRFilter) ([]PullRequest, Bound, error)
}

// CutNote is what a listing says about threads a truncated walk left unread,
// for limit, the -n that bounded it (<= 0 for none, when the adapter's page
// cap was what stopped it). It is "" for a walk that read to the end.
//
// Here rather than in a renderer for ApprovalText's reason: `antler pr
// comments` and antler tui's thread view both say it, and two copies of one
// sentence come to say two things. No host sends a count of threads, so it
// cannot say "N of M"; it says which end is missing instead, which differs by
// host.
func (b Bound) CutNote(limit int) string {
	if !b.Truncated {
		return ""
	}
	end := "newest"
	if b.NewestFirst {
		end = "oldest"
	}
	if limit <= 0 {
		return fmt.Sprintf("stopped at the page cap; more exist, so the %s threads are not here", end)
	}
	return fmt.Sprintf("first %d read; more exist, so the %s threads are not here", limit, end)
}

// CommentPager is Comments with where its walk stopped (D3).
//
// Comments returns threads and nothing else, so a pull request busier than the
// limit read as a complete one: `--unresolved` could answer 0 threads with the
// open ones past the window, and nothing said so. This is the answer beside
// the threads rather than a fact about "the last call" as ListTruncation is,
// because antler tui reads several pull requests' threads at once through one
// adapter, where the last call is whichever finished last.
//
// Optional, and asked for by type assertion, for ListTruncation's reason: an
// adapter that cannot say stays silent rather than claiming the list complete.
// Every shipped code adapter implements it.
type CommentPager interface {
	// PagedComments is Code.Comments, walking the server's pages until limit
	// of what it lists -- activities, discussions or comments, whichever the
	// host pages -- have been read, or the list ends; limit <= 0 is every page.
	PagedComments(ctx context.Context, repo RepoRef, id string, limit int) ([]Comment, Bound, error)
}

type Code interface {
	// PR fetches one pull request. withMergeCheck asks the server whether it
	// can merge, which is a second call on Bitbucket and is what
	// --no-merge-check turns off.
	PR(ctx context.Context, repo RepoRef, id string, withMergeCheck bool) (*PullRequest, *MergeCheck, error)
	// PRs lists pull requests, newest first.
	PRs(ctx context.Context, repo RepoRef, f PRFilter) ([]PullRequest, error)
	// Branches lists branches, filtered and ordered by q.
	Branches(ctx context.Context, repo RepoRef, q BranchQuery) ([]Branch, error)
	// Repos lists the repositories under a project or namespace.
	Repos(ctx context.Context, project string, limit int) ([]Repo, error)
	// Reviewers lists the accounts that can review in this repository, plus
	// the resolved state of every login in extraLogins -- a caller-supplied
	// name a forge-side listing would not otherwise cover (the Python implementation's own
	// cmd_reviewers resolves every configured "reviewers" tag individually,
	// group member or not; that config is CLI-local, so the names have to
	// arrive as an argument rather than the adapter discovering them
	// itself). An adapter resolves each the same way it resolves its own
	// candidates -- a login the directory will not confirm is reported,
	// never dropped or errored -- so a caller never needs a second,
	// per-login call of its own to get an accurate state for a name outside
	// whatever the forge already tracks.
	Reviewers(ctx context.Context, repo RepoRef, extraLogins []string) ([]User, error)
	// Diff fetches a pull request's diff. file narrows it to one path when
	// non-empty; contextLines is how many surrounding lines to ask for
	// around each change; maxBytes caps the body and sets Diff.Truncated.
	//
	// contextLines is CLI policy, not host policy: the Python implementation's cmd_pr_diff
	// derives it from two flags the adapter has no business seeing (--full,
	// --context), so the caller computes the number and hands it down the
	// same way it already hands down maxBytes, rather than the adapter
	// guessing at it from file alone. A GitLab merge request's diff has no
	// equivalent knob, so gitlab.Adapter accepts and ignores this the same
	// way it already ignores BranchQuery.Base/OrderBy.
	Diff(ctx context.Context, repo RepoRef, id string, file string, contextLines int, maxBytes int64) (*Diff, error)
	// Me is the account this source's credential belongs to.
	//
	// It is a read rather than a write-side detail because a command needs it
	// before it writes: pr approve refuses self-approval, and the refusal has
	// to know who "self" is. Having the adapter answer it too is what keeps
	// Review from taking a login it would have to trust.
	Me(ctx context.Context) (User, error)
	// Comments lists a pull request's comment threads, replies nested.
	//
	// limit is CLI policy, the same way Diff's contextLines is: the Python implementation's
	// own --limit flag ("activities to scan") is the literal query parameter
	// sent to Bitbucket's activities endpoint, so a caller's limit has to
	// reach the request itself. Hardcoding a page size here and filtering
	// client-side after would silently ignore any --limit but the adapter's
	// own default -- the same trap contextLines fell into on Diff before it
	// was fixed to take the number as a parameter (see Diff's own doc
	// comment). It bounds a walk over the server's pages, not one page: one
	// page was a server's own page size, which cut a busy pull request's
	// threads with nothing to say so (D3). limit <= 0 reads every page, up to
	// the adapter's page cap. CommentPager says where a walk stopped.
	Comments(ctx context.Context, repo RepoRef, id string, limit int) ([]Comment, error)
	// Comment fetches one comment by id.
	//
	// Not something Comments can answer: that returns threads, and a reply
	// nested three deep is reachable only by walking them. `comment resolve`
	// needs the node itself -- its author, its text and whether it is already
	// in the state being asked for -- BEFORE the confirmation prompt, so a
	// refusal comes before the user is asked rather than after.
	//
	// Resolved here is the comment's OWN state, not its thread's. Comments
	// reports a node in a resolved thread as resolved, which is right for a
	// listing and wrong for this: `comment unresolve` on such a node has
	// something to do, and refusing it as "already OPEN" would be a refusal
	// to do the one thing it was asked.
	Comment(ctx context.Context, repo RepoRef, prID string, commentID int64) (*Comment, error)
	// Capabilities is what this forge can express, declared rather than
	// discovered.
	//
	// It is on the READ interface, matching tracker.Issues and wiki.Wiki,
	// because the first thing that has to consult it is a read: the tui
	// section loader answers "may this section ask?" before the program
	// starts, and it holds a Code. Leaving it on CodeWriter would make a read
	// type-assert its way into the write interface -- or, in internal/cli,
	// build a Sender and a gate, which is a write ceremony performed to
	// answer a read question.
	Capabilities() Capabilities
}

// Activity is one event on a pull request: a comment, a verdict, a rescope.
//
// It exists because a pull request's own Updated cannot answer "when did
// anything last happen here". Bitbucket does not bump updatedDate for a
// comment or for a reviewer changing their verdict (#91, measured), so a row
// discussed all afternoon reads as untouched since morning -- and notif's
// whole report is an arithmetic over that stamp.
type Activity struct {
	When  time.Time `json:"when"`
	Actor User      `json:"actor"`
	// Kind is normalised: comment, approved, needs-work, unapproved, opened,
	// updated, rescoped, merged, declined, reopened, or other. An action a
	// table has not met normalises to "other" rather than being dropped --
	// the stamp is the point, and a thing that happened under a name nobody
	// has mapped still happened.
	Kind string `json:"kind"`
	// Comment is set when Kind is "comment", and is the thread's top-level
	// comment with its replies nested, exactly as Code.Comments returns it.
	// On an event ActivityFeed derived from a thread (CommentAction replied,
	// edited or resolved) it is the node that event is about instead, and so
	// it is on GitLab's Activities' replied and resolved events. It is nil on
	// a GitLab comment event whose thread was not read -- a note only the
	// newest-first notes page reached -- which still carries its stamp and
	// author, the part a clock reads.
	Comment *Comment `json:"comment,omitempty"`
	// CommentAction says what happened to the comment: added, replied,
	// edited, resolved, or the server's own word lower-cased. Absent on a
	// non-comment event, and on a comment event the server named no action
	// for.
	//
	// Activities reports only what the server sends, which on Bitbucket Data
	// Center was "added" on every one of 133 comment activities measured
	// (2026-10-09): a reply or an edit is NOT an activity of its own there,
	// only a change inside the thread's existing one. ActivityFeed is what
	// derives the other three, from the threads.
	// GitLab keeps no feed, so its Activities is built from the notes, and
	// each reply and resolution there is stamped and reported as its own.
	CommentAction string `json:"commentAction,omitempty"`
	// Push is set on a rescope: what the source branch moved from and to,
	// and the commits that move added and removed.
	Push *Push `json:"push,omitempty"`
}

// Push is a rescope's own facts. From and To are the source branch's head
// before and after, as full hashes; Added and Removed are the commits' short
// ids in the server's order. Removed is non-empty only for a push that
// rewrote history.
type Push struct {
	From    string   `json:"from"`
	To      string   `json:"to"`
	Added   []string `json:"added"`
	Removed []string `json:"removed"`
}

// ActivityReader is the optional half of Code: a forge that keeps an activity
// stream can say when anything last happened on a pull request.
//
// Optional, and asked for by type assertion, for the reason ListTruncation is:
// it is a capability some hosts have and others do not, and an interface method
// every adapter had to implement would make the ones without a stream answer
// with something invented. A forge without one leaves notif measuring from the
// pull request's own Updated, which is what it always did.
type ActivityReader interface {
	// Activities lists a pull request's events, in whatever order the server
	// returns them. limit is the caller's, sent to the server as-is, for the
	// reason Code.Comments' is.
	Activities(ctx context.Context, repo RepoRef, id string, limit int) ([]Activity, error)
}

// ActivityFeed answers "what happened on this pull request after a moment",
// which is what `antler pr activity` asks. It is optional for ActivityReader's
// reason, and separate from it because the two answer different questions
// at different cost.
//
// Feed returns every event stamped strictly after since (the zero time for
// all of them), oldest first. It reads the WHOLE stream every time, rather
// than paging back only until it meets the cursor, because a reply lands
// inside an old thread's activity: on Bitbucket that activity keeps the
// thread's own stamp, so stopping at the cursor would miss every reply to a
// thread older than it. Replies, edits and resolutions are therefore derived
// from the threads and reported as events of their own, which Activities
// does not do -- notif's clock and CommentsOf read the server's events as
// they are.
type ActivityFeed interface {
	Feed(ctx context.Context, repo RepoRef, id string, since time.Time) ([]Activity, error)
}

// CommitLister lists the commits a pull request would merge.
//
// Optional, and asked for by type assertion, for ActivityReader's reason.
// Every forge shipped today has one, but a pull request's commits are not
// part of what Code promises, and a host added later without them should
// refuse by name rather than answer with an empty list.
//
// Commits are oldest first, the order they were made in, whatever the
// server's own order: Bitbucket and GitLab answer newest first and GitHub
// oldest first (all three measured 2026-10-12), so an adapter reverses where
// it has to. It reads ONE page, the host's largest, for Comments' reason --
// how much of a budget to spend is not an adapter's decision -- and more
// reports whether the server said there was a page after it. Which commits a
// truncated answer holds is the server's choice and differs by host: the
// newest on Bitbucket and GitLab, the oldest on GitHub.
type CommitLister interface {
	Commits(ctx context.Context, repo RepoRef, id string) (commits []Commit, more bool, err error)
}

// DefaultBranchReader reports the branch a repository names as its default,
// which is what `pr create` targets when no --to is given.
//
// Optional, and asked for by type assertion, for ActivityReader's reason: a
// host that cannot say is refused by name at the caller rather than made to
// invent an answer. Every shipped code adapter implements it today.
type DefaultBranchReader interface {
	DefaultBranch(ctx context.Context, repo RepoRef) (string, error)
}

// BranchFinder answers whether one branch, named exactly, is on the server.
//
// `pr create` used to answer that with Branches and a substring Match capped
// at 100, which a short name loses in a repository where a hundred longer
// names contain it -- and on GitHub, whose listing has no server-side filter,
// to any branch outside the first page (#252). Optional for
// DefaultBranchReader's reason; every shipped code adapter implements it,
// each the cheapest exact way its host offers.
type BranchFinder interface {
	HasBranch(ctx context.Context, repo RepoRef, name string) (bool, error)
}

// ReviewerGroup is a named set of reviewers a repository defines -- a
// Bitbucket reviewer group. Members are logins, in the server's order.
type ReviewerGroup struct {
	Name    string
	Members []string
}

// ReviewerGroupReader lists a repository's reviewer groups.
//
// Bitbucket's concept, and not in the shared set for the reason voting is not
// on tracker.IssueWriter: GitLab and GitHub have nothing it maps onto, so a
// caller asks by type assertion and refuses `--reviewer-group` by name where
// it is absent (#89). A listing the caller may not read answers empty rather
// than an error, as it always has.
type ReviewerGroupReader interface {
	ReviewerGroups(ctx context.Context, repo RepoRef) ([]ReviewerGroup, error)
}

// DefaultReviewersReader reports the reviewers the server itself would add to
// a pull request from source to target (both full refs). Bitbucket's concept;
// on a host without it `pr create` simply has no default reviewers to add,
// which is not a refusal -- the flag that turns them off still means the same
// thing there.
type DefaultReviewersReader interface {
	DefaultReviewers(ctx context.Context, repo RepoRef, source, target string) ([]string, error)
}

// CommentsOf is the COMMENTED subset of an activity stream: one Comment per
// top-level thread, replies nested under their parent.
//
// It is here rather than in an adapter because it is the definition of the
// relationship between the two types, and because it is what keeps one fetch
// answering both questions -- a caller that needs the baseline and the threads
// asks for activities once and derives the comments, instead of issuing the
// same request twice.
//
// A "replied" or "resolved" event is skipped: its Comment is one node of a
// thread the thread's own event already carries (GitLab's Activities reports
// both, as ActivityFeed does), and counting it would make a reply a thread
// of its own. Bitbucket's Activities was not seen to send either (every one
// of 133 comment activities measured was "added"); had it, the thread would
// have been counted twice, so skipping is never the worse answer there.
//
// Empty rather than nil for a stream with no comment activity, the same
// contract Code.Comments carries: an agent's `.[]` errors on null.
func CommentsOf(acts []Activity) []Comment {
	out := []Comment{}
	for _, a := range acts {
		if a.Kind != "comment" || a.Comment == nil {
			continue
		}
		if a.CommentAction == "replied" || a.CommentAction == "resolved" {
			continue
		}
		out = append(out, *a.Comment)
	}
	return out
}

// PRFilter is what PRs narrows on.
//
// State is the user-facing name ("open", "draft", "merged", "all"...), not a
// server's. Each adapter maps it, because the vocabularies differ and because
// a Bitbucket draft is an OPEN pull request carrying a flag rather than a
// state of its own -- which is why Limit is documented as applying BEFORE any
// client-side draft filtering.
type PRFilter struct {
	State string
	// AuthorMine narrows to pull requests THIS CREDENTIAL opened.
	//
	// A bool rather than a login a caller resolved first, for the reason
	// ReviewerMine below is one: "whoever this credential is" is the
	// adapter's question. An adapter that can express it answers it from its
	// own Me() and its own author mapping; one that cannot refuses it BY
	// NAME, before any request, with an AuthorFilterUnsupportedError. What it
	// must never do is ignore it -- a listing titled "Mine" that returns
	// every open pull request is the wrong answer with no error this
	// repository treats as worst.
	//
	// There is deliberately no author LOGIN beside it. There was -- `Author
	// string` -- and it was the defect #131 fixed: --mine had to resolve a
	// login before any adapter was chosen, through a Bitbucket response
	// header, so it could not run on any other host. Once --mine and the tui
	// both set this instead, nothing set the login, and its GitLab and GitHub
	// mappings had never been reached by any command. A login field comes
	// back when a command needs one and each adapter's parameter for it has
	// been measured; TestPRFilterNamesNoAuthorLogin is there so that is a
	// decision rather than an accident.
	AuthorMine bool
	// Reviewer narrows to pull requests this login is a REVIEWER on. A login,
	// not a role enum, because --reviewer <login> names somebody else and a
	// login needs no new vocabulary.
	Reviewer string
	// ReviewerMine narrows to pull requests THIS CREDENTIAL is a reviewer on.
	//
	// A separate field rather than a login the caller resolved first, and
	// this is the whole of the amendment to D6. tracker.Query.Mine's own
	// comment states the rule: "whoever this credential is" is NOT the same
	// question, and both trackers have it as a first-class filter of their
	// own -- currentUser() in JQL, an assignee_username the adapter fills
	// from its own Me(). An adapter answers it the way its server does. A
	// caller that resolved a login and set Reviewer instead would need a
	// per-host way to learn its own login, which is exactly the trap the
	// author login this struct used to carry fell into (#131).
	//
	// Both set is a contradiction -- two different people -- and an adapter
	// refuses it rather than picking one.
	ReviewerMine bool
	// Limit is how many to FETCH. An adapter that filters drafts client-side
	// filters what it fetched, so asking for ten drafts fetches ten open pull
	// requests and keeps the drafts among them.
	Limit int
}

// WantsReviewer reports whether either reviewer filter was asked for.
//
// One predicate rather than the condition written out in three adapters,
// because the thing that must never drift is which fields count: an adapter
// that checked only Reviewer would let ReviewerMine through to a server that
// cannot express it, and the failure would be a listing returning everything
// under a title claiming it was filtered.
func (f PRFilter) WantsReviewer() bool { return f.Reviewer != "" || f.ReviewerMine }

// Sender performs one mutating request on behalf of an adapter.
//
// It exists so an adapter can own its requests -- rail 11 is three of them --
// without owning the gate that decides whether they may be sent. The CLI's
// implementation is internal/write.Call, which is what prints the --dry-run
// line, what refuses to run under the fixture seams, and what keeps "can this
// tool write without the user confirming" answerable at one call site.
//
// The adapter is handed something that sends. What that something does about
// confirmation is not its business, and the alternative -- importing
// internal/write here -- would drag a Gate carrying Stdout, Stdin and
// StdinIsTTY into a package whose whole point is not knowing what a CLI is.
// That is also why the approval write.Confirm mints (#88) never appears in
// this signature: the CLI's gating sender carries it, so consent travels with
// the thing that sends rather than through a parameter every adapter method
// would have to pass along and could forget.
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

// MergeMethodChooser is the optional half of Merge: a host that lets the caller
// say HOW a pull request lands. Asked for by type assertion and refused by name
// where absent, never approximated -- a Bitbucket Data Center merge strategy is
// a repository setting the pull request does not carry, and GitLab's rebase is
// a different endpoint that does not merge, so `--method` there would be a
// promise nothing keeps.
//
// Two methods, because the choice is read before the confirmation (it may need
// the repository's settings, and the person is shown the outcome) and not
// repeated: MergeWith sends exactly what ChooseMergeMethod returned.
type MergeMethodChooser interface {
	// ChooseMergeMethod settles the method. want is "" (no preference) or one
	// of merge, squash, rebase; anything else, or a method the host's own
	// settings rule out, is an error naming it. chosen is "" when the host's
	// own configuration decides and nothing should be sent; defaulted is true
	// when want was empty.
	ChooseMergeMethod(ctx context.Context, repo RepoRef, want string) (chosen string, defaulted bool, err error)
	// MergeWith is Merge using chosen as ChooseMergeMethod returned it.
	MergeWith(ctx context.Context, repo RepoRef, id string, message string, method string) error
}

// CodeWriter is everything a command can CHANGE on a code host.
//
// Every method takes an INTENT, never a request the caller assembled. That is
// what keeps two rails owned by the adapter instead of leaking into the
// command layer once per forge:
//
//   - Bitbucket reads an omitted `reviewers` array on PUT /pull-requests/{id}
//     as "clear the list". The adapter reads the version, re-sends the
//     reviewers and issues the PUT. Bitbucket's `version` is optimistic
//     locking with no GitLab equivalent, so it appears in no type here.
//   - An inline comment anchored to a wrong line/side pairing is not
//     rejected; it is accepted and silently orphaned. Each adapter derives and
//     validates its own anchor against its own diff.
//
// P1 declared this and implemented it for nobody (its Ruling 1): asserting an
// interface whose every method panics advertises a capability that does not
// exist. P2a implements it for Bitbucket, which is the first thing to prove
// `(*Env).codeWriter`'s assertion admits anyone at all; P2b is "make the GitLab
// adapter satisfy it".
//
// Every write command has a method here, including the four P1's draft of this
// interface left out (needs-work, reopen, watch, unwatch). That is not
// completeness for its own sake: `(*Env).codeWriter`'s refusal says a source
// "can be read but cannot write yet", and a command with no method on this
// interface would have to keep its own pre-forge path and would go on writing
// to a forge the gate had just declared unable to. An interface that covers
// most of the writes makes the gate lie about the rest.
type CodeWriter interface {
	Code
	// Review sets the caller's own review status. The three verbs are one
	// method because they are one Bitbucket request differing by a status
	// string, and because a forge that models them differently should
	// translate once rather than three times. status is normalised:
	// approved, needs-work or unapproved, matching Reviewer.Status.
	Review(ctx context.Context, repo RepoRef, id string, status string) (*Reviewer, error)
	Merge(ctx context.Context, repo RepoRef, id string, message string) error
	// SetState declines or reopens. want is the normalised state asked for:
	// declined or open.
	SetState(ctx context.Context, repo RepoRef, id string, want string) (string, error)
	// Watch starts or stops the caller watching a pull request.
	Watch(ctx context.Context, repo RepoRef, id string, on bool) error
	CreatePR(ctx context.Context, repo RepoRef, in CreateIntent) (*PullRequest, error)
	EditPR(ctx context.Context, repo RepoRef, id string, in EditIntent) (*PullRequest, error)
	// PrepareAnchor validates an anchor against the pull request's real diff
	// and builds it. Separate from CommentPR, and called before the
	// confirmation prompt, because a refusal has to come BEFORE the user is
	// asked to confirm -- asking and then refusing is both worse and a
	// different output order than the Python implementation's, which dev/parity.py grades.
	PrepareAnchor(ctx context.Context, repo RepoRef, id string, want AnchorRequest) (*PreparedAnchor, error)
	CommentPR(ctx context.Context, repo RepoRef, id string, in CommentIntent) (*Comment, error)
	// ResolveComment marks one comment resolved or open, and returns what it
	// became -- the server's echo rather than what was asked for, the same
	// way Review does.
	ResolveComment(ctx context.Context, repo RepoRef, prID string, commentID int64, resolved bool) (*Comment, error)
}

// WriteNoter is a CodeWriter with something to tell the person about how it
// carried out a write: a fallback it took, which is neither the write's
// answer nor an error.
//
// Optional, and asked for by type assertion, for ActivityReader's reason. A
// note is handed to the caller rather than printed, because an adapter in
// pkg/ has no terminal of its own -- the command line prints it on stderr,
// and under the TUI there is no stderr it may write to.
type WriteNoter interface {
	// TakeWriteNotes returns what was noted since it was last called, and
	// forgets it, so a writer that lives across several writes does not
	// repeat one write's note under the next.
	TakeWriteNotes() []string
}

// Words is how a code host names itself, and the one act this package names
// in a word of its own that the hosts do not share.
type Words struct {
	// Product is the host as a person reading a terminal names it --
	// "GitHub", not a contract id -- in ReviewerFilterUnsupportedError.Host's
	// vocabulary.
	Product string
	// Decline is the host's own verb for SetState's "declined": "close" where
	// a pull request that is not merged is closed, "decline" where it is
	// declined. The state stays "declined" in this package's model; this is
	// only what a key or a button is called.
	Decline string
	// PR is the host's short word for one pull request, as a row names it
	// ("PR #5"): "MR" on GitLab, whose own word is merge request.
	PR string
}

// Vocabulary is a code host that says what it calls itself and its acts.
//
// Optional, and asked for by type assertion, for ActivityReader's reason: a
// caller holding a host without it keeps this package's own words, which is
// what every caller did before. It exists because the alternative is a caller
// comparing a source's kind to a list of names it keeps -- a second answer to
// "which host is this" that the next adapter would not be in.
type Vocabulary interface {
	Words() Words
}

// Feature names a capability a code host may or may not have.
//
// The same spelling tracker.Feature* and wiki.Feature* use, so the three
// abstractions' capability sets read alike at a call site. They are declared
// rather than discovered because the caller that needs them -- the tui section
// loader -- must answer BEFORE the program starts, and a probe would spend a
// request per section against a shared server to learn something every adapter
// already knows locally.
const (
	// FeatureReviewerByLogin: PRs honours PRFilter.Reviewer, a named
	// reviewer's login.
	FeatureReviewerByLogin = "reviewer-by-login"
	// FeatureReviewerMine: PRs honours PRFilter.ReviewerMine, "pull requests
	// THIS CREDENTIAL is a reviewer on".
	//
	// A second constant beside the first, not a detail of it, and the
	// precedent is tracker.FeatureAssigneeByLogin: a host can identify an
	// account by an opaque id and not by a login, in which case "me" is
	// expressible and a named login is not. gitlabv4's own refusal comment
	// records exactly that possibility for this filter. One capability
	// covering both would be a false refusal on one host or a false promise
	// on another, and the caller most likely to be misled is a section
	// titled "waiting on my review".
	FeatureReviewerMine = "reviewer-mine"
	// FeatureAuthorMine: PRs honours PRFilter.AuthorMine, "pull requests THIS
	// CREDENTIAL opened".
	//
	// Declared by an adapter that sends a measured filter for it -- today
	// Bitbucket's author pair and GitLab's author_username (#150). An adapter that
	// cannot declares nothing and refuses with an AuthorFilterUnsupportedError;
	// the two must agree, which TestEveryCodeAdapterDecidesAboutAuthorMine
	// checks.
	FeatureAuthorMine = "author-mine"
	// FeatureDraftEdit: EditPR honours EditIntent.Draft, so a pull request
	// already open can be marked ready for review (or turned back into a
	// draft). Not a listing's question but an edit's, declared here for the
	// verdicts' reason: a caller about to offer the act must not learn it is
	// missing by asking for it. GitHub changes a draft only through GraphQL,
	// which its adapter does not speak, and refuses Draft before any request;
	// the two must agree, which TestEveryCodeAdapterDecidesAboutDraftEdit
	// (internal/cli) checks.
	FeatureDraftEdit = "draft-edit"
)

// Capabilities is what one forge can express of the administrative process.
//
// Every code host implements the same acts -- propose a change, nominate
// reviewers, gate readiness, record a verdict, discuss, decide, follow. What
// varies is not the process but each server's expression of it, and some
// servers cannot express parts of it at all: GitLab records only approve and
// unapprove, where Bitbucket also records needs-work.
//
// This type is how an adapter says so BEFORE the CLI runs any ceremony. Without
// it the only way to learn that a forge cannot do something is to ask it to,
// which means `antler pr needs-work` against a GitLab source drew a confirmation
// prompt, waited for the user to type yes, and only then refused -- for a
// reason the adapter knew before the prompt existed.
//
// It carries two fields because two pieces of variance have been measured, and
// they are separate axes rather than one list: a verdict is an act a reviewer
// performs, a feature is a question a listing may ask (or, for
// FeatureDraftEdit, a change an edit may make). Others belong here as
// they are established, not before: a speculative capability nobody consults
// is a second place for the truth to live.
type Capabilities struct {
	// Verdicts a reviewer can record, in Reviewer.Status' normalised
	// vocabulary. A forge that cannot express one omits it rather than
	// mapping it onto a neighbour -- a reviewer who meant to block a merge
	// and was recorded as merely not-approving has no way to tell.
	Verdicts []string
	// Features is every Feature* above this forge declares. Two axes on one
	// type rather than two types: "what can this host express" is one
	// question, and splitting it would leave a command asking about a verdict
	// and a filter reaching for two capability objects.
	Features []string
}

// Records reports whether a verdict is one this forge can express.
func (c Capabilities) Records(verdict string) bool {
	for _, v := range c.Verdicts {
		if v == verdict {
			return true
		}
	}
	return false
}

// Can reports whether a feature is one this forge declares.
//
// Spelled exactly as tracker.Capabilities.Can and wiki.Capabilities.Can are,
// because it answers the same question about the third abstraction.
func (c Capabilities) Can(feature string) bool {
	for _, f := range c.Features {
		if f == feature {
			return true
		}
	}
	return false
}

// CreateIntent is a new pull request, described rather than encoded.
type CreateIntent struct {
	Title       string
	Description string
	Source      string
	Target      string
	Reviewers   []string
	Draft       bool
}

// EditIntent is a change to an existing pull request. A nil pointer means
// "leave this alone", which is what keeps an edit from clearing a field it was
// never asked about.
type EditIntent struct {
	Title       *string
	Description *string
	Draft       *bool
	// Reviewers is the WHOLE new list, given only when the edit changes who
	// reviews; nil leaves them alone, and an empty non-nil list is nobody.
	// An unchanged list is not a harmless restatement: GitLab's reviewer_ids
	// replaces the set, and GitHub requests every name on it again.
	Reviewers []string
	// RemoveReviewers is who this edit takes off (#218). A host whose
	// reviewers are one list -- Bitbucket, GitLab -- reads Reviewers, which
	// the caller has already filtered, and ignores this; a host that adds and
	// removes through separate requests -- GitHub -- needs the removal said
	// outright, because an absence from Reviewers is not a request there.
	RemoveReviewers []string
}

// CommentIntent is a comment, with an optional anchor.
type CommentIntent struct {
	Body    string
	ReplyTo int64
	// Anchor is what PrepareAnchor returned, never one a caller built. That
	// is rail 12: the adapter that will send the comment is the only thing
	// that knows what anchor its server accepts, and a wrong one is not
	// rejected -- it is accepted and the comment silently orphaned.
	Anchor   *PreparedAnchor
	Severity string
}

// AnchorRequest is what a user asked to anchor a comment to, in the CLI's own
// terms: a file, a line, and optionally a range ending on another line.
type AnchorRequest struct {
	File     string
	Line     int
	LineType string
	// LineTo and LineToType describe the end of a range. Given reports
	// whether a range was asked for at all, which "LineTo == Line" cannot:
	// a one-line range is a legal thing to ask for and degrades to the
	// single-line anchor.
	LineTo     int
	LineToType string
	Given      bool
}

// PreparedAnchor is an anchor the adapter has validated against the real diff
// and built for its own server.
//
// The payload is unexported on purpose: it is the forge's own shape, it means
// nothing to another forge, and a caller that could read it could build one.
type PreparedAnchor struct {
	// Target is how the confirmation summary names what is being commented
	// on. It comes from here because only the adapter knows whether a range
	// survived as a range or degraded to a single line.
	Target string
	wire   any
}

// NewPreparedAnchor is for an adapter building one; nothing else can.
func NewPreparedAnchor(target string, wire any) *PreparedAnchor {
	return &PreparedAnchor{Target: target, wire: wire}
}

// Wire is the built anchor, for the adapter that made it.
func (p *PreparedAnchor) Wire() any { return p.wire }

// The three ways an anchor can be refused, typed so the CLI can render each
// one's diagnostics -- which lines are anchorable, which files are in the diff
// -- without the adapter writing to a terminal it should know nothing about.

// A path the diff does not mention is model.go's FileNotInDiffError, which
// already carries exactly this -- the file, what the diff did contain, and
// whether that list is itself capped. One type, because the two callers are
// asking the same question of the same payload.

// LineNotAnchorableError is a line that is not of the asked-for kind in the
// diff.
type LineNotAnchorableError struct {
	File       string
	Line       int
	LineType   string
	Anchorable []int
}

func (e *LineNotAnchorableError) Error() string {
	return fmt.Sprintf("line %d of %s is not a %s line in this diff", e.Line, e.File, e.LineType)
}

// RangeNotAnchorableError is a range the diff will not carry, with the reason.
type RangeNotAnchorableError struct {
	File string
	Why  string
}

func (e *RangeNotAnchorableError) Error() string {
	return fmt.Sprintf("cannot anchor that range in %s: %s", e.File, e.Why)
}

// ReviewerFilterUnsupportedError is a reviewer filter arriving at an adapter
// whose server has no way to express it.
//
// Refusing BY NAME rather than dropping the field is the whole point. A filter
// silently ignored answers a different question than the one asked, with no
// error -- and the caller most likely to ask is a dashboard section whose
// entire job is answering "is anything waiting on me". Returning everything
// under that title is worse than returning nothing.
//
// Client-side filtering is not the fallback either: Limit bounds the FETCH, so
// a reviewer filter applied afterwards would under-report with no error, which
// is the same trap Limit's own comment already documents for drafts.
//
// It is returned BEFORE any request is issued, which is what the adapters'
// tests assert rather than merely state. A refusal arriving after a round trip
// has already spent the user's rate-limit budget on a question the server was
// never going to answer -- and on ReviewerMine it would have spent a second
// request learning an identity it then had nothing to do with.
//
// It is the refusal a caller that did NOT ask first gets, and it is now half a
// pair: FeatureReviewerByLogin and FeatureReviewerMine are the declared form,
// on Capabilities, for the caller this comment used to say did not exist yet.
// That caller arrived -- the tui section loader refuses an unexpressible
// section at load, by its own title, rather than at fetch -- and the move of
// Capabilities() from CodeWriter onto Code is what let it ask without
// type-asserting its way into the write interface.
//
// Both spellings stay, because they answer different callers: `antler pr list
// --reviewing` asks by doing, the section loader asks by asking. They must not
// drift, so TestEveryCodeAdapterDecidesAboutTheReviewerFilter
// (internal/cli/reviewer_capability_test.go) fails the build unless every
// adapter's declaration and its PRs behaviour agree.
type ReviewerFilterUnsupportedError struct {
	// Host names the product that refused, in the vocabulary a person reading
	// the terminal uses -- "GitHub", not an internal contract id. A listing
	// spans several remembered repositories and can span sources, so a
	// refusal that does not say which one refused is not actionable.
	Host string
	// Why is the one-sentence reason, so the message says what is missing
	// rather than only that something is.
	Why string
}

func (e *ReviewerFilterUnsupportedError) Error() string {
	return fmt.Sprintf("%s cannot filter pull requests by reviewer: %s", e.Host, e.Why)
}

// ConflictingReviewerFiltersError is Reviewer and ReviewerMine both set.
//
// Separate from the refusal above because it is a different failure: the
// server may well be able to express either one, and what cannot be expressed
// is the caller asking about two different people at once. Picking one would
// answer a question nobody asked.
type ConflictingReviewerFiltersError struct{ Reviewer string }

func (e *ConflictingReviewerFiltersError) Error() string {
	return fmt.Sprintf("cannot filter by reviewer %q and by my own reviews at once: they name two different people", e.Reviewer)
}

// AuthorFilterUnsupportedError is PRFilter.AuthorMine arriving at an adapter
// whose listing cannot express it.
//
// A sibling of ReviewerFilterUnsupportedError rather than that type widened,
// because a caller telling the two apart with errors.As is telling apart two
// different questions -- "who wrote it" and "who is reviewing it" -- and a
// host can answer one and not the other. Everything that type's comment says
// about refusing by name, before any request, and never falling back to a
// client-side filter over a bounded fetch, holds here unchanged.
type AuthorFilterUnsupportedError struct {
	// Host names the product that refused, as a person reading the terminal
	// would name it.
	Host string
	// Why is the one-sentence reason.
	Why string
}

func (e *AuthorFilterUnsupportedError) Error() string {
	return fmt.Sprintf("%s cannot filter pull requests by author: %s", e.Host, e.Why)
}

// ApprovalText is the one-line reviewer summary every listing prints.
//
// It lives here because Reviewer.Status' vocabulary does: "approved" and
// "needs-work" are this package's normalisation of two servers that disagree,
// so counting them is this package's question too. It was written out three
// times before it was written down once -- internal/cli had two copies of it
// and internal/tui was about to be the third, which is how a summary line
// starts meaning different things in different views of the same pull request.
func ApprovalText(reviewers []Reviewer) string {
	if len(reviewers) == 0 {
		return "no reviewers"
	}
	approved, needs := 0, 0
	for _, r := range reviewers {
		switch {
		case r.Approved || r.Status == "approved":
			approved++
		case r.Status == "needs-work":
			needs++
		}
	}
	out := fmt.Sprintf("%d/%d approved", approved, len(reviewers))
	if needs > 0 {
		out += fmt.Sprintf(", %d needs-work", needs)
	}
	return out
}

// CommentEdit is what `comment edit` changes. A nil Text leaves the text as it
// is; an empty Severity leaves the severity.
type CommentEdit struct {
	Text     *string
	Severity string // "", "BLOCKER" or "NORMAL"
}

// CommentEditor rewrites a comment already posted (#211). Optional, and asked
// for by type assertion: Bitbucket's PUT is the one this was written against
// and the one its specification documents; a host without it refuses by name
// rather than answering with a second comment.
type CommentEditor interface {
	EditComment(ctx context.Context, repo RepoRef, prID string, commentID int64, in CommentEdit) (*Comment, error)
}
