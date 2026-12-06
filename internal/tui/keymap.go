package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/markup"
	"github.com/bppdddqqqq/antler/pkg/wiki"
)

// The keymap is two tables and nothing else: navEntries and actions. Every
// other function in this file reads one of them -- navFor, actionFor,
// ActionTemplates and helpText -- so a key is written down once and the help
// cannot describe a build other than this one.
//
// The letters are gh-dash's wherever the two tools do the same thing (#125):
// muscle memory across them is the reason, and six bindings moved to get it --
// approve a->v, assign A->a, decline D->x, ready-for-review P->W, and, with
// no gh-dash counterpart to take, needs-work x->X and range-select v->V.
//
// `h` and `l` are gh-dash's previous and next section, and since the
// dashboard landed (#122) they are that here too. Until then they were aliases
// for back and drill-in, kept so they were not unbound for nothing; those two
// keep Esc/<- and Enter/->, so nobody loses a way to move. Off the dashboard
// h and l say where sections are rather than going silent.
//
// `0` is the system menu. gh-dash has no menu to open -- its views are the
// sections -- so this is not a gh-dash letter but the one digit beside the
// 1/2/3 that already open each system's menu, and it resets the stack the
// same way they do. It collides with nothing gh-dash binds.
//
// `p` is gh-dash's preview toggle and is that here (#126): it hides the detail
// pane and gives the list the whole width. `P` is deliberately claimed by
// NOTHING. gh-dash's `P` moves the preview to the bottom, which is a second
// layout rather than a toggle and out of #126's scope -- binding the letter to
// something else meanwhile would take it from that feature for good.

// The help's sections, in the order `?` prints them.
//
// A key whose Group is not in helpSections prints NOWHERE. That is a defect
// rather than a way to hide a key, and TestTheHelpListsEveryKeyTheTablesDefine
// fails the build on it -- which is the whole reason this list is separate
// from the tables rather than derived from them.
const (
	helpMoving        = "Moving around"
	helpFinding       = "Finding things"
	helpScreen        = "This screen"
	helpWritingPR     = "Writing (pull requests)"
	helpWritingIssues = "Writing (issues)"
)

var helpSections = []string{helpMoving, helpFinding, helpScreen, helpWritingPR, helpWritingIssues}

// navEntry is one navigation key: every keystroke that triggers it, the action
// name handleKey switches on, where `?` files it, and what `?` says about it.
//
// bubbletea hands a tea.KeyMsg rather than curses' integer, so the aliases the
// Python listed numerically (10 and 13 for Enter, 27 for Esc) are named here.
//
// Help is not decoration: it is the help text itself. An entry added without
// one renders a row with no description, which
// TestEveryKeyInTheTablesSaysWhatItDoes refuses.
type navEntry struct {
	Keys  []string
	Name  string
	Group string
	Help  string
}

var navEntries = []navEntry{
	{Keys: []string{"j", "down"}, Name: "down", Group: helpMoving, Help: "move down"},
	{Keys: []string{"k", "up"}, Name: "up", Group: helpMoving, Help: "move up"},
	{Keys: []string{"enter", "right"}, Name: "enter", Group: helpMoving, Help: "drill in"},
	{Keys: []string{"d"}, Name: "diff", Group: helpMoving, Help: "the diff of a PR"},
	{Keys: []string{"esc", "left"}, Name: "back", Group: helpMoving, Help: "back one screen"},
	{Keys: []string{"h"}, Name: "prev-section", Group: helpMoving, Help: "previous section"},
	{Keys: []string{"l"}, Name: "next-section", Group: helpMoving, Help: "next section"},
	{Keys: []string{"g"}, Name: "top", Group: helpMoving, Help: "top of the list"},
	{Keys: []string{"G"}, Name: "bottom", Group: helpMoving, Help: "bottom of the list"},
	{Keys: []string{"ctrl+d"}, Name: "halfdown", Group: helpMoving, Help: "half page down"},
	{Keys: []string{"ctrl+u"}, Name: "halfup", Group: helpMoving, Help: "half page up"},
	{Keys: []string{"tab"}, Name: "tab", Group: helpMoving, Help: "switch pane or widget"},
	{Keys: []string{"shift+tab"}, Name: "backtab", Group: helpMoving, Help: "previous pane or widget"},
	{Keys: []string{"0"}, Name: "menu", Group: helpMoving, Help: "the system menu"},
	{Keys: []string{"1"}, Name: "jira", Group: helpMoving, Help: "Issues"},
	{Keys: []string{"2"}, Name: "bitbucket", Group: helpMoving, Help: "the code host"},
	{Keys: []string{"3"}, Name: "confluence", Group: helpMoving, Help: "the wiki"},

	{Keys: []string{"/"}, Name: "search", Group: helpFinding, Help: "search list or pane"},
	{Keys: []string{"n"}, Name: "next", Group: helpFinding, Help: "next match"},
	{Keys: []string{"N"}, Name: "prev", Group: helpFinding, Help: "previous match"},
	{Keys: []string{"f"}, Name: "assignee", Group: helpFinding, Help: "pick an assignee"},
	{Keys: []string{"F"}, Name: "quick-filter", Group: helpFinding, Help: "a board's quick filter"},

	{Keys: []string{"r"}, Name: "refresh", Group: helpScreen, Help: "refresh this screen"},
	{Keys: []string{"R"}, Name: "refresh-all", Group: helpScreen, Help: "refresh everything"},
	{Keys: []string{"s"}, Name: "state", Group: helpScreen, Help: "next PR state or sort"},
	{Keys: []string{"o"}, Name: "open", Group: helpScreen, Help: "open in a browser"},
	{Keys: []string{"y"}, Name: "yank", Group: helpScreen, Help: "copy the row's antler command"},
	{Keys: []string{"Y"}, Name: "yank-url", Group: helpScreen, Help: "copy the row's URL"},
	{Keys: []string{"i"}, Name: "yank-id", Group: helpScreen, Help: "copy the row's PR number or key"},
	{Keys: []string{"V"}, Name: "range", Group: helpScreen, Help: "range-select diff lines"},
	{Keys: []string{"p"}, Name: "preview", Group: helpScreen, Help: "hide or show the detail"},
	{Keys: []string{"b"}, Name: "board-view", Group: helpScreen, Help: "board: columns or list"},
	{Keys: []string{"?"}, Name: "help", Group: helpScreen, Help: "this help"},
	{Keys: []string{"!"}, Name: "error", Group: helpScreen, Help: "the last error, in full"},
	{Keys: []string{"q"}, Name: "quit", Group: helpScreen, Help: "quit"},
}

// navFor maps a keystroke to a navigation action name, or "" when the key is
// not a navigation key.
//
// A scan rather than a map built in an init: two dozen entries, once per
// keystroke, and it keeps the table the only thing to read when asking what a
// key does. A duplicate keystroke would resolve to whichever entry came
// first, which is why TestNoKeystrokeIsClaimedTwice exists rather than a
// panic -- this package must not take the terminal down over a table.
func navFor(msg tea.KeyMsg) string {
	k := msg.String()
	for _, e := range navEntries {
		for _, alias := range e.Keys {
			if alias == k {
				return e.Name
			}
		}
	}
	return ""
}

// action is a write key: which keystroke, what it does, the antler command it is
// equivalent to, and what `?` says about it.
type action struct {
	Key  string
	Name string
	// Template is what an unwired key hands the user to run themselves, so a
	// wrong one is the feature breaking rather than a cosmetic slip.
	Template string
	Group    string
	Help     string
	// Rowless marks a write that is not about the row under the cursor: it
	// names nothing on it, so it takes the SCREEN's organisation, whatever
	// organisation the row was read from -- the acting one on the
	// notifications tab, whose rows mix organisations and whose screen is
	// the acting one's (D3: the primary takes every write no ref or --for
	// names), and the `from` one on a `from` tab. handleAction resolves its
	// Options from the screen, not the row.
	//
	// `C` is not one, though it creates: its template fills {repo} and
	// {branch} from the row, so the row decides where it goes.
	Rowless bool
	// Read marks a key whose command writes nothing: `t`, which hands over
	// `antler issue transition <KEY>` with no target, the form that lists
	// the moves. It is in this table for the template, but the help lists
	// it with the reads, --read-only does not refuse it, and the hint does
	// not call it a write (readHint). It used to sit under "Writing
	// (issues)" while doing nothing but hand over a read (G-P4).
	Read bool
}

// isRowless reports whether the write named name is Rowless in the table.
func isRowless(name string) bool {
	for _, a := range actions {
		if a.Name == name {
			return a.Rowless
		}
	}
	return false
}

// actions is every write key.
//
// `t` is deliberately registered-but-inert: no screen returns anything for it,
// so it always falls through to the write hint, same as any key pressed where
// the row cannot fill its template. Keeping it in this table rather than
// adding it once it is wired is what stops the keymap being reshuffled later:
// wiring it up will change a dispatcher's onAction, not this table. It is
// LISTED in `?` now, where the hand-written help left it out -- a generated
// help lists what the table holds, and "press it and you are handed the
// command that lists the moves" is a true thing to say about it.
//
// The names are the GROUPED ones -- `antler pr approve`, not `antler pr-approve`.
// The Python TUI spelled them flat under a comment saying antler's verbs are
// "hyphenated and flat, never nested", which was true when it was written and
// stopped being true at issue #33. The flat names still resolve as hidden
// top-level twins, so the old spelling would still run; it is just no longer
// what anything advertises, and a hint that teaches a retired name teaches the
// wrong one.
//
// It is a slice rather than a map because `?` prints it in this order and a
// map has none. actionFor scans it, for the same reason navFor scans its own.
var actions = []action{
	{Key: "v", Name: "approve", Template: "antler pr approve {id} --repo {repo}",
		Group: helpWritingPR, Help: "approve"},
	{Key: "X", Name: "needs-work", Template: "antler pr needs-work {id} --repo {repo}",
		Group: helpWritingPR, Help: "needs work"},
	{Key: "u", Name: "unapprove", Template: "antler pr unapprove {id} --repo {repo}",
		Group: helpWritingPR, Help: "withdraw your review"},
	{Key: "c", Name: "comment", Template: `antler pr comment {id} --repo {repo} -m "..."`,
		Group: helpWritingPR, Help: "comment or reply"},
	{Key: "e", Name: "edit", Template: "antler pr edit {id} --repo {repo} -d -",
		Group: helpWritingPR, Help: "edit title and body"},
	{Key: "m", Name: "merge", Template: "antler pr merge {id} --repo {repo}",
		Group: helpWritingPR, Help: "merge"},
	{Key: "W", Name: "publish", Template: "antler pr edit {id} --repo {repo} --ready",
		Group: helpWritingPR, Help: "mark a draft ready"},
	{Key: "x", Name: "decline", Template: "antler pr decline {id} --repo {repo}",
		Group: helpWritingPR, Help: "decline"},
	{Key: "C", Name: "create", Template: "antler pr create --repo {repo} --from {branch}",
		Group: helpWritingPR, Help: "create from a branch"},
	{Key: "I", Name: "create-issue", Template: `antler issue create -s "..."`,
		Group: helpWritingIssues, Help: "create an issue", Rowless: true},
	{Key: "a", Name: "assign", Template: "antler issue assign {key} --me",
		Group: helpWritingIssues, Help: "assign to yourself"},
	// No target argument: `antler issue transition <KEY>` alone lists the moves
	// the ticket can make and what each one requires, and writes nothing.
	// That is the right thing to hand someone -- they need to see the options
	// before they can name one. So it is listed with the reads (Read): the
	// smaller change that stays honest, where performing a transition from
	// here would be a picker, a field form and a gate of their own.
	{Key: "t", Name: "transition", Template: "antler issue transition {key}",
		Group: helpScreen, Help: "the command listing an issue's moves", Read: true},
}

// ActionTemplates is the write keys' equivalent antler commands, keyed by
// keystroke.
//
// Exported for one caller: internal/cli's test that every template names a
// command the binary actually has. That test cannot live here -- newRoot is
// unexported in internal/cli, and internal/cli imports this package, so
// importing it back would be a cycle. Reading the table from the package that
// owns the command tree is the direction that works; duplicating the tree here
// is the failure this whole port exists to avoid.
//
// It is keyed by keystroke and the caller grades the VALUES, so moving a
// letter changes which key a failure names and nothing else.
func ActionTemplates() map[string]string {
	out := make(map[string]string, len(actions))
	for _, a := range actions {
		out[a.Key] = a.Template
	}
	return out
}

// actionFor maps a keystroke to a write action, or nil.
func actionFor(msg tea.KeyMsg) *action {
	k := msg.String()
	for i := range actions {
		if actions[i].Key == k {
			a := actions[i]
			return &a
		}
	}
	return nil
}

// writeHint is shown when a write key resolves to a real antler command -- the
// row has the fields its template needs -- but the current screen or row does
// not actually offer that write.
//
// The prefix and suffix are derived from this one constant rather than
// duplicated, so yank (which strips them back off before copying) cannot drift
// out of sync with the wording.
const writeHint = "no write here:  %s      [y to copy]"

// readHint hands over a Read key's command: a read, so neither "no write
// here" nor --read-only's refusal is true of it. A constant for yank's reason.
const readHint = "list them with:  %s      [y to copy]"

// readOnlyHint is beginWrite's defence-in-depth refusal. handleAction's own
// guard is what a keystroke actually hits; a caller reaching beginWrite
// directly gets this. Same reasoning as writeHint: a named constant, not a
// literal, so yank cannot drift.
const readOnlyHint = "read-only:  %s"

// commandFor renders an action's equivalent antler command, or "" if the row
// cannot fill it.
//
// "" means this action does not apply to this row -- the honest answer for `t`
// on a pull request or `m` on a Jira issue, and what the caller turns into
// "not available here".
func commandFor(a *action, fields map[string]string) string {
	if a == nil || a.Template == "" {
		return ""
	}
	out := a.Template
	for _, placeholder := range templatePlaceholders(a.Template) {
		v, ok := fields[placeholder]
		if !ok || v == "" {
			return ""
		}
		out = strings.ReplaceAll(out, "{"+placeholder+"}", v)
	}
	return out
}

// templatePlaceholders is the {name} slots in a template, in order.
func templatePlaceholders(tpl string) []string {
	var out []string
	rest := tpl
	for {
		open := strings.Index(rest, "{")
		if open < 0 {
			return out
		}
		close := strings.Index(rest[open:], "}")
		if close < 0 {
			return out
		}
		out = append(out, rest[open+1:open+close])
		rest = rest[open+close+1:]
	}
}

const (
	// helpIndent is what marks a KEY ROW in the generated help. Prose starts
	// at column 0, so the two are told apart by this alone -- and the test
	// that reads the keys back out uses this same constant, which is what
	// stops it grading a layout it guessed at rather than the one helpRow
	// writes.
	helpIndent = "  "
	// helpKeyWidth is the key column: "enter right" is exactly 11 runes
	// since `l` went to the dashboard (#122); a longer list skips helpRow's
	// padding (pad <= 0), so its description would start later than every
	// other row's. A row too long for the pane -- at 80 columns the help is
	// read in 38 cells -- no longer re-flows whole, which collapsed its
	// padding ("V range-select diff lines"): its description continues under
	// its own column (helpRows).
	helpKeyWidth = 11
)

// helpFooter is the part of `?` that is not a key. Each paragraph is one long
// line and the pane wraps it, rather than being wrapped here to a width the
// pane may not have.
//
// Do NOT indent a continuation line here: TestTheHelpListsEveryKeyTheTables
// Define reads any line starting with helpIndent as a key row (that is the
// only thing telling a key row from prose), so an indented line would be
// misread as a keystroke and fail with "the help names key ..." -- a message
// that gives no hint the cause was a footer line rather than a table entry.
const helpFooter = `Every write says what it will do before it sends anything, and r there shows the exact request antler would send: y to confirm, or type yes for a merge, %s or create. Esc or Ctrl+C cancels.
antler tui --read-only turns all of it off.`

// helpText is `?` in this package's own words: helpTextFor with no code host
// and no wiki.
func helpText() string { return helpTextFor(nil, nil) }

// helpTextFor is `?`, generated from the two tables above, in the words of
// the code host and the wiki the screen it is opened from reads.
//
// It was a const listing the keys by hand, and nothing asserted it listed them
// all: a key added, removed or moved left the help silently wrong, which is
// half of issue #125. It is derived now for the same reason ActionTemplates
// and the writeHint constants are -- this package's standing answer to a fact
// otherwise kept twice.
//
// The sources' words are the only thing that varies (G-P5): `2` is the
// host's name, `3` the wiki's, `x` the host's own verb, and a key it cannot
// honour still has its row -- the help lists every key the tables hold --
// saying it is not on this host, since pressing it there is refused
// (hostCannot).
func helpTextFor(code forge.Code, w wiki.Wiki) string {
	words := hostWords(code)
	var b strings.Builder
	b.WriteString(helpLead + "\n\n")
	for i, section := range helpSections {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString(section + ":\n")
		for _, e := range navEntries {
			if e.Group == section {
				what := e.Help
				switch e.Name {
				case "bitbucket":
					what = words.Product
				case "confluence":
					what = wikiWord(w)
				}
				b.WriteString(helpRow(e.Keys, what))
			}
		}
		for _, a := range actions {
			if a.Group == section {
				what := a.Help
				if a.Name == "decline" {
					what = words.Decline
				}
				if hostCannot(code, a.Name) != "" {
					what += " -- not on " + words.Product
				}
				b.WriteString(helpRow([]string{a.Key}, what))
			}
		}
	}
	b.WriteString("\n" + fmt.Sprintf(helpFooter, words.Decline) + "\n")
	return b.String()
}

// helpLead is what `?` says before the keys: how to leave it, the one
// pairing a newcomer is most likely to guess wrong (R-O6) -- h and l are the
// sections here, as in gh-dash, and not vim's left and right; the arrows keep
// that meaning, as back and in -- and what the tab row's marks mean. Not
// indented, so the key-row test does not read it as keys.
const helpLead = `? or Esc closes this help, and q quits. h and l switch sections (the tabs); ← and → go back and in, as Esc and Enter do; j and k, or ↓ and ↑, move.
On the tab row (2) is a count, (2!) one kept from before a refresh that failed, … not fetched yet and (!) a failure; ‹ and › say there are more tabs that way.`

// helpRows is the help as its pane draws it: one row per line, a key row
// continuing under its description (markup.Row.Hang) rather than re-flowing
// whole from its indent, and every other line prose. The text stays the one
// answer to what the help says (helpTextFor); this only says where a long
// line goes on.
func helpRows(text string) []markup.Row {
	lines := strings.Split(text, "\n")
	rows := make([]markup.Row, 0, len(lines))
	for _, line := range lines {
		rows = append(rows, markup.Row{Text: line, Hang: helpRowHang(line)})
	}
	return rows
}

// helpRowHang is where a key row's description starts, the column helpRow
// pads the keys to: past the first gap of two spaces, since the keys within
// a row are one space apart. 0 for a line that is not a key row -- one not
// starting with helpIndent, the mark the help's own key-row test reads.
func helpRowHang(line string) int {
	rest, ok := strings.CutPrefix(line, helpIndent)
	if !ok || rest == "" || rest[0] == ' ' {
		return 0
	}
	gap := strings.Index(rest, "  ")
	if gap < 0 {
		return 0
	}
	what := strings.TrimLeft(rest[gap:], " ")
	return render.Width(line[:len(line)-len(what)])
}

// helpRow is one key's line: the indent that marks it as a key row, the
// keystrokes in a fixed column, then what the key does.
func helpRow(keys []string, what string) string {
	col := strings.Join(keys, " ")
	if pad := helpKeyWidth - len([]rune(col)); pad > 0 {
		col += strings.Repeat(" ", pad)
	}
	return helpIndent + col + "  " + what + "\n"
}
