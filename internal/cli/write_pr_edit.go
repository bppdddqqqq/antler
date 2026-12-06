package cli

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/internal/write"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
)

func prEditRegistration() registration {
	return registration{
		spec: Spec{
			Name: "edit",
			Args: []Arg{{Name: "id"}},
			Keys: []KeyArg{{Index: 0, Role: config.RoleCode, Hint: "repo"}},
			Flags: append(append(bbFlags(), writeFlags()...),
				Flag{Long: "--title", Short: "-t", Kind: String,
					Help: "leave off to keep the current title"},
				Flag{Long: "--description", Short: "-d", Kind: String, Body: true,
					Help: "'-' reads stdin; leave off to keep the current one"},
				Flag{Long: "--reviewer", Kind: StringSlice, Help: "username to ADD; repeatable"},
				Flag{Long: "--remove-reviewer", Kind: StringSlice,
					Help: "username to REMOVE; repeatable. Refused when they are not on the PR"},
				Flag{Long: "--reviewer-tag", Kind: StringSlice,
					Help: "ADD everyone tagged with any of these config tags, " +
						"comma-separated, or 'all'; see antler reviewers"},
				Flag{Long: "--reviewer-group", Kind: StringSlice,
					Help: "add every member of this reviewer group; repeatable (Bitbucket only)"},
				Flag{Long: "--ready", Kind: Bool,
					Help: "publish a draft PR: mark it ready for review"},
				Flag{Long: "--draft", Kind: Bool, Help: "turn a published PR back into a draft"}),
			Mutex: [][]string{{"--ready", "--draft"}},
		},
		help:   "WRITE: retitle an open pull request, set its description, publish a draft",
		writes: scopeShared,
		group:  "pr",
		// The retired flat name is kept literal, not derived from the group
		// and the verb. That it happens to spell the new path with a hyphen
		// is this command's history, not a rule the code enforces: the two
		// CAN drift, and renaming the verb would leave this line correct and
		// untouched. The factories in write_pr.go do derive theirs, and say
		// so; attachmentGetRegistration makes the same point this one does.
		retired: []string{"pr-edit"},
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, "WRITE: retitle an open pull request, set its description, publish a draft",
				runPREdit)
		},
	}
}

// runPREdit retitles an open PR, fills in its description, or publishes it out
// of draft.
//
// Bitbucket only accepts a description at create time via pr-create -d, so a PR
// opened without one can otherwise only be fixed in the web UI. `draft` is
// writable on this same PUT (Bitbucket DC 8.18+), which is what --ready and
// --draft flip -- there is no separate publish endpoint in the Data Center REST
// API.
func runPREdit(env *Env, spec Spec, flags flagLookup, args []string) error {
	ctx := context.Background()
	w, sender, src, err := env.codeWriter(config.RoleCode, flags)
	if err != nil {
		return err
	}
	ref, err := env.codeRepoRef(flags)
	if err != nil {
		return err
	}
	out := env.Stdout
	id := args[0]

	gaveTitle, gaveDesc := flags.Changed("title"), flags.Changed("description")
	addNames, tagSpecs := flags.Strings("reviewer"), flags.Strings("reviewer-tag")
	removeNames := dedupeExcept(flags.Strings("remove-reviewer"), "")
	wantGroups := flags.Strings("reviewer-group")
	if _, ok := w.(forge.ReviewerGroupReader); len(wantGroups) > 0 && !ok {
		return errNoReviewerGroups
	}
	ready, draftFlag := flags.Bool("ready"), flags.Bool("draft")
	if !gaveTitle && !gaveDesc && len(addNames) == 0 && len(wantGroups) == 0 &&
		len(tagSpecs) == 0 && len(removeNames) == 0 && !ready && !draftFlag {
		return fmt.Errorf("nothing to change. Pass -t/--title, -d/--description, --reviewer, " +
			"--remove-reviewer, --reviewer-group, --reviewer-tag, --ready or --draft.")
	}

	description := flags.String("description")
	if description == "-" {
		if description, err = readMessage(env, "-"); err != nil {
			return err
		}
	}

	pr, _, err := w.PR(ctx, ref, id, false)
	if err != nil {
		return err
	}
	if pr.State != "open" {
		return fmt.Errorf("PR #%s is %s; only an OPEN pull request can be edited.", id, stateWord(pr.State))
	}

	// Rail 11 itself lives in the adapter now -- EditPR reads the version and
	// re-sends the reviewers, because Bitbucket reads an OMITTED `reviewers`
	// array on that PUT as "clear the list" and PR #854 lost all eight that
	// way. What stays here is the part that is about this CLI rather than
	// about Bitbucket: which names to add, from flags, config tags and groups.
	oldTitle, oldDesc, oldDraft := pr.Title, pr.Description, pr.Draft
	title := oldTitle
	if gaveTitle {
		title = flags.String("title")
	}
	if !gaveDesc {
		description = oldDesc
	}
	draft := oldDraft
	switch {
	case ready:
		draft = false
	case draftFlag:
		draft = true
	}
	var onPR []string
	for _, r := range pr.Reviewers {
		if r.User.Name != "" {
			onPR = append(onPR, r.User.Name)
		}
	}

	// A removal is checked against the PR before anything is asked: a
	// mistyped login would otherwise remove nobody and report success.
	for _, n := range removeNames {
		if !containsStr(onPR, n) {
			return fmt.Errorf("%s is not a reviewer on PR #%s; on it: %s", pyRepr(n), id, joinOrNone(onPR))
		}
		if containsStr(addNames, n) {
			return fmt.Errorf("%s is both added and removed; pass one of --reviewer and --remove-reviewer", pyRepr(n))
		}
	}

	// --reviewer/--reviewer-group ADD to whoever is already on the PR; only
	// --remove-reviewer drops anyone.
	addReviewers := append([]string{}, addNames...)
	if len(tagSpecs) > 0 {
		tagged, err := env.reviewersForTags(tagSpecs)
		if err != nil {
			return err
		}
		addReviewers = append(addReviewers, tagged...)
	}
	// Fetched only when a group was named, as it always was: an edit that
	// adds no group has no reason to spend the request.
	var members []string
	if len(wantGroups) > 0 {
		groups, err := reviewerGroupsOf(ctx, w, ref)
		if err != nil {
			return err
		}
		if members, err = groupMembers(groups, ref, wantGroups); err != nil {
			return err
		}
	}
	addReviewers = append(addReviewers, members...)

	me, err := w.Me(ctx)
	if err != nil {
		return err
	}
	// The exclusion is for the AUTHOR alone -- Bitbucket refuses the author as
	// a reviewer on their own PR. Applying it to every caller (F1) silently
	// dropped a reviewer who merely retitled a PR; PR 977 lost one that way.
	//
	// And on Bitbucket alone. GitLab and GitHub let an author review their
	// own pull request, and there the exclusion took a self-reviewing author
	// off at the next edit. Asked of the source's kind, as reviewerWarning
	// asks it, rather than left to the adapter: the summary below counts who
	// is kept and added from this list, and it has to agree with the body.
	exclude := ""
	if src.Kind == "bitbucket" && me.Name == pr.Author.Name {
		exclude = me.Name
	}
	keep := dedupeExcept(append(append([]string{}, onPR...), addReviewers...), exclude)
	if len(removeNames) > 0 {
		// Never nil once a removal is asked for: a nil list means "leave the
		// reviewers alone" to every adapter, so taking the last one off would
		// re-send it on Bitbucket and send nothing on GitLab.
		filtered := []string{}
		for _, r := range keep {
			if !containsStr(removeNames, r) {
				filtered = append(filtered, r)
			}
		}
		keep = filtered
	}
	var added []string
	for _, r := range keep {
		if !containsStr(onPR, r) {
			added = append(added, r)
		}
	}
	if len(added) > 0 {
		// Whoever is already on the PR came from the server; only vet the new.
		env.warnReviewers(ctx, added)
	}

	// Counted from the intersection, not len(onPR), so the summary cannot
	// disagree with the body: an excluded author was on the PR but is not in
	// `keep`, and would otherwise be counted as "kept" while never being sent.
	kept := 0
	for _, r := range keep {
		if containsStr(onPR, r) {
			kept++
		}
	}
	reviewerLine := fmt.Sprintf("%d kept", kept)
	if len(added) > 0 {
		reviewerLine += fmt.Sprintf(", %d added (%s)", len(added), joinList(added))
	}
	if len(removeNames) > 0 {
		reviewerLine += fmt.Sprintf(", %d removed (%s)", len(removeNames), joinList(removeNames))
	}
	draftLine := fmt.Sprintf("%s -> %s%s", yesNo(oldDraft), yesNo(draft), draftNote(oldDraft, draft))
	changed := ""
	if gaveTitle {
		changed = "   (changed)"
	}
	summary := fmt.Sprintf("  EDIT PR #%s in %s?\n    title:       %s%s\n    description: %s -> %s\n"+
		"    reviewers:   %s\n    draft:       %s\n    %s",
		id, ref, title, changed,
		descShape(oldDesc), descShape(description), reviewerLine, draftLine, pr.URL)
	approval, err := write.Confirm(env.gate(flags), summary)
	if err != nil {
		return err
	}
	sender.approve(approval)

	intent := forge.EditIntent{Title: &title, RemoveReviewers: removeNames}
	// The reviewers go on the intent only when this edit changes who is on the
	// PR, and this is the one place that decides it, against the PR it read.
	// Unchanged, nil says "leave them alone", which every adapter honours its
	// own way: Bitbucket re-reads and re-sends the list (rail 11), GitLab and
	// GitHub send nothing. The whole list sent anyway was not harmless:
	// GitLab's reviewer_ids replaces the set, so a retitle re-resolved every
	// login and one failed lookup took that reviewer off.
	if !sameNames(keep, onPR) {
		intent.Reviewers = keep
	}
	// Draft only when --ready or --draft asked: a nil one is echoed by the
	// hosts that carry it on the same request, and GitHub refuses ANY draft
	// change over REST -- so sending the unchanged state refused every edit
	// there, a retitle included.
	if ready || draftFlag {
		intent.Draft = &draft
	}
	// Sent whenever the pull request had one or one was given, which is what
	// the Python implementation's "not None" comes to. A nil pointer leaves it to the adapter,
	// which echoes whatever the server currently holds.
	if gaveDesc || oldDesc != "" {
		intent.Description = &description
	}
	after, err := w.EditPR(ctx, ref, id, intent)
	if err != nil || after == nil {
		return err
	}
	if handled, err := emitWrite(env, sender, after); handled {
		return err
	}
	draftText := "no -- ready for review"
	if after.Draft {
		draftText = "yes"
	}
	fmt.Fprintf(out, "\n  PR #%s updated  %s\n", id, render.Line(after.Title))
	fmt.Fprintf(out, "  description: %s\n", descShape(after.Description))
	fmt.Fprintf(out, "  draft: %s\n", draftText)
	fmt.Fprintf(out, "  reviewers still on it: %d\n", len(after.Reviewers))
	fmt.Fprintf(out, "  %s\n", pr.URL)
	return nil
}

// splitRef is a two-level forge's ref back as its parts, for the helpers that
// still take a project and a repo separately -- group membership and reviewer
// warnings, which are Bitbucket-only and have not moved.
func splitRef(ref forge.RepoRef) (string, string) {
	seg := ref.Segments()
	if len(seg) != 2 {
		return "", ref.String()
	}
	return seg[0], seg[1]
}

// sameNames is whether two login lists name the same people, in any order and
// however often: a reviewer list is a set on every host.
func sameNames(a, b []string) bool {
	in := func(ss []string) map[string]bool {
		m := map[string]bool{}
		for _, s := range ss {
			m[s] = true
		}
		return m
	}
	sa, sb := in(a), in(b)
	if len(sa) != len(sb) {
		return false
	}
	for s := range sa {
		if !sb[s] {
			return false
		}
	}
	return true
}

// descShape is how the confirm block describes a description without printing
// it: absent, or a length.
func descShape(s string) string {
	if s == "" {
		return "(none)"
	}
	return fmt.Sprintf("%d chars", len([]rune(s)))
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func draftNote(was, now bool) string {
	if was == now {
		return ""
	}
	if was {
		return "   (publish)"
	}
	return "   (back to draft)"
}

func joinList(ss []string) string {
	out := ""
	for i, s := range ss {
		if i > 0 {
			out += ", "
		}
		out += s
	}
	return out
}
