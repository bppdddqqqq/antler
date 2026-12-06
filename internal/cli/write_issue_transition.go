package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/internal/write"
	pkgclient "github.com/bppdddqqqq/antler/pkg/client"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

func issueTransitionRegistration() registration {
	return registration{
		spec: Spec{
			Name: "transition",
			Args: []Arg{{Name: "key"}, {Name: "to", Nargs: "?",
				Help: "transition or target status name"}},
			Keys: []KeyArg{{Index: 0, Role: config.RoleIssues}},
			Flags: append(writeFlags(),
				Flag{Long: "--resolution", Kind: String,
					Help: "resolution name, when the transition needs one"},
				Flag{Long: "--comment", Short: "-c", Kind: String,
					Help: "comment to add as part of the transition"},
				Flag{Long: "--field", Kind: StringSlice, Help: "<fieldId>=<value>; repeatable"}),
		},
		help:   "WRITE: move an issue through its workflow (no target = list options)",
		writes: scopeShared,
		// No target is the listing runIssueTransition prints, a read.
		writesFromArgs: 2,
		group:          "issue",
		// "issue-transition" is this command's retired flat name and gets the
		// usual hidden top-level twin (see newRoot's children loop). "move"
		// is different in kind, not just in name: in the Python implementation it was never
		// its own subparser, only aliases=["move"] on "issue-transition"
		// itself, so "antler move --help" has always printed "usage: antler
		// issue-transition ...", not "antler move ...". Deriving only
		// "issue-"+verb (the rule every other grouped command follows) would
		// have dropped "move" from existence entirely -- "antler issue move"
		// exists, "antler move" silently does not. So it goes in `aliases`,
		// which newRoot hangs on the twin `retired` builds: a genuine cobra
		// alias rather than a command of its own, reproducing argparse's own
		// behaviour of one usage line and two names that resolve to it. This
		// is the only registration in the tree that needs both fields, and
		// the reason they are two fields.
		retired: []string{"issue-transition"},
		aliases: []string{"move"},
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, "WRITE: move an issue through its workflow (no target = list options)",
				runIssueTransition)
		},
	}
}

// listIssueTransitions is the moves an issue can make from where it is, and
// what each requires: the read both `issue transitions <KEY>` and `issue
// transition <KEY>` with no target print, so the two cannot drift apart.
func listIssueTransitions(env *Env, key string) error {
	ctx := context.Background()
	out := env.Stdout
	issues, _, err := env.issues(config.RoleIssues)
	if err != nil {
		return err
	}
	trans, err := issues.Transitions(ctx, key)
	if err != nil {
		return err
	}
	if len(trans) == 0 {
		return fmt.Errorf("no transitions available on %s (check your permissions or its status)", key)
	}

	// Same split runIssue and runComments make: --json-raw hands back the
	// transitions array this command has always printed, read off the
	// adapter's LastRaw(); plain --json emits the normalised model.
	if handled, err := emitModelOrRaw(env, issues, trans); handled {
		return err
	}

	// The issue's own summary and status are a read like any other and
	// go through the adapter too: this is the header the listing prints,
	// not part of a transition's write. Two fields is what it needs, so it
	// asks a source that can narrow for exactly those and falls back to
	// the full Issue on one that cannot -- the same pair notif's
	// watched-issue refresh makes, for the same reason (see
	// narrowIssueReader).
	cur, err := issueHeader(ctx, issues, key)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "\n%s  %s\n", key, render.Line(cur.Summary))
	fmt.Fprintf(out, "  now: %s\n\n", cur.Status)
	for _, t := range trans {
		requires := ""
		if req := t.Requires(); len(req) > 0 {
			requires = "  requires: " + strings.Join(req, ", ")
		}
		fmt.Fprintf(out, "  %-30s -> %-20s%s\n", t.Name, t.ToName, requires)
	}
	fmt.Fprintf(out, "\n  move with:  antler issue transition %s \"<name>\"\n", key)
	return nil
}

// issueTransitionsRegistration is the listing as a read command of its own.
// The write's no-target form stays (it is how the listing was always spelt),
// but a read cannot be told apart from a write by its name alone: the queue,
// the guard and the MCP server all key on the command, so as only that form
// the listing had no read tool and was queued for approval.
func issueTransitionsRegistration() registration {
	const blurb = "list the moves an issue can make from its status, and what each requires"
	return registration{
		spec:  Spec{Name: "transitions", Args: []Arg{{Name: "key"}}, Keys: []KeyArg{{Index: 0, Role: config.RoleIssues}}},
		help:  blurb,
		group: "issue",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, blurb, func(env *Env, _ Spec, _ flagLookup, args []string) error {
				return listIssueTransitions(env, args[0])
			})
		},
	}
}

func runIssueTransition(env *Env, spec Spec, flags flagLookup, args []string) error {
	ctx := context.Background()
	out := env.Stdout
	key := args[0]
	to := ""
	if len(args) > 1 {
		to = args[1]
	}

	// The no-target listing is a read and goes through the adapter.
	// Executing a transition (to != "") still builds and sends its own
	// request below: applying --resolution and --field needs each field's
	// full schema and allowedValues, coerced in the server's own key order,
	// which tracker.Transition deliberately does not carry -- see its
	// Requires field's own doc comment for why the listing needs only the
	// ids and the write needs the whole screen.
	if to == "" {
		return listIssueTransitions(env, key)
	}

	// A tracker with no field screen cannot be asked for one, so it picks
	// its move from the model instead of from a raw transitions payload.
	// GitLab is the case: two moves, no ids, no screen (read spec D3).
	if !pkgclient.KindHasCustomFields(env.settingSection(config.RoleIssues)) {
		return env.transitionByModel(ctx, flags, key, to)
	}

	c, _, err := env.jiraClient()
	if err != nil {
		return err
	}

	// The transitions are kept raw as well as parsed: matching `to` against
	// each transition's own fields, and coercing --field/--resolution against
	// its schema, both need the server's key order and full field metadata --
	// the adapter's Transitions model carries neither, on purpose (see its
	// own doc comment above).
	raw, _, err := c.JSONRaw(ctx, "/rest/api/2/issue/"+key+"/transitions",
		urlValues("expand", "transitions.fields"), nil)
	if err != nil {
		return err
	}
	field, err := rawField(raw, "transitions")
	if err != nil {
		return err
	}
	trans, err := decodeRawList(field)
	if err != nil {
		return err
	}
	if trans.Len() == 0 {
		return fmt.Errorf("no transitions available on %s (check your permissions or its status)", key)
	}

	picked := -1
	names := make([]string, 0, trans.Len())
	for i := 0; i < trans.Len(); i++ {
		t := trans.at(i)
		names = append(names, str(t["name"]))
		if picked < 0 && (strings.EqualFold(str(t["name"]), to) ||
			strings.EqualFold(nameOf(t["to"], "name"), to)) {
			picked = i
		}
	}
	if picked < 0 {
		return fmt.Errorf("no transition %s from %s's current status.\n  Available: %s",
			pyRepr(to), key, strings.Join(names, ", "))
	}
	t := trans.at(picked)
	fieldsRaw, err := rawField(trans.Raw[picked], "fields")
	if err != nil {
		return err
	}
	meta, err := fieldMetaFromFieldsObject(normaliseFieldsObject(fieldsRaw))
	if err != nil {
		return err
	}

	payload := newOrdered()
	if res := flags.String("resolution"); res != "" {
		spec := meta.get("resolution")
		if spec == nil {
			return fmt.Errorf("this transition takes no resolution")
		}
		v, err := coerce(spec, res)
		if err != nil {
			return err
		}
		payload.set("resolution", v)
	}
	// --comment is posted in the same request's `update` block below; it is not
	// a transition field, so it never reaches the payload or the missing check.
	comment := flags.String("comment")
	if err := applyFields(meta, flags.Strings("field"), payload,
		fmt.Sprintf("transition %s", pyRepr(str(t["name"])))); err != nil {
		return err
	}
	if err := reportMissing(env, meta, payload,
		fmt.Sprintf("transition %s via %s", key, pyRepr(str(t["name"])))); err != nil {
		return err
	}

	withComment := ""
	if comment != "" {
		withComment = "\n    with comment: " + render.Trunc(comment, 120)
	}
	summary := fmt.Sprintf("  TRANSITION %s via %s -> %s?\n    %s%s",
		key, pyRepr(str(t["name"])), nameOf(t["to"], "name"), env.jiraURL(key), withComment)
	approval, err := write.Confirm(env.gate(flags), summary)
	if err != nil {
		return err
	}

	w, sender, _, err := env.issueWriter(config.RoleIssues, flags)
	if err != nil {
		return err
	}
	sender.approve(approval)
	res, err := w.Transition(ctx, key, tracker.TransitionIntent{
		ID: str(t["id"]), To: nameOf(t["to"], "name"),
		Comment: comment, Fields: payload.Object,
	})
	if err != nil {
		return validatorHint(err, meta, payload, key, str(t["name"]), givenTransitionFlags(flags))
	}
	if res == nil {
		return nil
	}
	if handled, err := emitWriteAfter(env, sender, func() (any, error) {
		return env.issueForWrite(ctx, key)
	}); handled {
		return err
	}
	var now map[string]any
	if _, _, err := c.JSONRaw(ctx, "/rest/api/2/issue/"+key,
		urlValues("fields", "status"), &now); err != nil {
		return err
	}
	f, _ := now["fields"].(map[string]any)
	fmt.Fprintf(out, "\n  %s is now %s\n", key, nameOf(f["status"], "name"))
	fmt.Fprintf(out, "  %s\n", env.jiraURL(key))
	return nil
}

// normaliseFieldsObject turns a missing `fields` into an empty object.
// rawField answers "[]" for an absent key, which is right for the arrays it was
// written for and not for a screen.
func normaliseFieldsObject(raw []byte) []byte {
	if s := strings.TrimSpace(string(raw)); s == "" || s == "[]" || s == "null" {
		return []byte("{}")
	}
	return raw
}

// transitionByModel moves an issue on a tracker whose transitions carry no
// screen.
//
// Separate from the Jira path rather than branching inside it, because the
// two share almost nothing: Jira reads the transitions raw to get each move's
// own field metadata and coerces --field and --resolution against it, and a
// tracker without a screen has none of that to read. Forcing one function to
// do both would mean a raw payload shape that only one of them ever has.
//
// What the two DO share is the contract: same confirmation, same gate, same
// closing line -- which is the part a person sees and the part that must not
// differ by kind.
func (e *Env) transitionByModel(ctx context.Context, flags flagLookup, key, to string) error {
	if len(flags.Strings("field")) > 0 || flags.String("resolution") != "" {
		return fmt.Errorf("this tracker's transitions carry no screen, so --field and --resolution have nothing to apply to")
	}
	issues, _, err := e.issues(config.RoleIssues)
	if err != nil {
		return err
	}
	moves, err := issues.Transitions(ctx, key)
	if err != nil {
		return err
	}
	var picked *tracker.Transition
	names := make([]string, 0, len(moves))
	for i := range moves {
		names = append(names, moves[i].Name)
		if strings.EqualFold(moves[i].Name, to) || strings.EqualFold(moves[i].ToName, to) {
			picked = &moves[i]
		}
	}
	if picked == nil {
		return fmt.Errorf("no transition %s from %s's current status.\n  Available: %s",
			pyRepr(to), key, strings.Join(names, ", "))
	}

	comment := flags.String("comment")
	withComment := ""
	if comment != "" {
		withComment = "\n    with comment: " + render.Trunc(comment, 120)
	}
	summary := fmt.Sprintf("  TRANSITION %s via %s -> %s?\n    %s%s",
		key, pyRepr(picked.Name), picked.ToName, e.jiraURL(key), withComment)
	approval, err := write.Confirm(e.gate(flags), summary)
	if err != nil {
		return err
	}
	w, sender, _, err := e.issueWriter(config.RoleIssues, flags)
	if err != nil {
		return err
	}
	sender.approve(approval)
	res, err := w.Transition(ctx, key, tracker.TransitionIntent{
		ID: picked.ID, To: picked.ToName, Comment: comment,
	})
	if err != nil || res == nil {
		return err
	}
	now, err := e.issueForWrite(ctx, key)
	if err != nil {
		return err
	}
	if handled, err := emitWriteAfter(e, sender, func() (any, error) { return now, nil }); handled {
		return err
	}
	fmt.Fprintf(e.Stdout, "\n  %s is now %s\n", key, now.Status)
	fmt.Fprintf(e.Stdout, "  %s\n", e.jiraURL(key))
	return nil
}

// validatorHint adds the way forward to a transition Jira refused for a
// field. A workflow validator can demand a field the transition screen marks
// optional, so the missing check above cannot see it coming: the server's
// 400 is the first anyone hears of it, keyed by field id. Each id is named
// from the screen and given the exact --field retry; an id the screen does
// not carry is said to be off it, because --field would refuse it too.
//
// given is every flag the refused call was run with, and the retry repeats
// them ahead of the new --field values: a retry that kept only the missing
// fields would drop the comment and the values already supplied, and say
// nothing about it.
func validatorHint(err error, meta *fieldMeta, sent *ordered, key, transition string, given []string) error {
	var se *transport.StatusError
	if !errors.As(err, &se) || se.Code != 400 {
		return err
	}
	var body struct {
		Errors map[string]string `json:"errors"`
	}
	if json.Unmarshal([]byte(se.Body), &body) != nil || len(body.Errors) == 0 {
		return err
	}
	ids := make([]string, 0, len(body.Errors))
	for id := range body.Errors {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var retry, off, refused []string
	for _, id := range ids {
		spec := meta.get(id)
		if spec == nil {
			off = append(off, render.Line(id))
			continue
		}
		name := str(spec["name"])
		if name == "" {
			name = id
		}
		// A field that was sent and still named is a value the server
		// refused, not a field nobody knew to send.
		if sent.has(id) {
			refused = append(refused, render.Line(name))
			continue
		}
		retry = append(retry, "--field "+shellArg(render.Line(name)+"=<value>"))
	}
	var b strings.Builder
	b.WriteString(err.Error())
	for _, name := range refused {
		fmt.Fprintf(&b, "\n  Jira refused the value given for %s.", name)
	}
	if len(retry) > 0 || len(off) > 0 {
		b.WriteString("\n  the workflow demands fields this transition's screen did not mark required.")
	}
	if len(retry) > 0 {
		fmt.Fprintf(&b, "\n  retry with:  antler issue transition %s %s %s", key, shellArg(transition),
			strings.Join(append(append([]string{}, given...), retry...), " "))
	}
	for _, id := range off {
		fmt.Fprintf(&b, "\n  %s is not on this transition's screen, so --field cannot set it here; try setting it with antler issue edit %s first", id, key)
	}
	return &hintedError{text: b.String(), err: err}
}

// givenTransitionFlags is the transition's own flags as they were given,
// quoted for the retry line validatorHint prints.
func givenTransitionFlags(flags flagLookup) []string {
	var given []string
	if res := flags.String("resolution"); res != "" {
		given = append(given, "--resolution "+shellArg(res))
	}
	if c := flags.String("comment"); c != "" {
		given = append(given, "-c "+shellArg(c))
	}
	for _, f := range flags.Strings("field") {
		given = append(given, "--field "+shellArg(f))
	}
	return given
}

// shellArg quotes one argument of a command printed for pasting into a
// shell. Double quotes are kept where they are inert, so the usual line reads
// as before; a value holding anything a shell expands inside double quotes is
// single-quoted instead, because a retry that ran the comment's `$(...)` or
// dropped its `$HOME` would not be the exact retry it claims to be.
func shellArg(s string) string {
	if !strings.ContainsAny(s, "$`\\\"!") {
		return `"` + s + `"`
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
