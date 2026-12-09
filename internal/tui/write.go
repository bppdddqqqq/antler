package tui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/bppdddqqqq/antler/internal/create"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
)

// writeSpec is one intended write, described rather than encoded.
//
// It is NOT a request. The TUI never builds one: the adapter decides what
// requests a write is made of, which is what keeps rails 11 and 12 -- the
// reviewer re-send and the anchor validation -- owned by the thing that knows
// each server's mistakes. This type only says which adapter method to call and
// with what.
type writeSpec struct {
	// Action is the keymap's name for it: approve, merge, comment, ...
	Action string
	// Verb is what the code host calls Action, where it calls it something
	// else: "close" for a decline on a host whose pull requests close. Only
	// words on screen read it -- the headline, the change, "close done" --
	// so the confirmation says the act the key's own label promised (G-P5);
	// what is sent is still Action's. "" is Action's own word.
	Verb string
	// Title is what the modal calls this write, in the user's terms.
	Title string
	Repo  forge.RepoRef
	ID    string
	// Key is the issue a ticket-level write acts on. It is separate
	// from ID, which is a pull request's: the two systems number different
	// things and folding them into one field would let a screen hand an
	// issue key to a pull-request write without the compiler noticing.
	Key string
	// Body is prose gathered from $EDITOR, for comment and edit.
	Body string
	// Subject is the title half of an edit.
	Subject string
	// ReplyTo is the comment a reply hangs off, 0 for a top-level comment.
	ReplyTo int64
	// Anchor is what to anchor an inline comment to, in the user's own terms.
	// It is turned into a forge.PreparedAnchor by the ADAPTER, never here:
	// which lines are anchorable is a question only the server can answer,
	// and a wrong answer is accepted and silently orphaned rather than
	// refused.
	Anchor *forge.AnchorRequest
	// PRCreate is a pull-request create as asked for. A screen fills it;
	// it is never sent as is.
	PRCreate *create.PRRequest
	// PRPlan is what planning PRCreate decided, attached by planWrite in
	// the preview. The execute half sends PRPlan.Intent and nothing else,
	// so what the modal showed is what is sent.
	PRPlan *create.PRPlan
	// IssueCreate is an issue create as asked for, and IssuePlan what
	// planning it decided -- the issue counterparts of PRCreate and PRPlan,
	// with the same rule: the execute half sends IssuePlan and nothing else.
	IssueCreate *create.IssueRequest
	IssuePlan   *create.IssuePlan
	// Draft is the saved editor buffer a write's text was taken from, and
	// Reedit the request that produced it; both nil for a write with no
	// text. When planning refuses a create in the preview, the modal reopens
	// the editor from these instead of failing (spec D7); when any other
	// write with text fails, the modal offers to (e), and keeps the text as
	// a draft if it is closed instead (G-S1). Either way the text is never
	// lost to a refusal.
	Draft  string
	Reedit *needsTextMsg
	// Confirm is the word the modal requires. "y" for most; the destructive
	// ones spell it out.
	Confirm string
	// Org is whose writer sends this: "" for the acting organisation, else
	// the bound organisation whose row the write was made on. It is stamped
	// where the spec is built, from the screen's own Options, and resolved
	// through forOrg before writerFor or issueWriterFor is called -- so a
	// write on another organisation's row goes to that organisation's host
	// with its target: line, and never through the acting writer (ruling 9).
	// TestEveryWriteSpecNamesItsOrganisation makes a literal without it fail.
	Org string
}

// IssueWriter is the issue writes the TUI makes: assigning a ticket to
// whoever is running it, and creating an issue from a planned create.
//
// It is an interface declared HERE rather than a forge method because no
// tracker has a forge adapter -- pkg/forge models code hosts and nothing
// else, and internal/cli holds the tracker's own writer. What the
// interface buys is the same thing forge.CodeWriter buys: this package states
// an intent and internal/cli decides what requests it is made of, so the gate
// that prints --dry-run and refuses under the replay seam is still the only
// way out.
type IssueWriter interface {
	// Assign sets an issue's assignee. An empty login means the caller
	// itself, which is what `antler issue assign KEY --me` sends.
	Assign(ctx context.Context, issueKey, login string) error
	// Create sends a planned issue create and answers the key of the issue
	// it made, or "" when the reply named none.
	Create(ctx context.Context, p create.IssuePlan) (key string, err error)
}

// needsTypedYes is the writes that take a spelled-out "yes" rather than a
// single keystroke: the ones that cannot be undone from inside the TUI.
func needsTypedYes(action string) bool {
	switch action {
	case "merge", "decline", "create", "create-issue":
		return true
	}
	return false
}

// writerFor builds a writer for one write.
//
// dryRun true points the gate's Stdout at the returned buffer and sends
// nothing, which is how the modal gets antler's OWN dry-run text rather than a
// paraphrase of it. The design calls a paraphrase a second implementation of
// the most safety-critical text in the tool, so the bytes are captured instead
// of being described.
//
// dryRun false is the execute half. Rail 5 says it is reachable from exactly
// one place -- the modal's confirm to running transition -- and
// TestTheExecuteHalfIsReachableFromExactlyOnePlace asserts that by parsing
// this package rather than by review.
// It takes Options by value rather than a *model. A closure that runs off the
// main loop must not hold a *model: bubbletea passes the model by value, so
// the pointer would be to whichever copy built the closure. Options is
// immutable for the life of the program, so a copy of it is the live one.
func writerFor(opts Options, dryRun bool) (forge.CodeWriter, *bytes.Buffer, error) {
	if opts.ReadOnly {
		// Second line of defence. handleAction's own guard is what a
		// keystroke actually hits; this catches a caller that reached here
		// directly, which is the same belt-and-braces the Python TUI's
		// begin_write has.
		return nil, nil, errors.New("read-only: this build will not write")
	}
	if opts.NewWriter == nil {
		return nil, nil, errors.New("no writer wired; this build cannot write")
	}
	return opts.NewWriter(dryRun)
}

// issueWriterFor builds the issue tracker's writer for one write, mirroring
// writerFor.
//
// Both halves of rail 5 apply to it in full: dryRun false is an execute half
// and is reachable from exactly one place, which
// TestTheExecuteHalfIsReachableFromExactlyOnePlace asserts for this function
// by name alongside writerFor. A second writer with a weaker rule would be a
// second way to write, which is how one of them stops being the one with the
// rails.
func issueWriterFor(opts Options, dryRun bool) (IssueWriter, *bytes.Buffer, error) {
	if opts.ReadOnly {
		return nil, nil, errors.New("read-only: this build will not write")
	}
	if opts.NewIssueWriter == nil {
		return nil, nil, errors.New("no issue writer wired; this build cannot write to an issue tracker")
	}
	return opts.NewIssueWriter(dryRun)
}

// isIssueWrite reports whether a spec is an issue write rather than a
// code-host one. One predicate, read by the preview half and the execute half,
// so the two cannot disagree about which writer a spec goes to -- which would
// show one request and send another.
func isIssueWrite(spec writeSpec) bool {
	return spec.Action == "assign" || spec.Action == "create-issue"
}

// preview runs the adapter with the gate in dry-run and returns what
// write.Call printed.
//
// One property follows from forge.Sender and should not be read later as a
// bug: where an adapter method makes several requests -- EditPR reads the
// version before it PUTs -- the first Send under dry-run reports sent=false
// and the adapter stops, so the preview shows the first request only. `antler pr
// edit --dry-run` from the command line behaves identically, and matching it
// is the point.
func preview(opts Options, spec writeSpec) (string, error) {
	if isIssueWrite(spec) {
		w, buf, err := issueWriterFor(opts, true)
		if err != nil {
			return "", err
		}
		if _, err := applyIssueWrite(context.Background(), w, spec); err != nil {
			return "", err
		}
		return buf.String(), nil
	}
	w, buf, err := writerFor(opts, true)
	if err != nil {
		return "", err
	}
	if _, err := applyWrite(context.Background(), w, spec); err != nil {
		return "", withNotes(err, takeNotes(w))
	}
	// A fallback the adapter took is said above the request, as `antler`
	// prints it under --dry-run: the person reads it before they confirm.
	var said strings.Builder
	for _, n := range takeNotes(w) {
		said.WriteString("  warning: " + n + "\n")
	}
	return said.String() + buf.String(), nil
}

// takeNotes is what the writer noted about how it carried a write out --
// Bitbucket addressing a review by the login when it found no user slug --
// through forge.WriteNoter, the seam `antler` prints them from on stderr.
// Under the alt screen there is no stderr, so the TUI says them itself:
// above a preview, under an outcome, inside an error. Nothing here looks the
// slug up a second time; the adapter's own words are carried.
func takeNotes(w forge.CodeWriter) []string {
	if n, ok := w.(forge.WriteNoter); ok {
		return n.TakeWriteNotes()
	}
	return nil
}

// withNotes is err with the writer's notes after it, since a fallback is
// what explains a refusal that follows it. Wrapped, so errors.Is and the
// throttling and host-wide checks still read the error underneath.
func withNotes(err error, notes []string) error {
	if err == nil || len(notes) == 0 {
		return err
	}
	var b strings.Builder
	for _, n := range notes {
		b.WriteString("\nwarning: " + n)
	}
	return fmt.Errorf("%w\n%s", err, b.String())
}

// planWrite attaches what a write needs decided before it can be previewed,
// and returns the text to show above the dry-run.
//
// Only a create has anything to decide, and it is decided ONCE, here: the
// plan rides on the spec into the modal and from there to the execute half,
// so the request shown and the request sent come from one answer. Planning
// again at execute could pick up a changed default branch or default
// reviewers the user never saw.
func planWrite(ctx context.Context, opts Options, spec writeSpec) (writeSpec, string, error) {
	switch spec.Action {
	case "create":
		if spec.PRCreate == nil {
			return spec, "", errors.New("nothing to create: the screen gave no branch")
		}
		if opts.PlanPRCreate == nil {
			return spec, "", errors.New("this build cannot plan a pull request create")
		}
		p, err := opts.PlanPRCreate(ctx, *spec.PRCreate)
		if err != nil {
			return spec, "", err
		}
		spec.PRPlan = &p
		return spec, p.Warning + p.Summary + "\n", nil
	case "create-issue":
		if spec.IssueCreate == nil {
			return spec, "", errors.New("nothing to create: no issue was described")
		}
		if opts.PlanIssueCreate == nil {
			return spec, "", errors.New("this build cannot plan an issue create")
		}
		p, err := opts.PlanIssueCreate(ctx, *spec.IssueCreate)
		if err != nil {
			return spec, "", err
		}
		spec.IssuePlan = &p
		return spec, p.Summary + "\n", nil
	}
	return spec, "", nil
}

// applyIssueWrite is the one place an issue writeSpec becomes a call, the
// same way applyWrite is for a code host: the preview and the execution go
// through it, so the request a user approved is by construction the request
// that gets sent. It answers the key an issue create made, and "" for every
// other write.
func applyIssueWrite(ctx context.Context, w IssueWriter, spec writeSpec) (string, error) {
	switch spec.Action {
	case "assign":
		if spec.Key == "" {
			return "", errors.New("no issue to assign")
		}
		// An empty login means "me". The TUI never names a user: who the
		// credential belongs to is a question the caller answers, and
		// guessing would assign somebody else's ticket to them.
		return "", w.Assign(ctx, spec.Key, "")
	case "create-issue":
		// Refused rather than defaulted, as a pull-request create is: a
		// create with no plan skipped everything antler issue create decides.
		if spec.IssuePlan == nil {
			return "", errors.New("an issue create has to be planned before it is sent")
		}
		return w.Create(ctx, *spec.IssuePlan)
	}
	return "", fmt.Errorf("no such issue write: %q", spec.Action)
}

// applyWrite is the one place a writeSpec becomes an adapter call.
//
// Both the preview and the execution go through it, so the request a user
// approved is by construction the request that gets sent -- there is no second
// translation for the two halves to disagree about.
func applyWrite(ctx context.Context, w forge.CodeWriter, spec writeSpec) (any, error) {
	switch spec.Action {
	case "approve":
		return w.Review(ctx, spec.Repo, spec.ID, "approved")
	case "needs-work":
		return w.Review(ctx, spec.Repo, spec.ID, "needs-work")
	case "unapprove":
		return w.Review(ctx, spec.Repo, spec.ID, "unapproved")
	case "merge":
		return nil, w.Merge(ctx, spec.Repo, spec.ID, spec.Body)
	case "decline":
		return w.SetState(ctx, spec.Repo, spec.ID, "declined")
	case "publish":
		draft := false
		return w.EditPR(ctx, spec.Repo, spec.ID, forge.EditIntent{Draft: &draft})
	case "edit":
		in := forge.EditIntent{}
		if spec.Subject != "" {
			in.Title = &spec.Subject
		}
		if spec.Body != "" {
			in.Description = &spec.Body
		}
		// Reviewers is left nil, which means "leave alone". That distinction
		// is rail 11 on Bitbucket, where an omitted reviewers array on the
		// PUT reads as "clear the list" and the adapter carries the current
		// one forward -- and it is the opposite instruction on GitLab, whose
		// PUT is a patch and where sending [] would clear them. Both are the
		// adapter's to get right; nil is how this says it has no opinion.
		return w.EditPR(ctx, spec.Repo, spec.ID, in)
	case "comment":
		in := forge.CommentIntent{Body: spec.Body, ReplyTo: spec.ReplyTo}
		if spec.Anchor != nil {
			// A SEPARATE call, made before the comment. A refusal has to come
			// before the user is asked to confirm, and the adapter is the only
			// thing that knows which lines its server will accept.
			anchor, err := w.PrepareAnchor(ctx, spec.Repo, spec.ID, *spec.Anchor)
			if err != nil {
				return nil, err
			}
			in.Anchor = anchor
		}
		return w.CommentPR(ctx, spec.Repo, spec.ID, in)
	case "create":
		// Refused rather than defaulted: a create with no plan is one that
		// skipped the default target and reviewers, which is the defect
		// planWrite exists to close.
		if spec.PRPlan == nil {
			return nil, errors.New("a create has to be planned before it is sent")
		}
		return w.CreatePR(ctx, spec.Repo, spec.PRPlan.Intent)
	}
	return nil, fmt.Errorf("no such write: %q", spec.Action)
}

// invalidate forgets what a successful write made stale, so the change shows
// without the user pressing r.
//
// Deliberately narrow. Anything not listed stays: an over-broad sweep costs a
// refetch of everything on screen, which reads as the TUI having lost its
// place.
func (m *model) invalidate(spec writeSpec) {
	// Whose cache a write made stale. Every key and prefix below names it,
	// so a write on one organisation's row never drops another's lists.
	org := spec.Org
	repo := spec.Repo.String()
	switch spec.Action {
	case "approve", "needs-work", "unapprove", "merge", "decline", "publish", "edit":
		m.cache.drop(prKey(org, spec.Repo, spec.ID))
		// Whether it can merge follows its reviews and its state.
		m.cache.drop(prMergeKey(org, spec.Repo, spec.ID))
		// Every state filter, not one: a pull-request list is cached per
		// filter, and a write that changes a PR's standing moves it between
		// them. Naming one would leave the others showing it where it no
		// longer belongs.
		m.cache.dropPrefix(scopedParts(org, "bb", "prs", repo)...)
		// And every dashboard code section, which caches its own list
		// across repositories and so matches no one repo's prefix. The tab
		// on show refetches when the dashboard comes back; the others read
		// "…" until visited, which is true, where their old count would not
		// be.
		m.cache.dropPrefix("section", string(config.RoleCode))
		m.dropBoards(org)
		// The Overview reads the same pull requests on its own keys, each
		// row with its approvals and whether it still waits on the viewer:
		// left cached, the Overview a person returns to after an approve
		// still lists it under Needs you with the old count. Its screen
		// re-asks for a missing load on the next reload.
		m.dropOverview(org)
		// Its activity lists the review or the state change just made.
		m.cache.drop(prActivityKey(org, spec.Repo, spec.ID))
	case "comment":
		m.cache.drop(commentsKey(org, spec.Repo, spec.ID))
		m.cache.drop(prKey(org, spec.Repo, spec.ID))
		m.cache.drop(prActivityKey(org, spec.Repo, spec.ID))
	case "create":
		m.cache.dropPrefix(scopedParts(org, "bb", "prs", repo)...)
		m.cache.dropPrefix(scopedParts(org, "bb", "branches", repo)...)
		m.cache.dropPrefix("section", string(config.RoleCode))
		m.dropBoards(org)
		// My work lists the pull requests the viewer opened.
		m.dropOverview(org)
	case "assign":
		// The card's assignee is on its board, and a narrowed board is
		// narrowed by it; My work lists what is assigned to the viewer.
		m.dropBoards(org)
		m.dropOverview(org)
	case "create-issue":
		// Every list a new issue can appear in, and the issues it was
		// linked to or filed under, whose detail now shows it.
		m.cache.dropPrefix(scopedParts(org, "jira", "issues")...)
		m.cache.drop(scopedKey(org, "jira", "mine"))
		m.cache.dropPrefix(scopedParts(org, "jira", "jql")...)
		m.cache.dropPrefix("section", string(config.RoleIssues))
		m.dropBoards(org)
		m.dropOverview(org)
		if p := spec.IssuePlan; p != nil {
			if p.Intent.Parent != "" {
				m.cache.drop(issueKeyFor(org, p.Intent.Parent))
			}
			for _, l := range p.Intent.Links {
				m.cache.drop(issueKeyFor(org, l.Key))
			}
		}
	}
}

// dropBoards forgets every cached board a write can have changed: every
// board tab, whichever organisation's -- a tab's key is the section's, which
// leads with "section" and not with an organisation, and a card's pull
// request may be on another organisation's code host than its board -- and
// the writing organisation's boards pushed from a picker, filtered or not.
// The board lists and quick filters stay: no write here changes those.
//
// A PR comment is not one: a card shows its pull request's number, approvals
// and CI, and a comment changes none of them.
// dropOverview forgets the writing organisation's two Overview reads, Needs
// you and My work. Only that organisation's: another's rows were read from
// another server, and a write here changed none of them.
func (m *model) dropOverview(org string) {
	m.cache.drop(overviewNeedsKey(org))
	m.cache.drop(overviewWorkKey(org))
}

func (m *model) dropBoards(org string) {
	m.cache.dropPrefix("section", string(RoleJiraBoard))
	m.cache.dropPrefix(scopedParts(org, "jira-board")...)
}
