package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/create"
	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/internal/write"
	pkgclient "github.com/bppdddqqqq/antler/pkg/client"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// readMessage resolves a "-" argument to stdin, which is how every command
// taking prose accepts more than one line of it.
func readMessage(env *Env, s string) (string, error) {
	if s != "-" {
		return s, nil
	}
	raw, err := io.ReadAll(env.Stdin)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(raw)), nil
}

func (e *Env) jiraIssueSummary(ctx context.Context, c *transport.Client, key, fields string) (map[string]any, error) {
	var d map[string]any
	if _, _, err := c.JSONRaw(ctx, "/rest/api/2/issue/"+key, urlValues("fields", fields), &d); err != nil {
		return nil, err
	}
	f, _ := d["fields"].(map[string]any)
	return f, nil
}

func (e *Env) jiraMe(ctx context.Context, c *transport.Client) (string, error) {
	var d map[string]any
	if _, _, err := c.JSONRaw(ctx, "/rest/api/2/myself", nil, &d); err != nil {
		return "", err
	}
	return str(d["name"]), nil
}

// ---------- issue-comment ----------

func issueCommentRegistration() registration {
	return registration{
		spec: Spec{
			Name: "comment",
			Args: []Arg{{Name: "key"}},
			Keys: []KeyArg{{Index: 0, Role: config.RoleIssues}},
			Flags: append(writeFlags(),
				Flag{Long: "--message", Short: "-m", Kind: String, Required: true, Body: true,
					Help: "comment text; '-' reads stdin"}),
		},
		help:    "WRITE: comment on an issue",
		writes:  scopeShared,
		group:   "issue",
		retired: []string{"issue-comment"},
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, "WRITE: comment on an issue", runIssueComment)
		},
	}
}

func runIssueComment(env *Env, spec Spec, flags flagLookup, args []string) error {
	ctx := context.Background()
	text, err := readMessage(env, flags.String("message"))
	if err != nil {
		return err
	}
	if text == "" {
		return fmt.Errorf("comment text is empty")
	}
	key := args[0]
	iss, err := env.issueForWrite(ctx, key)
	if err != nil {
		return err
	}
	summary := fmt.Sprintf("  COMMENT on %s (%s)?\n    %s\n    text: %s",
		key, render.Line(iss.Summary), env.jiraURL(key), render.Trunc(text, 160))
	approval, err := write.Confirm(env.gate(flags), summary)
	if err != nil {
		return err
	}
	w, sender, _, err := env.issueWriter(config.RoleIssues, flags)
	if err != nil {
		return err
	}
	sender.approve(approval)
	res, err := w.Comment(ctx, key, text)
	if err != nil || res == nil {
		return err
	}
	if handled, err := render.EmitRaw(env.Stdout, res, env.Opts.JSON); handled {
		return err
	}
	// jsonNumberField, not jsonField: Jira's comment id is a string and
	// GitLab's note id is a number, and the string-only reader printed
	// "posted comment  on ..." against the second.
	fmt.Fprintf(env.Stdout, "\n  posted comment %s on %s\n", jsonNumberField(res, "id"), key)
	fmt.Fprintf(env.Stdout, "  %s\n", env.jiraURL(key))
	return nil
}

// ---------- issue-assign ----------

func issueAssignRegistration() registration {
	return registration{
		spec: Spec{
			Name: "assign",
			Args: []Arg{{Name: "key"}},
			Keys: []KeyArg{{Index: 0, Role: config.RoleIssues}},
			Flags: append(writeFlags(),
				Flag{Long: "--to", Kind: String, Help: "username to assign to"},
				Flag{Long: "--me", Kind: Bool, Help: "assign to myself"},
				Flag{Long: "--none", Kind: Bool, Help: "clear the assignee"}),
		},
		help:    "WRITE: (re)assign an issue",
		writes:  scopeShared,
		group:   "issue",
		retired: []string{"issue-assign"},
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, "WRITE: (re)assign an issue", runIssueAssign)
		},
	}
}

func runIssueAssign(env *Env, spec Spec, flags flagLookup, args []string) error {
	ctx := context.Background()
	to, me, none := flags.String("to"), flags.Bool("me"), flags.Bool("none")
	if me && to != "" {
		return fmt.Errorf("--me and --to are mutually exclusive")
	}
	if none && (me || to != "") {
		return fmt.Errorf("--none cannot be combined with --me or --to")
	}
	// A POINTER, not an any: nil is "clear the assignee", which is a
	// different request from setting one, and tracker.IssueWriter.Assign
	// says so in its signature rather than leaving a nil interface to mean
	// it by accident.
	var who *string
	var label string
	switch {
	case none:
		who, label = nil, "nobody (unassigned)"
	case me:
		name, err := env.issueMe(ctx)
		if err != nil {
			return err
		}
		who, label = &name, fmt.Sprintf("me (%s)", name)
	case to != "":
		who, label = &to, to
	default:
		return fmt.Errorf("say who: --to <username>, --me, or --none")
	}

	key := args[0]
	iss, err := env.issueForWrite(ctx, key)
	if err != nil {
		return err
	}
	cur := person(displayName(iss.Assignee))
	if cur == "" {
		cur = "unassigned"
	}
	summary := fmt.Sprintf("  ASSIGN %s to %s?\n    %s\n    currently: %s\n    %s",
		key, label, render.Line(iss.Summary), cur, env.jiraURL(key))
	approval, err := write.Confirm(env.gate(flags), summary)
	if err != nil {
		return err
	}
	w, sender, _, err := env.issueWriter(config.RoleIssues, flags)
	if err != nil {
		return err
	}
	sender.approve(approval)
	res, err := w.Assign(ctx, key, who)
	if err != nil || res == nil {
		return err
	}
	if handled, err := emitWriteAfter(env, sender, func() (any, error) {
		return env.issueForWrite(ctx, key)
	}); handled {
		return err
	}
	fmt.Fprintf(env.Stdout, "\n  %s is now assigned to %s\n", key, label)
	fmt.Fprintf(env.Stdout, "  %s\n", env.jiraURL(key))
	return nil
}

// ---------- issue-watch / issue-unwatch ----------

// issueWatchRegistration takes the bare verb ("watch" / "unwatch"), not a flat
// name: it lives under "issue", and the retired flat name is derived here
// rather than passed in, so the two cannot drift apart -- the same reasoning
// watchRegistration uses for "notif".
func issueWatchRegistration(verb, blurb string, on bool) registration {
	return registration{
		spec: Spec{
			Name: verb,
			Args: []Arg{{Name: "key"}},
			Keys: []KeyArg{{Index: 0, Role: config.RoleIssues}},
			Flags: append(writeFlags(),
				Flag{Long: "--user", Kind: String, Help: "act on this user instead of yourself"}),
		},
		help:    "WRITE: " + blurb,
		writes:  scopeShared,
		group:   "issue",
		retired: []string{"issue-" + verb},
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, "WRITE: "+blurb,
				func(e *Env, s Spec, f flagLookup, args []string) error {
					return runIssueWatch(e, f, args, on)
				})
		},
	}
}

func runIssueWatch(env *Env, flags flagLookup, args []string, on bool) error {
	ctx := context.Background()
	key := args[0]
	me, err := env.issueMe(ctx)
	if err != nil {
		return err
	}
	who := flags.String("user")
	if who != "" && who != me && !pkgclient.KindHasCustomFields(env.settingSection(config.RoleIssues)) {
		// Watching on somebody ELSE's behalf is Jira's. GitLab's subscribe
		// and GitHub's subscription are the caller's own, with no way to
		// enrol another account -- so this refuses rather than silently
		// watching as yourself, which would report a success nobody asked
		// for.
		return fmt.Errorf("--user is Jira-specific: %s lets you subscribe yourself and nobody else",
			env.settingSection(config.RoleIssues))
	}
	if who == "" {
		who = me
	}
	iss, err := env.issueForWrite(ctx, key)
	if err != nil {
		return err
	}
	f := map[string]any{"summary": iss.Summary}
	st := map[string]any{"watchCount": float64(iss.WatchCount)}
	watching := false
	if who == me {
		watching = iss.Watching
	} else {
		// A named other account: only Jira can answer this, and only Jira
		// reaches here.
		var raw map[string]any
		c, _, cerr := env.jiraClient()
		if cerr != nil {
			return cerr
		}
		if _, _, err := c.JSONRaw(ctx, "/rest/api/2/issue/"+key+"/watchers", nil, &raw); err != nil {
			return err
		}
		st = raw
		for _, r := range list_(raw["watchers"]) {
			u, _ := r.(map[string]any)
			if str(u["name"]) == who {
				watching = true
			}
		}
	}
	if on && watching {
		subject := who
		if who == me {
			subject = "you are"
		}
		return &exitZeroError{fmt.Sprintf("%s already watching %s.", subject, key)}
	}
	if !on && !watching {
		subject := who + " is"
		if who == me {
			subject = "you are"
		}
		return &exitZeroError{fmt.Sprintf("%s not watching %s.", subject, key)}
	}
	verb := "UNWATCH"
	if on {
		verb = "WATCH"
	}
	summary := fmt.Sprintf("  %s %s as %s?\n    %s\n    watchers now: %d\n    %s",
		verb, key, who, str(f["summary"]), num(st["watchCount"]), env.jiraURL(key))
	approval, err := write.Confirm(env.gate(flags), summary)
	if err != nil {
		return err
	}
	w, sender, _, err := env.issueWriter(config.RoleIssues, flags)
	if err != nil {
		return err
	}
	sender.approve(approval)
	res, err := w.Watch(ctx, key, who, on)
	if err != nil || res == nil {
		return err
	}
	if handled, err := emitWriteAfter(env, sender, func() (any, error) {
		return env.issueForWrite(ctx, key)
	}); handled {
		return err
	}
	// Read back through the adapter, so the closing line reports the
	// server's own answer rather than the one we hoped for. A tracker with
	// no watcher COUNT (GitLab subscribes without counting) reports zero, so
	// the line says what changed instead of quoting a number that is not
	// one.
	after, err := env.issueForWrite(ctx, key)
	if err != nil {
		return err
	}
	if after.WatchCount > 0 || iss.WatchCount > 0 {
		fmt.Fprintf(env.Stdout, "\n  %s now has %d watcher(s)\n", key, after.WatchCount)
	} else {
		state := "not watching"
		if after.Watching {
			state = "watching"
		}
		fmt.Fprintf(env.Stdout, "\n  %s: you are now %s\n", key, state)
	}
	fmt.Fprintf(env.Stdout, "  %s\n", env.jiraURL(key))
	return nil
}

// ---------- issue-vote / issue-unvote ----------

// issueVoteRegistration takes the bare verb ("vote" / "unvote"); see the
// comment on issueWatchRegistration for why the alias is derived here rather
// than passed in.
func issueVoteRegistration(verb, blurb string, on bool) registration {
	return registration{
		spec: Spec{
			Name:  verb,
			Args:  []Arg{{Name: "key"}},
			Keys:  []KeyArg{{Index: 0, Role: config.RoleIssues}},
			Flags: writeFlags(),
		},
		help:    "WRITE: " + blurb,
		writes:  scopeShared,
		group:   "issue",
		retired: []string{"issue-" + verb},
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, "WRITE: "+blurb,
				func(e *Env, s Spec, f flagLookup, args []string) error {
					return runIssueVote(e, f, args, on)
				})
		},
	}
}

func runIssueVote(env *Env, flags flagLookup, args []string, on bool) error {
	ctx := context.Background()
	// Voting is Jira's, so the adapter is asked for it before anything else
	// happens -- a tracker without it should say so rather than fail
	// downstream with a message about a path it was never going to reach.
	voter, sender, err := env.issueVoter(flags)
	if err != nil {
		return err
	}
	c, _, err := env.jiraClient()
	if err != nil {
		return err
	}
	key := args[0]
	f, err := env.jiraIssueSummary(ctx, c, key, "summary,reporter")
	if err != nil {
		return err
	}
	var st map[string]any
	if _, _, err := c.JSONRaw(ctx, "/rest/api/2/issue/"+key+"/votes", nil, &st); err != nil {
		return err
	}
	hasVoted, _ := st["hasVoted"].(bool)
	if on && hasVoted {
		return &exitZeroError{fmt.Sprintf("you have already voted for %s.", key)}
	}
	if !on && !hasVoted {
		return &exitZeroError{fmt.Sprintf("you have not voted for %s.", key)}
	}
	me, err := env.jiraMe(ctx, c)
	if err != nil {
		return err
	}
	if on && nameOf(f["reporter"], "name") == me {
		return fmt.Errorf("Jira does not let you vote for an issue you reported (%s).", key)
	}
	verb := "REMOVE YOUR VOTE FROM"
	if on {
		verb = "VOTE FOR"
	}
	summary := fmt.Sprintf("  %s %s?\n    %s\n    votes now: %d\n    %s",
		verb, key, str(f["summary"]), num(st["votes"]), env.jiraURL(key))
	approval, err := write.Confirm(env.gate(flags), summary)
	if err != nil {
		return err
	}
	sender.approve(approval)
	res, err := voter.Vote(ctx, key, on)
	if err != nil || res == nil {
		return err
	}
	if handled, err := emitWriteAfter(env, sender, func() (any, error) {
		return env.issueForWrite(ctx, key)
	}); handled {
		return err
	}
	var after map[string]any
	if _, _, err := c.JSONRaw(ctx, "/rest/api/2/issue/"+key+"/votes", nil, &after); err != nil {
		return err
	}
	fmt.Fprintf(env.Stdout, "\n  %s now has %d vote(s)\n", key, num(after["votes"]))
	fmt.Fprintf(env.Stdout, "  %s\n", env.jiraURL(key))
	return nil
}

// ---------- issue-create ----------

func issueCreateRegistration() registration {
	return registration{
		spec: Spec{
			Name: "create",
			Keys: []KeyArg{
				{Index: -1, Flag: "parent", Role: config.RoleIssues},
				{Index: -1, Flag: "related-to", Role: config.RoleIssues},
			},
			Flags: append(writeFlags(),
				// Not Required at the flag level: GitLab defaults it and GitHub
				// has no types at all, so only the Jira path refuses without one.
				Flag{Long: "--type", Short: "-t", Kind: String,
					Help: "issue type name, e.g. Defect (required on Jira)"},
				Flag{Long: "--summary", Short: "-s", Kind: String, Required: true},
				Flag{Long: "--description", Short: "-d", Kind: String, Body: true, Help: "'-' reads stdin"},
				Flag{Long: "--project", Kind: String, Help: "a Jira project key, a GitLab project path or a GitHub owner/repo (default: from config)"},
				Flag{Long: "--parent", Kind: String, Help: "parent issue: a Jira sub-task's (required for sub-task types) or epic's, a GitHub sub-issue's, or a GitLab child task's"},
				Flag{Long: "--assignee", Kind: String, Help: "username, e.g. pat.sample"},
				Flag{Long: "--labels", Kind: String, Help: "comma-separated"},
				Flag{Long: "--related-to", Kind: StringSlice,
					Help: "link the new issue to an existing one; repeatable"},
				Flag{Long: "--link-type", Kind: String, DefStr: "Relates",
					Help: "link type used by --related-to"},
				Flag{Long: "--field", Kind: StringSlice,
					Help: "<fieldId>=<value> for anything else, incl. custom fields; repeatable"}),
		},
		help:    "WRITE: create an issue",
		writes:  scopeShared,
		group:   "issue",
		retired: []string{"issue-create"},
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, "WRITE: create an issue", runIssueCreate)
		},
	}
}

func runIssueCreate(env *Env, spec Spec, flags flagLookup, args []string) error {
	ctx := context.Background()
	// No key routes this one, so the role its gate names is set here.
	env.writeRole = config.RoleIssues
	project := env.jiraProject(flags.String("project"))
	jira := pkgclient.KindHasCustomFields(env.settingSection(config.RoleIssues))
	// The refusals that need nothing from a server come BEFORE the stdin
	// read, so a terminal stdin is not waited on for a create that was never
	// going to be sent (#204). The planner asks them again, for the TUI,
	// where nothing is read from stdin.
	if jira {
		if project == "" {
			return env.noProjectErr("creating an issue")
		}
		if flags.String("type") == "" {
			return fmt.Errorf("Jira needs an issue type: pass --type (antler issue fields lists this project's)")
		}
	} else {
		if len(flags.Strings("field")) > 0 {
			return fmt.Errorf("this tracker has no custom fields, so --field has nothing to set")
		}
		if flags.String("parent") != "" {
			if err := env.refuseParentUnlessNested(); err != nil {
				return err
			}
		}
	}
	desc, err := readMessage(env, flags.String("description"))
	if err != nil {
		return err
	}
	plan, err := env.planIssueCreate(ctx, create.IssueRequest{
		Project: flags.String("project"), Type: flags.String("type"),
		Summary: flags.String("summary"), Description: desc,
		Assignee: flags.String("assignee"), Parent: flags.String("parent"),
		Labels: flags.String("labels"), RelatedTo: flags.Strings("related-to"),
		LinkType: flags.String("link-type"), Fields: flags.Strings("field"),
	})
	if err != nil {
		var missing *missingFieldsError
		if errors.As(err, &missing) {
			fmt.Fprint(env.Stdout, missing.report)
			return fmt.Errorf("nothing was changed.")
		}
		return err
	}
	approval, err := write.Confirm(env.gate(flags), plan.Summary)
	if err != nil {
		return err
	}
	w, sender, _, err := env.issueWriter(config.RoleIssues, flags)
	if err != nil {
		return err
	}
	sender.approve(approval)
	res, err := w.Create(ctx, plan.Intent)
	var unlinked *tracker.UnlinkedError
	if errors.As(err, &unlinked) {
		return unlinkedErr(unlinked)
	}
	if err != nil || res == nil {
		return err
	}
	if handled, err := render.EmitRaw(env.Stdout, res, env.Opts.JSON); handled {
		return err
	}
	if jira {
		key := jsonField(res, "key")
		fmt.Fprintf(env.Stdout, "\n  created %s\n", key)
		fmt.Fprintf(env.Stdout, "  %s\n", env.jiraURL(key))
		return nil
	}
	// The number the server minted, in the field THIS tracker names it.
	// NOT jsonField: that reads a STRING, and both are numbers -- which
	// printed "created <project>#" with nothing after the sigil the first
	// time this ran for real (#188). A create whose closing line cannot name
	// what it created is barely a create.
	key := env.createdIssueKey(res, plan.Intent.Project)
	if key == "" {
		fmt.Fprintf(env.Stdout, "\n  created an issue in %s; the reply named no %s, so --json-raw shows what it said\n",
			plan.Intent.Project, env.issueNumberField())
		return nil
	}
	fmt.Fprintf(env.Stdout, "\n  created %s\n", key)
	fmt.Fprintf(env.Stdout, "  %s\n", env.jiraURL(key))
	return nil
}

// unlinkedErr says that a create filed its issue but stopped adding links,
// with one command per link still missing. Re-running the create would file
// a second issue, so the way forward has to be on screen.
func unlinkedErr(u *tracker.UnlinkedError) error {
	var b strings.Builder
	b.WriteString(render.Line(u.Error()))
	if u.Created() {
		b.WriteString("\n  add what is missing with:")
		for _, l := range u.Missing {
			typ := l.Type
			if strings.ContainsAny(typ, " '\"") {
				typ = fmt.Sprintf("%q", typ)
			}
			fmt.Fprintf(&b, "\n    antler issue link %s %s --type %s", u.Key, l.Key, typ)
		}
	}
	return &hintedError{text: b.String(), err: u}
}

// hintedError is an error with the way forward appended to its text. It keeps
// the error it explains in the chain, so a status or a typed error under it
// is still found by errors.As.
type hintedError struct {
	text string
	err  error
}

func (e *hintedError) Error() string { return e.text }
func (e *hintedError) Unwrap() error { return e.err }

// splitCommas is the comma-separated-list shape --labels takes, with blanks
// dropped, which is what Python's comprehension does.
func splitCommas(s string) []string {
	out := []string{}
	for _, part := range strings.Split(s, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// ---------- issue-edit ----------

func issueEditRegistration() registration {
	return registration{
		spec: Spec{
			Name: "edit",
			Args: []Arg{{Name: "key"}},
			Keys: []KeyArg{{Index: 0, Role: config.RoleIssues}},
			Flags: append(writeFlags(),
				Flag{Long: "--summary", Short: "-s", Kind: String},
				Flag{Long: "--description", Short: "-d", Kind: String, Body: true, Help: "'-' reads stdin"},
				Flag{Long: "--labels", Kind: String, Help: "comma-separated; REPLACES the whole list"},
				Flag{Long: "--add-label", Kind: StringSlice,
					Help: "add one label, keeping the rest; repeatable"},
				Flag{Long: "--remove-label", Kind: StringSlice,
					Help: "remove one label, keeping the rest; repeatable"},
				Flag{Long: "--field", Kind: StringSlice,
					Help: "<fieldId>=<value> for anything else, incl. custom fields; repeatable"}),
		},
		help:    "WRITE: change fields on an existing issue",
		writes:  scopeShared,
		group:   "issue",
		retired: []string{"issue-edit"},
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, "WRITE: change fields on an existing issue", runIssueEdit)
		},
	}
}

func runIssueEdit(env *Env, spec Spec, flags flagLookup, args []string) error {
	ctx := context.Background()
	addLabels, removeLabels := flags.Strings("add-label"), flags.Strings("remove-label")
	// Python distinguishes "not given" from "given empty" for -d and --labels,
	// which is how a description is cleared; argparse spells that a None
	// default and pflag spells it Changed().
	gaveDesc, gaveLabels := flags.Changed("description"), flags.Changed("labels")
	if flags.String("summary") == "" && !gaveDesc && !gaveLabels &&
		len(addLabels) == 0 && len(removeLabels) == 0 && len(flags.Strings("field")) == 0 {
		return fmt.Errorf("nothing to change. Give -s, -d, --labels, --add-label, --remove-label or --field")
	}
	desc := flags.String("description")
	if gaveDesc {
		var err error
		if desc, err = readMessage(env, desc); err != nil {
			return err
		}
	}

	key := args[0]
	// A tracker with no edit screen has nothing to coerce against, so it
	// takes the named flags straight. GitLab is the case: no custom fields
	// at all (read spec D6).
	if !pkgclient.KindHasCustomFields(env.settingSection(config.RoleIssues)) {
		return env.editByModel(ctx, flags, key, gaveDesc, desc, gaveLabels)
	}

	c, _, err := env.jiraClient()
	if err != nil {
		return err
	}
	meta, err := env.editMeta(ctx, c, key)
	if err != nil {
		return err
	}
	// An empty edit screen is how Jira says "you may not edit this issue";
	// without this, a --summary would still build a payload and come back a 403
	// from the PUT.
	if meta.len() == 0 {
		return fmt.Errorf("%s has no editable fields -- you are missing Edit Issues on it.", key)
	}
	payload := newOrdered()
	if v := flags.String("summary"); v != "" {
		payload.set("summary", v)
	}
	if gaveDesc {
		payload.set("description", desc)
	}
	if gaveLabels {
		payload.set("labels", splitCommas(flags.String("labels")))
	}
	if err := applyFields(meta, flags.Strings("field"), payload,
		"the edit screen for "+key); err != nil {
		return err
	}

	// Verb-based half of the same PUT: labels arrive as add/remove ops so a
	// partial change does not have to restate the list. Jira rejects a field
	// named in both halves, so --labels and --add-label/--remove-label cannot
	// be combined.
	type labelOp struct{ verb, val string }
	var ops []labelOp
	for _, x := range addLabels {
		ops = append(ops, labelOp{"add", x})
	}
	for _, x := range removeLabels {
		ops = append(ops, labelOp{"remove", x})
	}
	if len(ops) > 0 && payload.has("labels") {
		return fmt.Errorf("--labels replaces the whole list; use it or --add-label/--remove-label, not both")
	}
	if len(ops) > 0 && meta.get("labels") == nil {
		return fmt.Errorf("labels are not on the edit screen for %s", key)
	}

	f, err := env.jiraIssueSummary(ctx, c, key, "summary")
	if err != nil {
		return err
	}
	var changes []string
	for _, k := range payload.Keys() {
		changes = append(changes, fmt.Sprintf("%s: %s", k, render.Trunc(payloadChangeText(payload, k), 120)))
	}
	for _, op := range ops {
		changes = append(changes, fmt.Sprintf("labels %s %s", op.verb, op.val))
	}
	var block strings.Builder
	for _, c := range changes {
		fmt.Fprintf(&block, "    %s\n", c)
	}
	summary := fmt.Sprintf("  EDIT %s (%s)?\n%s  %s\n"+
		"  This changes a ticket the whole team can see.",
		key, str(f["summary"]), block.String(), env.jiraURL(key))
	approval, err := write.Confirm(env.gate(flags), summary)
	if err != nil {
		return err
	}

	intent := tracker.EditIntent{Fields: payload.Object}
	for _, op := range ops {
		if op.verb == "add" {
			intent.AddLabels = append(intent.AddLabels, op.val)
		} else {
			intent.RemoveLabels = append(intent.RemoveLabels, op.val)
		}
	}
	w, sender, _, err := env.issueWriter(config.RoleIssues, flags)
	if err != nil {
		return err
	}
	sender.approve(approval)
	res, err := w.Edit(ctx, key, intent)
	if err != nil || res == nil {
		return err
	}
	if handled, err := render.EmitRaw(env.Stdout, res, env.Opts.JSON); handled {
		return err
	}
	touched := append([]string{}, payload.Keys()...)
	if len(ops) > 0 {
		touched = append(touched, "labels")
	}
	fmt.Fprintf(env.Stdout, "\n  updated %s (%s)\n", key, strings.Join(touched, ", "))
	fmt.Fprintf(env.Stdout, "  %s\n", env.jiraURL(key))
	return nil
}

// payloadChangeText is the confirm block's rendering of one changed field: a
// string as itself, anything else as the JSON Python's json.dumps would print.
func payloadChangeText(payload *ordered, key string) string {
	raw, _ := payload.Raw(key)
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return write.PyJSON(json.RawMessage(raw))
}

// editByModel changes an issue on a tracker with no edit screen.
//
// Separate from the Jira path for the reason transitionByModel is separate:
// Jira reads the screen and coerces --field against each field's own schema,
// and a tracker without one has nothing to read. What the two share is the
// contract -- the same confirmation, gate and closing line.
func (e *Env) editByModel(ctx context.Context, flags flagLookup, key string, gaveDesc bool, desc string, gaveLabels bool) error {
	if len(flags.Strings("field")) > 0 {
		return fmt.Errorf("this tracker has no custom fields, so --field has nothing to set")
	}
	var in tracker.EditIntent
	var changes []string
	if v := flags.String("summary"); v != "" {
		in.Summary = &v
		changes = append(changes, "summary: "+render.Trunc(v, 120))
	}
	if gaveDesc {
		in.Description = &desc
		changes = append(changes, "description: "+render.Trunc(desc, 120))
	}
	if gaveLabels {
		// splitCommas on an empty string gives an empty slice, which is the
		// CLEAR that a non-nil pointer to it means -- the distinction the
		// intent carries because GitLab's PUT reads an empty value as
		// "clear" and an absent one as "leave alone" (write spec D8).
		l := splitCommas(flags.String("labels"))
		if l == nil {
			l = []string{}
		}
		in.Labels = &l
		changes = append(changes, "labels: "+strings.Join(l, ", "))
	}
	in.AddLabels = flags.Strings("add-label")
	in.RemoveLabels = flags.Strings("remove-label")
	for _, l := range in.AddLabels {
		changes = append(changes, "labels add "+l)
	}
	for _, l := range in.RemoveLabels {
		changes = append(changes, "labels remove "+l)
	}

	iss, err := e.issueForWrite(ctx, key)
	if err != nil {
		return err
	}
	var block strings.Builder
	for _, c := range changes {
		fmt.Fprintf(&block, "    %s\n", c)
	}
	summary := fmt.Sprintf("  EDIT %s (%s)?\n%s  %s\n"+
		"  This changes a ticket the whole team can see.", key, render.Line(iss.Summary), block.String(), e.jiraURL(key))
	approval, err := write.Confirm(e.gate(flags), summary)
	if err != nil {
		return err
	}
	w, sender, _, err := e.issueWriter(config.RoleIssues, flags)
	if err != nil {
		return err
	}
	sender.approve(approval)
	res, err := w.Edit(ctx, key, in)
	if err != nil || res == nil {
		return err
	}
	if handled, err := render.EmitRaw(e.Stdout, res, e.Opts.JSON); handled {
		return err
	}
	fmt.Fprintf(e.Stdout, "\n  updated %s\n", key)
	fmt.Fprintf(e.Stdout, "  %s\n", e.jiraURL(key))
	return nil
}
