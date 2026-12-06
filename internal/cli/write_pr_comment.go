package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/internal/write"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

var lineTypeChoices = []string{"ADDED", "REMOVED", "CONTEXT"}

func prCommentRegistration() registration {
	return registration{
		spec: Spec{
			Name: "comment",
			Args: []Arg{{Name: "id"}},
			Keys: []KeyArg{{Index: 0, Role: config.RoleCode, Hint: "repo"}},
			Flags: append(append(bbFlags(), writeFlags()...),
				Flag{Long: "--message", Short: "-m", Kind: String, Required: true, Body: true,
					Help: "comment text; '-' reads stdin"},
				Flag{Long: "--file", Short: "-f", Kind: String,
					Help: "anchor to this file (needs --line)"},
				Flag{Long: "--line", Short: "-l", Kind: Int,
					Help: "line number, as shown by antler pr diff <id> --file"},
				Flag{Long: "--line-type", Kind: String, DefStr: "ADDED", Choices: lineTypeChoices,
					Help: "which side of the diff the line is on"},
				Flag{Long: "--line-to", Kind: Int,
					Help: "last line of a ranged comment; --line is the first"},
				Flag{Long: "--line-to-type", Kind: String, Choices: lineTypeChoices,
					Help: "type of --line-to, when it differs from --line-type"},
				Flag{Long: "--reply", Kind: String,
					Help: "reply to this comment id instead of starting a thread"},
				Flag{Long: "--blocker", Kind: Bool, Help: "mark the comment as a blocker"}),
		},
		help:   "WRITE: comment on a pull request",
		writes: scopeShared,
		group:  "pr",
		// The retired flat name is kept literal, not derived from the group
		// and the verb. That it happens to spell the new path with a hyphen
		// is this command's history, not a rule the code enforces: the two
		// CAN drift, and renaming the verb would leave this line correct and
		// untouched. The factories in write_pr.go do derive theirs, and say
		// so; attachmentGetRegistration makes the same point this one does.
		retired: []string{"pr-comment"},
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, "WRITE: comment on a pull request", runPRComment)
		},
	}
}

// runPRComment adds a comment to a PR: general, anchored to a diff line, or a
// reply.
func runPRComment(env *Env, spec Spec, flags flagLookup, args []string) error {
	ctx := context.Background()
	id := args[0]
	out := env.Stdout
	var err error

	file, reply := flags.String("file"), flags.String("reply")
	lineType := flags.String("line-type")
	gaveLine, gaveLineTo := flags.Changed("line"), flags.Changed("line-to")
	line, lineTo := flags.Int("line"), flags.Int("line-to")
	lineToType := flags.String("line-to-type")

	if reply != "" && file != "" {
		return fmt.Errorf("--reply and --file are mutually exclusive: a reply inherits its parent's anchor.")
	}
	if gaveLine && file == "" {
		return fmt.Errorf("--line needs --file (which file the line is in).")
	}
	if file != "" && !gaveLine {
		return fmt.Errorf("--file needs --line. See the anchorable lines with:  antler pr diff %s --file %s",
			id, file)
	}
	// Same shape as the --line guard above: a flag that qualifies an anchor is
	// meaningless without the anchor, and silently ignoring it would post a
	// single-line comment for someone who asked for a range.
	if gaveLineTo && !gaveLine {
		return fmt.Errorf("--line-to needs --line (the first line of the range).")
	}
	if lineToType != "" && !gaveLineTo {
		return fmt.Errorf("--line-to-type needs --line-to.")
	}

	text := flags.String("message")
	if text == "-" {
		if text, err = readMessage(env, "-"); err != nil {
			return err
		}
		if text == "" {
			return fmt.Errorf("no comment text on stdin")
		}
	}
	if text == "" {
		return fmt.Errorf("comment text is empty")
	}

	w, sender, _, err := env.codeWriter(config.RoleCode, flags)
	if err != nil {
		return err
	}
	ref, err := env.codeRepoRef(flags)
	if err != nil {
		return err
	}
	pr, _, err := w.PR(ctx, ref, id, false)
	if err != nil {
		return err
	}

	intent := forge.CommentIntent{Body: text}
	blocker := flags.Bool("blocker")
	if blocker {
		intent.Severity = "BLOCKER"
	}

	var target string
	switch {
	case reply != "":
		n, err := strconv.Atoi(reply)
		if err != nil {
			return fmt.Errorf("--reply expects a comment id, got %s", pyRepr(reply))
		}
		intent.ReplyTo = int64(n)
		target = fmt.Sprintf("as a reply to comment #%s", reply)
	case file != "":
		// Rail 12 lives in the adapter now: it validates the anchor against
		// the real diff and builds it, because a wrong one is not rejected --
		// it is accepted and the comment silently orphaned. This call is made
		// BEFORE the confirmation prompt so a refusal still comes first.
		prepared, err := w.PrepareAnchor(ctx, ref, id, forge.AnchorRequest{
			File: file, Line: line, LineType: lineType,
			LineTo: lineTo, LineToType: lineToType, Given: gaveLineTo,
		})
		if err != nil {
			return explainAnchorRefusal(out, err, id)
		}
		intent.Anchor = prepared
		target = prepared.Target
	default:
		target = "as a general comment"
	}

	severity := ""
	if blocker {
		severity = "\n    severity: BLOCKER"
	}
	summary := fmt.Sprintf("  COMMENT on PR #%s in %s %s?\n    %s\n    %s\n    text: %s%s",
		id, ref, target, render.Line(pr.Title), pr.URL, render.Trunc(text, 160), severity)
	approval, err := write.Confirm(env.gate(flags), summary)
	if err != nil {
		return err
	}
	sender.approve(approval)

	posted, err := w.CommentPR(ctx, ref, id, intent)
	if err != nil {
		return explainResolvedThreadReply(err, id, intent.ReplyTo)
	}
	if posted == nil {
		return nil
	}
	if handled, err := emitWrite(env, sender, posted); handled {
		return err
	}
	fmt.Fprintf(out, "\n  posted comment #%d\n", posted.ID)
	fmt.Fprintf(out, "  %s\n", pr.URL)
	return nil
}

// explainResolvedThreadReply says what to do about Bitbucket's 400 for a reply
// into a resolved thread (#212), which arrives as "Reply cannot be made to
// resolved thread" and names no way out. Wrapped, never reworded: the server's
// own text stays first and whole, and errors.As still finds the status.
func explainResolvedThreadReply(err error, prID string, replyTo int64) error {
	if replyTo == 0 || transport.StatusOf(err) != http.StatusBadRequest ||
		!strings.Contains(strings.ToLower(err.Error()), "resolved thread") {
		return err
	}
	return fmt.Errorf("%w\n  the thread is resolved, and Bitbucket refuses a reply until it is reopened:\n"+
		"    antler comment unresolve %s %d", err, prID, replyTo)
}

// explainAnchorRefusal renders the three ways an anchor can be refused.
//
// The adapter returns them typed rather than formatted: which lines are
// anchorable and which files are in the diff is a diagnostic dialogue with a
// person, and a package that knows nothing about a terminal should not be
// writing one. A file not in the diff opens with `pr diff --file`'s own words
// (printNotInDiff), so a list the server cut is called partial in both.
func explainAnchorRefusal(out io.Writer, err error, id string) error {
	var notInDiff *forge.FileNotInDiffError
	var notAnchorable *forge.LineNotAnchorableError
	var badRange *forge.RangeNotAnchorableError
	switch {
	case errors.As(err, &notInDiff):
		printNotInDiff(out, notInDiff.File, id, notInDiff.Available, notInDiff.Truncated)
		if notInDiff.Truncated {
			fmt.Fprint(out, "\n  The file may well be in the pull request. Post a general comment"+
				"\n  with the path:line written into the body instead.\n")
		}
	case errors.As(err, &notAnchorable):
		// "outside the diff" is the adapter's way of saying nothing sits at
		// that (line, side) at all -- a different problem from a wrong side,
		// and one this sentence was not built for: it rendered as "is not a
		// outside the diff line in this diff".
		if notAnchorable.LineType == "outside the diff" {
			fmt.Fprintf(out, "\nline %d of %s is not in this diff.\n",
				notAnchorable.Line, pyRepr(notAnchorable.File))
		} else {
			fmt.Fprintf(out, "\nline %d of %s is not a %s line in this diff.\n",
				notAnchorable.Line, pyRepr(notAnchorable.File), notAnchorable.LineType)
		}
		shown := notAnchorable.Anchorable
		if len(shown) > 25 {
			shown = shown[:25]
		}
		listed := joinInts(shown, ", ")
		if listed == "" {
			listed = "(none)"
		}
		more := ""
		if len(notAnchorable.Anchorable) > 25 {
			more = " ..."
		}
		kind := notAnchorable.LineType
		if kind == "outside the diff" {
			kind = "anchorable"
			fmt.Fprintf(out, "  lines in the diff: %s%s\n", listed, more)
		} else {
			fmt.Fprintf(out, "  anchorable %s lines: %s%s\n", kind, listed, more)
		}
		fmt.Fprintf(out, "  see them in context with:  antler pr diff %s --file %s\n", id, notAnchorable.File)
	case errors.As(err, &badRange):
		fmt.Fprintf(out, "\ncannot anchor that range in %s: %s.\n", pyRepr(badRange.File), badRange.Why)
		fmt.Fprintf(out, "  see the anchorable lines with:  antler pr diff %s --file %s\n", id, badRange.File)
	default:
		// Not an anchor refusal at all -- a failed fetch, say. Nothing to
		// explain, and swallowing it would report a network error as a
		// rejected anchor.
		return err
	}
	return fmt.Errorf("nothing was posted.")
}

func containsInt(ns []int, want int) bool {
	for _, n := range ns {
		if n == want {
			return true
		}
	}
	return false
}

func joinInts(ns []int, sep string) string {
	parts := make([]string, len(ns))
	for i, n := range ns {
		parts[i] = strconv.Itoa(n)
	}
	return strings.Join(parts, sep)
}

// ---------- pr-merge ----------

func prMergeRegistration() registration {
	return registration{
		spec: Spec{
			Name: "merge",
			Args: []Arg{{Name: "id"}},
			Keys: []KeyArg{{Index: 0, Role: config.RoleCode, Hint: "repo"}},
			Flags: append(append(bbFlags(), writeFlags()...),
				Flag{Long: "--message", Short: "-m", Kind: String, Help: "merge commit message"},
				Flag{Long: "--method", Kind: String, Help: "how it lands: merge, squash or rebase. GitHub: default the first method the repository allows. GitLab: merge or squash; without it the project decides, and one set to always squash may squash a merge too"}),
		},
		help:   "WRITE: merge a pull request",
		writes: scopeShared,
		group:  "pr",
		// The retired flat name is kept literal, not derived from the group
		// and the verb. That it happens to spell the new path with a hyphen
		// is this command's history, not a rule the code enforces: the two
		// CAN drift, and renaming the verb would leave this line correct and
		// untouched. The factories in write_pr.go do derive theirs, and say
		// so; attachmentGetRegistration makes the same point this one does.
		retired: []string{"pr-merge"},
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, "WRITE: merge a pull request", runPRMerge)
		},
	}
}

func runPRMerge(env *Env, spec Spec, flags flagLookup, args []string) error {
	ctx := context.Background()
	w, sender, src, err := env.codeWriter(config.RoleCode, flags)
	if err != nil {
		return err
	}
	ref, err := env.codeRepoRef(flags)
	if err != nil {
		return err
	}
	id := args[0]
	out := env.Stdout

	// A host with no choice of how it lands refuses --method by name, before
	// any request: Bitbucket Data Center's merge strategy is a repository
	// setting the pull request does not carry, so accepting the flag would
	// promise something nothing keeps. Without the flag such a host is not
	// asked at all and the merge is the request it always was.
	chooser, canChoose := w.(forge.MergeMethodChooser)
	if !canChoose && flags.String("method") != "" {
		return fmt.Errorf("--method is not available on %s (%s): it merges the way the repository is configured to, and the pull request cannot choose",
			src.Name, src.Kind)
	}

	pr, chk, err := w.PR(ctx, ref, id, true)
	if err != nil {
		return err
	}
	if pr.State != "open" {
		return fmt.Errorf("PR #%s is already %s.", id, stateWord(pr.State))
	}
	if pr.Draft {
		return fmt.Errorf("PR #%s is a draft. Publish it first:  antler pr edit %s --ready", id, id)
	}

	// The server's own veto check, asked before the merge rather than inferred
	// from the reviewer statuses: a build gate or a merge check is a veto the
	// approvals do not show. It rides on the same PR fetch, which is what
	// withMergeCheck asks for.
	if chk == nil {
		return fmt.Errorf("the server did not answer whether PR #%s can be merged.", id)
	}
	if chk.Pending {
		// Not a refusal: GitHub recomputes mergeability after the base moves
		// and answers null meanwhile, measured clearing in about 30s and
		// once taking over three minutes (#250). Reading it as "cannot merge"
		// printed a refusal with no reason.
		return fmt.Errorf("the server has not finished checking whether PR #%s can be merged; try again shortly.", id)
	}
	if !chk.CanMerge {
		conflicted := ""
		if chk.Conflicted {
			conflicted = " (CONFLICTED)"
		}
		fmt.Fprintf(out, "\nPR #%s cannot be merged%s:\n", id, conflicted)
		for _, v := range chk.Vetoes {
			fmt.Fprintf(out, "  - %s %s\n", render.Line(v.Summary), render.Line(v.Detail))
		}
		if len(chk.Vetoes) == 0 {
			// The PR's own URL rather than a product name: this line said
			// "check the PR in Bitbucket" on every host (#250).
			fmt.Fprintf(out, "  - the server gave no reason; check the PR itself: %s\n", pr.URL)
		}
		return fmt.Errorf("refusing to merge. Resolve the above first.")
	}

	// The method is settled after the vetoes, which are the more useful thing
	// to hear first, and before the confirmation, which shows it. Settling it
	// may read the repository's settings; that read sends nothing.
	method, methodLine := "", ""
	if canChoose {
		var defaulted bool
		method, defaulted, err = chooser.ChooseMergeMethod(ctx, ref, flags.String("method"))
		if err != nil {
			return err
		}
		switch {
		case method == "":
		case defaulted:
			methodLine = fmt.Sprintf("\n    method: %s (the first the repository allows)", method)
		default:
			methodLine = fmt.Sprintf("\n    method: %s", method)
		}
	}

	summary := fmt.Sprintf("  MERGE PR #%s into %s in %s?\n    %s\n    %s\n    approvals: %s%s\n"+
		"  This is visible to the whole team and cannot be undone from here.",
		id, pr.Target.Display, ref, render.Line(pr.Title), pr.URL, forge.ApprovalText(pr.Reviewers), methodLine)
	approval, err := write.Confirm(env.gate(flags), summary)
	if err != nil {
		return err
	}
	sender.approve(approval)

	if canChoose {
		err = chooser.MergeWith(ctx, ref, id, flags.String("message"), method)
	} else {
		err = w.Merge(ctx, ref, id, flags.String("message"))
	}
	if err != nil {
		return err
	}
	if env.gate(flags).DryRun {
		return nil
	}
	// Merge answers with the merged pull request, so what it became is read
	// back from the server rather than assumed.
	after, _, err := w.PR(ctx, ref, id, false)
	if err != nil {
		return err
	}
	if handled, err := emitWrite(env, sender, after); handled {
		return err
	}
	fmt.Fprintf(out, "\n  PR #%s is now %s\n", id, stateWord(after.State))
	fmt.Fprintf(out, "  %s\n", pr.URL)
	return nil
}

// quotePath percent-encodes a path the way urllib.parse.quote(p, safe="/")
// does, leaving the separators alone.
//
// url.PathEscape is not the same function: it leaves $ & + , : ; = @ unescaped
// where Python escapes them, so a file with one of those in its name would ask
// the server for a different path than the Python implementation asks for.
func quotePath(p string) string {
	const unreserved = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_.-~/"
	var b strings.Builder
	for _, c := range []byte(strings.TrimLeft(p, "/")) {
		if strings.IndexByte(unreserved, c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}
