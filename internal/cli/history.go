package cli

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// ---------- issue history ----------

// historyInlineWidth is the longest a move's sides may be and still print on
// one line together, as `field: from -> to`. Past it, or when either side has
// more than one line, each side gets lines of its own -- in full, because a
// history read for what was decided (a Solution, a description) is useless
// with the decision cut off at sixty characters (a real Solution field was
// 343).
const historyInlineWidth = 60

func issueHistoryRegistration() registration {
	const blurb = "an issue's history: assignments, status moves and edits, oldest first"
	return registration{
		spec:  Spec{Name: "history", Args: []Arg{{Name: "key"}}, Keys: []KeyArg{{Index: 0, Role: config.RoleIssues}}},
		help:  blurb,
		group: "issue",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, blurb, runIssueHistory)
		},
	}
}

// runIssueHistory is a read that marks nothing: a history is context for
// whoever asked, and opening the issue itself is what says it was read.
func runIssueHistory(env *Env, spec Spec, flags flagLookup, args []string) error {
	key := args[0]
	issues, src, err := env.issues(config.RoleIssues)
	if err != nil {
		return err
	}
	hr, ok := issues.(tracker.HistoryReader)
	if !ok {
		return fmt.Errorf("%s (%s) keeps no issue history antler can read", src.Name, src.Kind)
	}
	changes, total, err := hr.History(context.Background(), key)
	if err != nil {
		return err
	}
	if handled, err := emitModelOrRaw(env, issues, struct {
		Changes []tracker.Change `json:"changes"`
		// Total is the server's count, -1 when it did not say. Beside the
		// list rather than inferred from it, so a consumer can tell a
		// truncated history from a complete one.
		Total int `json:"total"`
	}{changes, total}); handled {
		return err
	}

	out, p := env.Stdout, env.painter()
	switch {
	case total < 0:
		fmt.Fprintf(out, "\n%s: %d change(s); the server did not say whether there are more\n\n", key, len(changes))
	default:
		fmt.Fprintf(out, "\n%s: %d of %d changes\n\n", key, len(changes), total)
	}
	for _, c := range changes {
		lines := historyLines(c)
		fmt.Fprintln(out, p.Paint(lines[0], "bold"))
		for _, line := range lines[1:] {
			fmt.Fprintln(out, line)
		}
	}
	return nil
}

// historyLines is one change as the command prints it: a header naming when
// and who, then its sentence, if it has one, and the fields it moved. The TUI's
// History row draws the same lines (tui.Options.HistoryLines), so the header
// is the first line and is the only one the caller styles. No value is ever
// cut: a long or multi-line one is printed whole, a line of output per line of
// value, and no returned line holds a line break of its own.
func historyLines(c tracker.Change) []string {
	lines := []string{fmt.Sprintf("%s  %s", historyStamp(c.When), person(c.Author.DisplayName))}
	for _, l := range historyValueLines(c.Text) {
		lines = append(lines, historyIndent("  ", l))
	}
	for _, it := range c.Items {
		lines = append(lines, historyItemLines(it)...)
	}
	return lines
}

// displayStampLayout is a stamp as a person reads it: to the minute, in their
// own zone. A history is read to learn the order things happened in and
// roughly when, and Jira's own stamp kept the server's zone while the cut
// dropped the offset that said which one it was.
const displayStampLayout = "2006-01-02 15:04"

// historyStampLayouts are the shapes a Change.When arrives in: Jira's numeric
// offset without a colon, and RFC 3339 -- GitHub's whole seconds and GitLab's
// milliseconds alike, since Go's parser takes a fraction it was not shown.
var historyStampLayouts = []string{"2006-01-02T15:04:05.000-0700", time.RFC3339}

func historyStamp(s string) string { return historyStampIn(s, time.Local) }

// historyStampIn is historyStamp in a given zone, which is what makes it
// gradable on a machine in any zone. A stamp no layout parses keeps the
// nineteen-character cut it always printed with, rather than failing the line.
func historyStampIn(s string, loc *time.Location) string {
	for _, layout := range historyStampLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.In(loc).Format(displayStampLayout)
		}
	}
	return clip(s, 19)
}

// displayStamp is an already-parsed time as a person reads it.
func displayStamp(t time.Time) string { return t.Local().Format(displayStampLayout) }

// historyPersonFields are the fields whose values are people, printed
// through person() like every other display name antler prints.
var historyPersonFields = map[string]bool{"assignee": true, "reporter": true}

// historyItemLines is one field's move: `field: from -> to` on one line when
// both sides are short and single-line, otherwise the field on a line of its
// own and each side under it in full,
//
//	Solution:
//	  from: (none)
//	  to:
//	    first line
//	    second line
//
// A side of one line stays beside its label; a side of several starts below
// it, so the value's own lines line up with each other.
func historyItemLines(it tracker.ChangeItem) []string {
	field := render.Line(it.Field)
	from, to := historyValueLines(it.From), historyValueLines(it.To)
	if historyPersonFields[strings.ToLower(it.Field)] {
		from, to = historyPerson(from), historyPerson(to)
	}
	if historyInline(from) && historyInline(to) {
		return []string{fmt.Sprintf("  %s: %s -> %s", field, historySide(from), historySide(to))}
	}
	lines := []string{"  " + field + ":"}
	for _, side := range []struct {
		label string
		value []string
	}{{"from", from}, {"to", to}} {
		if len(side.value) <= 1 {
			lines = append(lines, fmt.Sprintf("    %s: %s", side.label, historySide(side.value)))
			continue
		}
		lines = append(lines, "    "+side.label+":")
		for _, l := range side.value {
			lines = append(lines, historyIndent("      ", l))
		}
	}
	return lines
}

// historyIndent indents a value's line, and leaves a blank one blank.
func historyIndent(indent, l string) string {
	if l == "" {
		return ""
	}
	return indent + l
}

// historyInline is whether a side is short enough to share a line.
func historyInline(v []string) bool {
	return len(v) <= 1 && (len(v) == 0 || render.Width(v[0]) <= historyInlineWidth)
}

// historySide is a single-line side as printed, "(none)" when the field had
// no value on it.
func historySide(v []string) string {
	if len(v) == 0 {
		return "(none)"
	}
	return v[0]
}

func historyPerson(v []string) []string {
	if len(v) == 0 {
		return v
	}
	return []string{person(strings.Join(v, " "))}
}

// historyValueLines is a value split into the lines it holds, every one of
// them, with trailing space trimmed and the blank lines around it dropped;
// nil for a value that is empty or only space. It splits at every break
// render.Line would fold -- CR, LF, CRLF, U+2028, U+2029 -- so each line is
// safe to print as a line of its own. GitLab's sentence entries ("added 6
// commits" and the HTML list of them) come through here too, whole.
func historyValueLines(s string) []string {
	s = historyBreaks.Replace(strings.ReplaceAll(s, "\r\n", "\n"))
	var lines []string
	for _, l := range strings.Split(s, "\n") {
		lines = append(lines, strings.TrimRight(l, " \t"))
	}
	for len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
		lines = lines[1:]
	}
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

var historyBreaks = strings.NewReplacer("\r", "\n", "\u2028", "\n", "\u2029", "\n")

// ---------- pr commits ----------

func prCommitsRegistration() registration {
	const blurb = "the commits a pull request would merge, oldest first"
	return registration{
		spec: Spec{
			Name:  "commits",
			Args:  []Arg{{Name: "id"}},
			Keys:  []KeyArg{{Index: 0, Role: config.RoleCode, Hint: "repo"}},
			Flags: bbFlags(),
		},
		help:  blurb,
		group: "pr",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, blurb, runPRCommits)
		},
	}
}

func runPRCommits(env *Env, spec Spec, flags flagLookup, args []string) error {
	id := args[0]
	repoName, err := env.bbOneRepo(flags)
	if err != nil {
		return err
	}
	repo, err := env.codeRepoRefForRepo(flags, repoName)
	if err != nil {
		return err
	}
	c, src, err := env.code(config.RoleCode)
	if err != nil {
		return err
	}
	cl, ok := c.(forge.CommitLister)
	if !ok {
		return fmt.Errorf("%s (%s) lists no pull request commits antler can read", src.Name, src.Kind)
	}
	commits, more, err := cl.Commits(context.Background(), repo, id)
	if err != nil {
		return err
	}
	if handled, err := emitModelOrRaw(env, c, struct {
		Commits []forge.Commit `json:"commits"`
		// More is whether the server had a page after this one.
		More bool `json:"more"`
	}{commits, more}); handled {
		return err
	}

	out := env.Stdout
	fmt.Fprintf(out, "\n%d commit(s) on pull request %s, oldest first\n", len(commits), id)
	if more {
		fmt.Fprintln(out, "  (the server has more than one page; this is the page it answered with)")
	}
	fmt.Fprintln(out)
	for _, cm := range commits {
		who := cm.Author.DisplayName
		if who == "" {
			who = cm.Author.Name
		}
		subject, _, _ := strings.Cut(strings.TrimSpace(cm.Message), "\n")
		fmt.Fprintf(out, "  %s  %s  %s  %s\n", render.Line(cm.Display), cm.When.UTC().Format("2006-01-02 15:04"),
			person(who), render.Line(render.Fit(strings.TrimSpace(subject), 72)))
	}
	return nil
}
