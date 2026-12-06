package cli

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/internal/write"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
)

// writeFlags are the rails every mutating command carries, in argparse's order.
func writeFlags() []Flag {
	return []Flag{
		{Long: "--yes", Kind: Bool, Help: "skip the confirmation prompt (required non-interactively)"},
		{Long: "--dry-run", Kind: Bool, Help: "print the request that would be sent, and send nothing"},
	}
}

func (e *Env) gate(flags flagLookup) write.Gate {
	// Under --json or --json-raw the gate talks on stderr, so stdout holds
	// the one document and nothing else: its summary, prompt, dry-run lines
	// and "sent." used to precede the document there, and `| jq` failed on
	// a write that had landed (#203). Without either flag nothing moves.
	talk := e.Stdout
	if asJSON, _ := e.jsonMode(); asJSON {
		talk = e.Stderr
	}
	return write.Gate{
		Yes: flags.Bool("yes"), DryRun: flags.Bool("dry-run"),
		StdinIsTTY: e.StdinIsTTY, Stdout: talk, Stdin: e.Stdin,
		Target: e.writeTarget(),
	}
}

// writeTarget is the gate's target line (ruling 13): which organisation and
// host this write reaches, when that is not the project's primary -- a ref
// named another source, or --for narrowed the run. It is empty whenever the
// primary acts, which is every setup with one organisation, so no existing
// prompt or --dry-run line moves.
//
// It is also empty for a write that names no server role (a pack, a config
// edit): those change this machine's files, not an organisation's server.
// Every shared write names one -- through the key route() routed, or set by
// issue create and pr create, which take no key --
// TestEverySharedWriteNamesTheRoleItWrites keeps it that way.
func (e *Env) writeTarget() string {
	return e.writeTargetFor(e.writeRole)
}

// writeTargetFor is writeTarget for a write to role, named by the caller
// rather than read from e.writeRole. It has two callers: writeTarget, for a
// command's gate, and antler tui's two hand-built gates (newTUICodeWriter and
// newTUIIssueWriter), which take no key for route() to set a role from but
// know which role they write. An empty role answers "", as writeTarget's
// does.
func (e *Env) writeTargetFor(role config.Role) string {
	if e.Cfg == nil || role == "" {
		return ""
	}
	r := e.Cfg.Resolution
	// An empty Primary is a resolution that names none -- one not built by
	// Assemble -- and primarySource (refs.go) reads it as the primary
	// acting; the line must agree, or it would name "primary " and nobody.
	if r == nil || r.Primary == "" || r.Org == r.Primary {
		return ""
	}
	s, err := e.source(role)
	if err != nil {
		return ""
	}
	scope := "project " + config.ShowValue(r.Project) + "'s"
	if r.Project == "" {
		scope = "the"
	}
	return fmt.Sprintf("  target: organisation %s (source %s at %s), not %s primary %s",
		config.ShowValue(r.Org), config.ShowValue(s.Name), config.ShowValue(s.Host), scope, config.ShowValue(r.Primary))
}

// There is no bbWrite here any more. Every code-host write goes through
// (*Env).codeWriter and the adapter, so the pre-forge path that built its own
// request from a client, a project and a repo is gone rather than left beside
// it: two ways to write is how one of them stops being the one with the rails.

// ---------- pr-approve / pr-needs-work / pr-unapprove ----------

// reviewStatuses maps the verb onto the normalised status forge.CodeWriter
// takes and the words the confirmation summary has always used.
var reviewStatuses = map[string]struct{ status, verb string }{
	"approve":    {"approved", "Approve"},
	"needs-work": {"needs-work", "Mark as needing work on"},
	"unapprove":  {"unapproved", "Withdraw your review status on"},
}

// stateWord is the model's state in the words these messages have printed
// since the Python implementation, which dev/parity.py pins.
//
// The normalised vocabulary is Bitbucket's own, lowercased, so this is ToUpper
// -- with the unknown case named rather than implied: normaliseState returns ""
// for a word Bitbucket has never sent, and an empty state in a refusal would
// read as a defect in the message rather than in the server.
func stateWord(s string) string {
	if s == "" {
		return "UNKNOWN"
	}
	return strings.ToUpper(s)
}

// statusWord is stateWord for a review status: approved -> APPROVED,
// needs-work -> NEEDS_WORK.
func statusWord(s string) string {
	if s == "" {
		return "UNKNOWN"
	}
	return strings.ToUpper(strings.ReplaceAll(s, "-", "_"))
}

func prReviewRegistration(verb, blurb string) registration {
	return registration{
		spec: Spec{
			Name:  verb,
			Args:  []Arg{{Name: "id"}},
			Keys:  []KeyArg{{Index: 0, Role: config.RoleCode, Hint: "repo"}},
			Flags: append(bbFlags(), writeFlags()...),
		},
		help:   "WRITE: " + blurb,
		writes: scopeShared,
		group:  "pr",
		// Derived, not passed: the retired flat name is a consequence of the
		// new grouped one, so the two cannot drift apart.
		retired: []string{"pr-" + verb},
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, "WRITE: "+blurb,
				func(e *Env, s Spec, f flagLookup, args []string) error {
					return runPRReview(e, f, args, verb)
				})
		},
	}
}

func runPRReview(env *Env, flags flagLookup, args []string, verb string) error {
	ctx := context.Background()
	rs := reviewStatuses[verb]
	w, sender, src, err := env.codeWriter(config.RoleCode, flags)
	if err != nil {
		return err
	}
	// Asked before anything else happens, and in particular before the
	// confirmation prompt: a verdict this forge cannot record is refused
	// without a round trip and without asking the user to approve an act that
	// was never going to happen. The adapter knew this before the prompt
	// existed; Capabilities is how it gets to say so.
	if caps := w.Capabilities(); !caps.Records(rs.status) {
		return fmt.Errorf("source %q is kind %q, which does not record a %s verdict; it records %s.",
			src.Name, src.Kind, rs.status, joinList(caps.Verdicts))
	}
	ref, err := env.codeRepoRef(flags)
	if err != nil {
		return err
	}
	id := args[0]
	pr, _, err := w.PR(ctx, ref, id, false)
	if err != nil {
		return err
	}
	if pr.State != "open" {
		return fmt.Errorf("PR #%s is %s, not OPEN - review status cannot be changed.", id, stateWord(pr.State))
	}
	me, err := w.Me(ctx)
	if err != nil {
		return err
	}
	if rs.status == "approved" && pr.Author.Name == me.Name {
		return fmt.Errorf("you are the author of PR #%s; Bitbucket does not allow self-approval.", id)
	}
	summary := fmt.Sprintf("  %s PR #%s in %s?\n    %s\n    %s\n    current: %s",
		rs.verb, id, ref, render.Line(pr.Title), pr.URL, forge.ApprovalText(pr.Reviewers))
	approval, err := write.Confirm(env.gate(flags), summary)
	if err != nil {
		return err
	}
	sender.approve(approval)
	got, err := w.Review(ctx, ref, id, rs.status)
	// Before the error, and under --dry-run too: a fallback the adapter took
	// (Bitbucket addressing the review by login when it found no slug) is
	// what explains a refusal that follows, and what the dry run is showing.
	if n, ok := w.(forge.WriteNoter); ok {
		for _, note := range n.TakeWriteNotes() {
			fmt.Fprintf(env.Stderr, "antler: warning: %s\n", render.Line(note))
		}
	}
	if err != nil || got == nil {
		return err
	}
	if handled, err := emitWrite(env, sender, got); handled {
		return err
	}
	fmt.Fprintf(env.Stdout, "\n  %s is now %s on PR #%s\n", me.Name, statusWord(got.Status), id)
	fmt.Fprintf(env.Stdout, "  %s\n", pr.URL)
	return nil
}

// ---------- pr-decline / pr-reopen ----------

func prStateChangeRegistration(action, verb, blurb string) registration {
	return registration{
		spec: Spec{
			Name:  action,
			Args:  []Arg{{Name: "id"}},
			Keys:  []KeyArg{{Index: 0, Role: config.RoleCode, Hint: "repo"}},
			Flags: append(bbFlags(), writeFlags()...),
		},
		help:   "WRITE: " + blurb,
		writes: scopeShared,
		group:  "pr",
		// Derived, not passed: the retired flat name is a consequence of the
		// new grouped one, so the two cannot drift apart.
		retired: []string{"pr-" + action},
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, "WRITE: "+blurb,
				func(e *Env, s Spec, f flagLookup, args []string) error {
					return runPRStateChange(e, f, args, action, verb)
				})
		},
	}
}

func runPRStateChange(env *Env, flags flagLookup, args []string, action, verb string) error {
	ctx := context.Background()
	w, sender, _, err := env.codeWriter(config.RoleCode, flags)
	if err != nil {
		return err
	}
	ref, err := env.codeRepoRef(flags)
	if err != nil {
		return err
	}
	id := args[0]
	pr, _, err := w.PR(ctx, ref, id, false)
	if err != nil {
		return err
	}
	// The state a decline needs to find, and the state a reopen needs to
	// find, are each other's.
	want, asked := "declined", "declined"
	if action == "decline" {
		want, asked = "open", "declined"
	} else {
		asked = "open"
	}
	if pr.State != want {
		return fmt.Errorf("PR #%s is %s; %s needs it to be %s.", id, stateWord(pr.State), action, stateWord(want))
	}
	summary := fmt.Sprintf("  %s PR #%s in %s?\n    %s\n    %s",
		verb, id, ref, render.Line(pr.Title), pr.URL)
	approval, err := write.Confirm(env.gate(flags), summary)
	if err != nil {
		return err
	}
	sender.approve(approval)
	got, err := w.SetState(ctx, ref, id, asked)
	if err != nil || got == "" {
		return err
	}
	if handled, err := emitWrite(env, sender, map[string]string{"state": got}); handled {
		return err
	}
	fmt.Fprintf(env.Stdout, "\n  PR #%s is now %s\n", id, stateWord(got))
	fmt.Fprintf(env.Stdout, "  %s\n", pr.URL)
	return nil
}

// ---------- pr-watch / pr-unwatch ----------

func prWatchRegistration(verb, blurb string, on bool) registration {
	return registration{
		spec: Spec{
			Name:  verb,
			Args:  []Arg{{Name: "id"}},
			Keys:  []KeyArg{{Index: 0, Role: config.RoleCode, Hint: "repo"}},
			Flags: append(bbFlags(), writeFlags()...),
		},
		help:   "WRITE: " + blurb,
		writes: scopeShared,
		group:  "pr",
		// Derived, not passed: the retired flat name is a consequence of the
		// new grouped one, so the two cannot drift apart.
		retired: []string{"pr-" + verb},
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, "WRITE: "+blurb,
				func(e *Env, s Spec, f flagLookup, args []string) error {
					return runPRWatch(e, f, args, on)
				})
		},
	}
}

// runPRWatch does not pre-check state: Bitbucket exposes no GET for it.
func runPRWatch(env *Env, flags flagLookup, args []string, on bool) error {
	ctx := context.Background()
	w, sender, _, err := env.codeWriter(config.RoleCode, flags)
	if err != nil {
		return err
	}
	ref, err := env.codeRepoRef(flags)
	if err != nil {
		return err
	}
	id := args[0]
	pr, _, err := w.PR(ctx, ref, id, false)
	if err != nil {
		return err
	}
	verb, not := "UNWATCH", "not "
	if on {
		verb, not = "WATCH", ""
	}
	summary := fmt.Sprintf("  %s PR #%s in %s?\n    %s\n    %s",
		verb, id, ref, render.Line(pr.Title), pr.URL)
	approval, err := write.Confirm(env.gate(flags), summary)
	if err != nil {
		return err
	}
	sender.approve(approval)
	if err := w.Watch(ctx, ref, id, on); err != nil {
		return err
	}
	// A --dry-run has sent nothing at all, so it has nothing to report.
	if env.gate(flags).DryRun {
		return nil
	}
	// Bitbucket answers a watch with 204 and no body, and exposes no GET for
	// the state, so --json reports the state the 2xx confirmed rather than
	// one read back. --json-raw hands back the empty reply as nothing.
	if handled, err := emitWriteAfter(env, sender, func() (any, error) {
		return prWatchResult{ID: id, Repo: ref.String(), Watching: on}, nil
	}); handled {
		return err
	}
	fmt.Fprintf(env.Stdout, "\n  you are now %swatching PR #%s\n", not, id)
	fmt.Fprintf(env.Stdout, "  %s\n", pr.URL)
	return nil
}

// prWatchResult is `pr watch --json`: which pull request, and whether you
// now watch it.
type prWatchResult struct {
	ID       string `json:"id"`
	Repo     string `json:"repo"`
	Watching bool   `json:"watching"`
}

// ---------- comment-resolve / comment-unresolve ----------

func commentStateRegistration(verb, blurb string, resolve bool) registration {
	return registration{
		spec: Spec{
			Name: verb,
			Args: []Arg{
				{Name: "id", Help: "pull request id"},
				{Name: "comment_id", Help: "comment id, as shown by antler pr comments <id>"},
			},
			Keys:  []KeyArg{{Index: 0, Role: config.RoleCode, Hint: "repo"}},
			Flags: append(bbFlags(), writeFlags()...),
		},
		help:   "WRITE: " + blurb,
		writes: scopeShared,
		group:  "comment",
		// Derived, not passed: the retired flat name is a consequence of the
		// new grouped one, so the two cannot drift apart.
		retired: []string{"comment-" + verb},
		build: func(env *Env, spec Spec) *cobra.Command {
			// newRoot calls this twice: once building the group child under
			// `comment`, and once for the retired flat name's hidden twin on
			// the root. See the alias-placement comment in newRoot for why
			// the second build exists. Neither call is told which it is, and
			// neither needs to be: cobra reads the command path off the tree
			// the command is attached to.
			return newSubcommand(env, spec, "WRITE: "+blurb,
				func(e *Env, s Spec, f flagLookup, args []string) error {
					return runCommentState(e, f, args, resolve)
				})
		},
	}
}

func runCommentState(env *Env, flags flagLookup, args []string, resolve bool) error {
	ctx := context.Background()
	w, sender, _, err := env.codeWriter(config.RoleCode, flags)
	if err != nil {
		return err
	}
	ref, err := env.codeRepoRef(flags)
	if err != nil {
		return err
	}
	id, commentID := args[0], args[1]
	n, err := strconv.ParseInt(commentID, 10, 64)
	if err != nil {
		return fmt.Errorf("comment id must be a number, got %s", pyRepr(commentID))
	}
	stateName := "OPEN"
	if resolve {
		stateName = "RESOLVED"
	}
	c, err := w.Comment(ctx, ref, id, n)
	if err != nil {
		return err
	}
	if c.Resolved == resolve {
		return fmt.Errorf("comment #%s is already %s.", commentID, stateName)
	}
	// The pull request is fetched for its browse link. The Python implementation built that
	// URL itself from the host, project and repo, which this cannot: a forge
	// that reports its own web_url rather than composing one -- GitLab does --
	// has no pure function to compose it with.
	pr, _, err := w.PR(ctx, ref, id, false)
	if err != nil {
		return err
	}
	summary := fmt.Sprintf("  MARK comment #%s on PR #%s as %s?\n    %s: %s\n    %s",
		commentID, id, stateName, person(c.Author.DisplayName),
		render.Trunc(c.Text, 120), pr.URL)
	approval, err := write.Confirm(env.gate(flags), summary)
	if err != nil {
		return err
	}
	sender.approve(approval)
	after, err := w.ResolveComment(ctx, ref, id, n, resolve)
	if err != nil || after == nil {
		return err
	}
	if handled, err := emitWrite(env, sender, after); handled {
		return err
	}
	fmt.Fprintf(env.Stdout, "\n  comment #%s is now %s\n", commentID, resolvedWord(after.Resolved))
	fmt.Fprintf(env.Stdout, "  %s\n", pr.URL)
	return nil
}

// resolvedWord is the model's bool in the words this message has printed since
// the Python implementation, which dev/parity.py pins -- the same arrangement stateWord makes
// for a pull request's state.
func resolvedWord(resolved bool) string {
	if resolved {
		return "RESOLVED"
	}
	return "OPEN"
}
