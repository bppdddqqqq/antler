package forge

import (
	"fmt"
	"time"
)

// The domain types, derived from the keys the Bitbucket renderers actually
// read rather than from either server's schema. Field declaration order is the
// --json key order, because Go marshals a struct in declaration order -- which
// is what makes the contract deterministic without render.OrderedJSON, whose
// job is preserving a *server's* key order.

// PullRequest is one change proposed against a branch.
type PullRequest struct {
	// ID is the number a human uses. On GitLab that is `iid`, never `id`:
	// an MR carries both, `id` is globally unique, and it appears in no URL
	// anyone recognises. Mapping id->id is wrong and wrong silently.
	ID          int64  `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	// State is normalised: open, merged or declined. The servers disagree --
	// Bitbucket says OPEN/MERGED/DECLINED, GitLab says opened/merged/closed.
	State   string    `json:"state"`
	Draft   bool      `json:"draft"`
	Author  User      `json:"author"`
	Source  Ref       `json:"source"`
	Target  Ref       `json:"target"`
	Updated time.Time `json:"updated"`
	// Reviewers carries no `omitempty` -- it is a contract field, always
	// present as an array, never null. Each adapter's decode function
	// initialises it to an empty slice before its append loop for exactly
	// this reason: a decoder that only appends leaves nil for a PR with zero
	// reviewers, and encoding/json marshals a nil slice as null, which is a
	// different contract than [] to anything consuming --json (an agent's
	// `.reviewers[]` errors on null but not on []). See
	// pkg/forge/bitbucket/pr.go's decodePR and
	// pkg/forge/gitlab/pr.go's decodeMR.
	Reviewers []Reviewer `json:"reviewers"`
	URL       string     `json:"url"`
	// Repository is which repository the pull request lives in, as the
	// server itself names it rather than as the caller happened to address
	// it. It carries no `omitempty` -- a struct is never empty to
	// encoding/json anyway, and a contract field that appears on some pull
	// requests and not others is worse than one that is sometimes blank.
	// Only the Bitbucket adapter fills it; the others leave it zero rather
	// than inventing a project key their host has no notion of.
	Repository RepoID `json:"repository"`
	// OpenTasks is how many unfinished tasks the pull request carries, and
	// is a POINTER for the reason Branch.AheadBehind is: a server that did
	// not report the counter and a pull request with none left must not read
	// the same. Bitbucket sends it under `properties`, on a listing and on a
	// single pull request alike.
	OpenTasks *int `json:"openTasks,omitempty"`
	// MergeOutcome is the server's own cached merge verdict -- clean,
	// conflicted or unknown -- which a LISTING carries and MergeCheck does
	// not: MergeCheck costs a second request per pull request, so `pr list`
	// has never had one. This is the only thing that can say "this one is
	// conflicted" across a listing, and "" means the server said nothing.
	MergeOutcome string `json:"mergeOutcome,omitempty"`
}

// RepoID is a repository's own two-part address on a host that has one.
// Bitbucket Data Center is flat and exactly two levels, which is what makes
// this a pair rather than a path -- see bitbucketv1's own base().
type RepoID struct {
	Project string `json:"project"`
	Slug    string `json:"slug"`
}

// User is an account, as much of one as a listing needs.
type User struct {
	// Name is the login, and it is SOURCE-LOCAL. Two servers can each have an
	// "a.developer" and they are not the same person, so it may not be compared or
	// keyed on across sources -- see Source.
	Name        string `json:"name"`
	DisplayName string `json:"displayName"`
	Email       string `json:"email"`
	// Source is the configured source this login belongs to.
	//
	// tracker.User could drop its login entirely, because Cloud has no
	// usernames at all (#45). This type cannot: Bitbucket and GitLab both have
	// real logins and `pr create` sends them. So it carries where the login
	// came from instead, and the rule that follows is that a login is never a
	// map key on its own.
	//
	// omitempty so an adapter that has not been given its source name yet
	// prints what it always printed rather than an empty field.
	Source string `json:"source,omitempty"`
	// Active is false for an account the directory has retired. A removed
	// Bitbucket account keeps its login but loses its mail address, and the
	// server then rejects it as "not a user" with a 409 that kills a whole
	// PR create -- so this is a warning signal, never a refusal.
	Active bool `json:"active"`
}

// Reviewer is a user and their verdict.
type Reviewer struct {
	User     User `json:"user"`
	Approved bool `json:"approved"`
	// Status is normalised: approved, needs-work or unapproved.
	Status string `json:"status"`
	// LastReviewedCommit is the revision this reviewer's verdict was cast
	// against. Without it an "approved" cannot be told from an approval the
	// author has since pushed past, which is the whole question a reader of
	// a stale approval is asking. Empty when the server said nothing.
	LastReviewedCommit string `json:"lastReviewedCommit,omitempty"`
}

// Ref is one end of a pull request.
type Ref struct {
	Display string `json:"display"`
	ID      string `json:"id"`
	Default bool   `json:"default"`
	// Commit is the revision this end is at -- the head sha for a source
	// ref. It is what makes a Reviewer.LastReviewedCommit answerable and
	// what lets a consumer check out exactly what a pull request proposes;
	// neither is recoverable from anything else --json carried.
	//
	// Branch embeds Ref and declares a Commit of its own, which SHADOWS
	// this one in both the selector and the JSON: a branch listing's
	// `commit` key stays the object it has always been. That is the reading
	// wanted -- Branch.Commit carries the author and the date too -- so the
	// shadowing is deliberate rather than tolerated.
	Commit string `json:"commit,omitempty"`
}

// Branch is a ref plus whatever the server can say about it: how far it has
// diverged, its latest commit, and a pull request open from it. All three
// are pointers because their absence has to stay distinguishable from a
// genuine zero value the same way MergeCheck is a pointer on PullRequest --
// Bitbucket omits AheadBehind entirely for the project's own default branch,
// and a real "0 ahead, 0 behind" must not read the same as "not computed".
type Branch struct {
	Ref
	AheadBehind *AheadBehind `json:"aheadBehind,omitempty"`
	Commit      *Commit      `json:"commit,omitempty"`
	OutgoingPR  *BranchPR    `json:"outgoingPR,omitempty"`
}

// AheadBehind is how far a branch has diverged from whatever it was compared
// against -- Bitbucket's own base parameter when one was given, its own
// notion of a default comparison otherwise.
type AheadBehind struct {
	Ahead  int `json:"ahead"`
	Behind int `json:"behind"`
}

// Commit is a branch's latest commit, or one commit of a pull request, as
// much as a listing needs.
type Commit struct {
	ID      string    `json:"id"`
	Display string    `json:"display"`
	Author  User      `json:"author"`
	When    time.Time `json:"when"`
	// Message is the commit's whole message. Only CommitLister fills it: a
	// branch listing's commit is a pointer to a head, and its message was
	// never part of that answer, so omitempty keeps the branch document
	// byte for byte what it was.
	Message string `json:"message,omitempty"`
}

// BranchPR is the pull request open FROM a branch, when the server reports
// one.
type BranchPR struct {
	ID int64 `json:"id"`
	// State is normalised the way PullRequest.State is: open, merged or
	// declined.
	State string `json:"state"`
}

// BranchQuery narrows Branches.
//
// Base and OrderBy are Bitbucket-specific controls with no GitLab
// equivalent -- GitLab's branch list has no sort parameter at all, and no
// notion of computing ahead/behind against an explicit ref -- so the GitLab
// adapter accepts and silently ignores both, the same way an adapter already
// ignores whatever a PRFilter carries that its own vocabulary has no use
// for.
type BranchQuery struct {
	Match string
	Limit int
	// Base is the ref to compute each branch's ahead/behind against. Empty
	// leaves it to the server's own default comparison.
	Base string
	// OrderBy is Bitbucket's own vocabulary: MODIFICATION or ALPHABETICAL.
	OrderBy string
}

// Repo is a repository's identity plus its display name and slug --
// Bitbucket's own listing carries a human name distinct from the URL slug,
// and the text view prints both. Ref is excluded from JSON (RepoRef is
// opaque, with no exported fields and, per rail 3 above, no MarshalJSON of
// its own): a caller that wants the identity string reads Ref.String()
// itself rather than this type trying to marshal it.
type Repo struct {
	Ref  RepoRef `json:"-"`
	Name string  `json:"name"`
	Slug string  `json:"slug"`
}

// Comment is one note, general or anchored to a line.
type Comment struct {
	ID      int64     `json:"id"`
	Text    string    `json:"text"`
	Author  User      `json:"author"`
	Created time.Time `json:"created"`
	// Updated is when the comment's own text last changed. It carries no
	// `omitempty` -- a time.Time is never empty to encoding/json -- and an
	// adapter with nothing to put in it leaves the zero time, which is what
	// the Created field has always done for the same case.
	Updated  time.Time `json:"updated"`
	Resolved bool      `json:"resolved"`
	// Resolver and ResolvedAt are who closed the thread and when. Both are
	// pointers because absence has to stay distinguishable from empty: an
	// open comment has no resolver, and a zero User plus the epoch would
	// read as "resolved by nobody in 1970" rather than as "not resolved".
	Resolver   *User      `json:"resolver,omitempty"`
	ResolvedAt *time.Time `json:"resolvedAt,omitempty"`
	Severity   string     `json:"severity"`
	// Anchor is nil for a comment on the pull request rather than on a line.
	Anchor  *Anchor   `json:"anchor,omitempty"`
	Replies []Comment `json:"replies,omitempty"`
	// ReplyTo is the comment this one answers, on a host that lists a thread
	// flat (GitHub); 0 where Replies already nests it. Not in --json.
	ReplyTo int64 `json:"-"`
}

// Anchor is where an inline comment sits in the diff.
type Anchor struct {
	File string `json:"file"`
	// Line is nil for a comment on the FILE rather than on one of its lines
	// -- Bitbucket sends such a commentAnchor with no `line` key at all, and
	// reading that absence as 0 published a line number that does not exist
	// (#87). An agent replying to `path:0` anchors nowhere, and Bitbucket
	// accepts a wrong anchor silently, so this is the one absence in the
	// model whose collapse produces no error anywhere.
	//
	// It is a POINTER rather than a sentinel because `omitempty` on an int
	// would also drop a genuine line 0, and because a consumer testing
	// `.anchor.line == null` is asking exactly the right question.
	Line *int `json:"line,omitempty"`
	// LineTo is nil when the comment is on a single line rather than a
	// range -- and is nil on everything Bitbucket's activities feed returns,
	// which never echoes a range's start.
	LineTo *int `json:"lineTo,omitempty"`
	// LineType is the anchored line's own kind, normalised the same as
	// Line.Type: added, removed or context. Side cannot stand in for this --
	// an added line and an unchanged context line are both on the
	// destination side, and the text view has always shown the difference
	// (the Python implementation's own pr-comments header prints it literally), so it has
	// to travel with the anchor rather than being reconstructed from Side.
	// `omitempty` for the same reason Line is a pointer: a file-level anchor
	// has no line and therefore no line KIND either, and an empty string is
	// a value where the server gave none.
	LineType string `json:"lineType,omitempty"`
	// Side is normalised: source or destination.
	Side string `json:"side"`
	// Orphaned reports a comment whose anchor no longer matches the diff.
	// It is a contract field: it is the ONLY signal that an inline comment
	// lost its place, and dropping it from --json loses that silently.
	Orphaned bool `json:"orphaned"`
}

// MergeCheck is the server's answer to "can this merge".
//
// Vetoes carries no `omitempty` either, for the same reason Reviewers above
// does not: it must marshal as [] rather than null for a mergeable pull
// request with nothing blocking it. Both adapters initialise it to an empty
// slice before the conditional that appends to it.
type MergeCheck struct {
	CanMerge   bool `json:"canMerge"`
	Conflicted bool `json:"conflicted"`
	// Pending reports that the server has not finished deciding, which is
	// GitHub's `mergeable: null` while it recomputes after the base moves
	// (#250). CanMerge is false beside it, and must not be read as a no: a
	// caller that would refuse on CanMerge says "not yet" instead.
	Pending bool   `json:"pending,omitempty"`
	Vetoes  []Veto `json:"vetoes"`
}

// Veto is one reason a merge is blocked.
type Veto struct {
	Summary string `json:"summary"`
	Detail  string `json:"detail"`
}

// Diff is a file's changes, in the general hunks/segments/lines shape both
// servers can be read into.
type Diff struct {
	Files []FileDiff `json:"files"`
	// Truncated reports that the server or the byte cap cut the diff short.
	// It is a contract field: both agent documents promise that --json sets it
	// and build guidance on top of it, so dropping it breaks a documented
	// behaviour with no error -- the JSON simply stops carrying the key. Search
	// `.truncated` under skills/antler/ (the core and references/pull-requests.md)
	// and in AGENTS.md; the promise has moved twice already, when the skills were
	// tiered and when the tool tier was split into a core and references, which is
	// why this cites no line.
	Truncated bool `json:"truncated"`
	// FilesListed reports that Files was completed from the host's own list
	// of changed paths after the diff came back truncated, so Files names
	// every changed path even though Truncated is still true: the hunks are
	// what is missing, not the files, and each file the diff itself did not
	// carry is marked HunksMissing. Absent means no such list was read --
	// the diff was whole, the host has none, or reading it failed -- and a
	// truncated Files may then be missing paths, as it always could (#206).
	FilesListed bool `json:"filesListed,omitempty"`
	// TotalFiles is the server's own count of the pull request's changed
	// files, set only when Files does not hold them all -- a list GitHub or
	// GitLab still had more of when the paged read stopped -- so a reader
	// can say "N of M" rather than a bare count that reads as the whole.
	// Absent (0) when Files is whole, or when the server gave no count.
	TotalFiles int `json:"totalFiles,omitempty"`
}

// FileDiff is one file's hunks.
type FileDiff struct {
	Path    string `json:"path"`
	SrcPath string `json:"srcPath"`
	Hunks   []Hunk `json:"hunks"`
	// HunksMissing marks a path the host listed as changed but whose hunks
	// the truncated diff did not carry. Its empty Hunks is "not sent", never
	// "no change" -- a binary file's empty Hunks means the latter -- so a
	// reader counting lines has to skip it rather than count it as +0 -0.
	HunksMissing bool `json:"hunksMissing,omitempty"`
}

// Hunk is one contiguous run of changed lines.
type Hunk struct {
	Header string `json:"header"`
	Lines  []Line `json:"lines"`
}

// Line is one diff line.
type Line struct {
	// Type is normalised: added, removed or context.
	Type string `json:"type"`
	Text string `json:"text"`
	// SourceLine and DestLine each carry the plain cursor value for their
	// own side of the diff: the line this one consumes there, or -- for the
	// side it does not consume -- the next line still waiting to be
	// consumed on it. One uniform rule, with no special case for any line
	// type: walking a hunk from its header's two start numbers and
	// advancing a side's cursor only when a line consumes it reproduces
	// every number on the wire.
	//
	// That is not a convention chosen here, it is the server's. Bitbucket
	// sends these numbers and pkg/forge/bitbucket/diff.go echoes them
	// unchanged; every hunk of every recorded payload under
	// tests/fixtures/replay/prdiff*/ follows the rule above with no
	// exception, down to a new file's `@@ -0,0 @@` added lines reporting
	// source 0. pkg/forge/gitlab/diff.go's parseUnifiedDiff must
	// derive the same numbers, because GitLab's unified-diff text carries
	// none of its own.
	//
	// Why it is pinned in writing rather than left to each adapter: P2
	// derives inline-comment anchors from these numbers, and an anchor
	// Bitbucket dislikes is accepted and silently orphaned instead of
	// rejected. A wrong rule here is the one kind of mistake in this tool
	// that produces no error at all, so the two adapters disagreeing by one
	// would surface first as a comment nobody can find.
	SourceLine int `json:"sourceLine"`
	DestLine   int `json:"destLine"`
}

// FileNotInDiffError is what Diff returns when file narrows to a path the
// diff does not contain. It carries what the diff DID contain rather than
// making the caller ask again: by the time Diff knows the requested path is
// missing, the fetch a whole-PR (or whole-MR) diff costs -- one request on
// Bitbucket, every page up to the file on GitHub and GitLab -- has already
// happened, and Bitbucket's own payload budget means that fetch can
// answer differently depending on how much context was requested -- a
// second call made only to re-derive the same list would risk re-deriving a
// DIFFERENT one instead. See internal/cli/bitbucket_diff.go's runPRDiff,
// the only caller. (Bitbucket's adapter does make one more request before
// returning it on a capped diff -- the per-file diff, #205 -- but that asks
// about the one file, never for the list again.)
type FileNotInDiffError struct {
	File      string
	Available []string
	// Truncated is the same signal Diff.Truncated carries: the caller's "the
	// file may still be in there" hint depends on knowing whether the list
	// handed back is itself known-incomplete.
	Truncated bool
}

func (e *FileNotInDiffError) Error() string {
	return fmt.Sprintf("%q is not in this diff", e.File)
}
