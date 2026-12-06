package cli

import (
	"context"
	"fmt"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/internal/write"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
)

// ---------- comment edit (#211) ----------
//
// A reply posted with the wrong severity, or a finding with a typo in it,
// could only be fixed in the web UI. Delete is deliberately not here: removing
// a comment others may already have answered is a different decision, and the
// issue asked for it to be agreed first.

func commentEditRegistration() registration {
	return registration{
		spec: Spec{
			Name: "edit",
			Args: []Arg{
				{Name: "id", Help: "pull request id"},
				{Name: "comment_id", Help: "comment id, as shown by antler pr comments <id>"},
			},
			Keys: []KeyArg{{Index: 0, Role: config.RoleCode, Hint: "repo"}},
			Flags: append(append(bbFlags(), writeFlags()...),
				Flag{Long: "--message", Short: "-m", Kind: String, Body: true, Help: "the new text; '-' reads stdin"},
				Flag{Long: "--blocker", Kind: Bool, Help: "make it a blocker"},
				Flag{Long: "--normal", Kind: Bool, Help: "make it an ordinary comment"}),
		},
		help:   "WRITE: change the text or severity of a comment you posted",
		writes: scopeShared,
		group:  "comment",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, "WRITE: change the text or severity of a comment you posted", runCommentEdit)
		},
	}
}

func runCommentEdit(env *Env, spec Spec, flags flagLookup, args []string) error {
	ctx := context.Background()
	id, commentID := args[0], args[1]
	n, err := strconv.ParseInt(commentID, 10, 64)
	if err != nil {
		return fmt.Errorf("comment id must be a number, got %s", pyRepr(commentID))
	}
	var in forge.CommentEdit
	switch {
	case flags.Bool("blocker") && flags.Bool("normal"):
		return fmt.Errorf("--blocker and --normal are opposites; pass one")
	case flags.Bool("blocker"):
		in.Severity = "BLOCKER"
	case flags.Bool("normal"):
		in.Severity = "NORMAL"
	}
	if m := flags.String("message"); m != "" {
		text := m
		if m == "-" {
			if text, err = readMessage(env, "-"); err != nil {
				return err
			}
		}
		if text == "" {
			return fmt.Errorf("the new comment text is empty")
		}
		in.Text = &text
	}
	if in.Text == nil && in.Severity == "" {
		return fmt.Errorf("nothing to change: pass -m with the new text, --blocker or --normal")
	}

	w, sender, _, err := env.codeWriter(config.RoleCode, flags)
	if err != nil {
		return err
	}
	editor, ok := w.(forge.CommentEditor)
	if !ok {
		return fmt.Errorf("this code host cannot edit a posted comment through antler")
	}
	ref, err := env.codeRepoRef(flags)
	if err != nil {
		return err
	}
	c, err := w.Comment(ctx, ref, id, n)
	if err != nil {
		return err
	}
	// Bitbucket lets only a comment's author edit it. Refused here, before
	// the question, rather than by a 403 after the person said yes.
	me, err := w.Me(ctx)
	if err != nil {
		return err
	}
	if c.Author.Name != me.Name {
		return fmt.Errorf("comment #%s is %s's, not yours; only its author can edit it",
			commentID, person(c.Author.DisplayName))
	}
	pr, _, err := w.PR(ctx, ref, id, false)
	if err != nil {
		return err
	}
	summary := fmt.Sprintf("  EDIT comment #%s on PR #%s in %s?\n    %s", commentID, id, ref, pr.URL)
	if in.Text != nil {
		summary += fmt.Sprintf("\n    was: %s\n    now: %s", render.Trunc(c.Text, 120), render.Trunc(*in.Text, 160))
	}
	if in.Severity != "" {
		summary += fmt.Sprintf("\n    severity: %s -> %s", c.Severity, in.Severity)
	}
	approval, err := write.Confirm(env.gate(flags), summary)
	if err != nil {
		return err
	}
	sender.approve(approval)
	after, err := editor.EditComment(ctx, ref, id, n, in)
	if err != nil || after == nil {
		return err
	}
	if handled, err := emitWrite(env, sender, after); handled {
		return err
	}
	fmt.Fprintf(env.Stdout, "\n  edited comment #%s\n", commentID)
	fmt.Fprintf(env.Stdout, "  %s\n", pr.URL)
	return nil
}
