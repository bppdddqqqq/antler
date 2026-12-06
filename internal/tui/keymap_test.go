package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func rune1(r rune) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}} }

func TestNavKeysAndTheirAliases(t *testing.T) {
	tests := []struct {
		msg  tea.KeyMsg
		want string
	}{
		{rune1('j'), "down"},
		{tea.KeyMsg{Type: tea.KeyDown}, "down"},
		{rune1('k'), "up"},
		{tea.KeyMsg{Type: tea.KeyUp}, "up"},
		// h and l are the dashboard's previous and next section since #122,
		// gh-dash's letters; drill-in and back keep their arrows and Enter/Esc.
		{rune1('l'), "next-section"},
		{tea.KeyMsg{Type: tea.KeyRight}, "enter"},
		{tea.KeyMsg{Type: tea.KeyEnter}, "enter"},
		{rune1('d'), "diff"},
		{rune1('h'), "prev-section"},
		{rune1('0'), "menu"},
		{tea.KeyMsg{Type: tea.KeyLeft}, "back"},
		{tea.KeyMsg{Type: tea.KeyEsc}, "back"},
		{rune1('g'), "top"},
		{rune1('G'), "bottom"},
		{tea.KeyMsg{Type: tea.KeyCtrlD}, "halfdown"},
		{tea.KeyMsg{Type: tea.KeyCtrlU}, "halfup"},
		{tea.KeyMsg{Type: tea.KeyTab}, "tab"},
		{rune1('/'), "search"},
		{rune1('n'), "next"},
		{rune1('N'), "prev"},
		{rune1('r'), "refresh"},
		{rune1('R'), "refresh-all"},
		{rune1('s'), "state"},
		{rune1('o'), "open"},
		{rune1('y'), "yank"},
		{rune1('Y'), "yank-url"},
		{rune1('i'), "yank-id"},
		{rune1('V'), "range"},
		{rune1('f'), "assignee"},
		{rune1('?'), "help"},
		{rune1('q'), "quit"},
		{rune1('Z'), ""},
		// The preview toggle (#126). `P` stays unbound: gh-dash's `P` is the
		// preview-at-the-bottom layout, which is not built.
		{rune1('p'), "preview"},
		{rune1('P'), ""},
		// A write key is not a nav key, and `v` is approve now.
		{rune1('v'), ""},
		{rune1('x'), ""},
	}
	for _, tt := range tests {
		if got := navFor(tt.msg); got != tt.want {
			t.Errorf("navFor(%v) = %q, want %q", tt.msg.String(), got, tt.want)
		}
	}
}

// Every write the table had is still a write, under whichever letter #125
// moved it to. Losing one silently is the failure: the key would go from "no
// write here, run this instead" to doing nothing at all.
func TestEveryWriteKeyIsStillHere(t *testing.T) {
	want := map[string]string{
		"v": "approve", "X": "needs-work", "u": "unapprove", "c": "comment",
		"e": "edit", "m": "merge", "W": "publish", "x": "decline",
		"C": "create", "a": "assign", "t": "transition", "I": "create-issue",
	}
	if len(actions) != len(want) {
		t.Fatalf("%d write keys, want %d", len(actions), len(want))
	}
	for k, name := range want {
		a := actionFor(rune1([]rune(k)[0]))
		if a == nil {
			t.Errorf("key %q resolves to no action", k)
			continue
		}
		if a.Name != name {
			t.Errorf("key %q is %q, want %q", k, a.Name, name)
		}
	}
}

// One keystroke, one meaning, across BOTH tables. navFor and actionFor each
// return the first entry they match, so a keystroke in two places resolves to
// whichever was written first and the other silently stops existing -- and
// handleKey asks navFor before actionFor, so a nav key would shadow a write
// outright. #125 moved six letters past each other, which is exactly when
// this goes wrong.
func TestNoKeystrokeIsClaimedTwice(t *testing.T) {
	claimed := map[string]string{}
	claim := func(key, by string) {
		if prev, dup := claimed[key]; dup {
			t.Errorf("keystroke %q is claimed by both %q and %q", key, prev, by)
			return
		}
		claimed[key] = by
	}
	for _, e := range navEntries {
		for _, k := range e.Keys {
			claim(k, "nav "+e.Name)
		}
	}
	for _, a := range actions {
		claim(a.Key, "write "+a.Name)
	}
	// `p` is the preview toggle (#126) and nothing else; `P` is gh-dash's
	// preview-at-the-bottom, not built, and must stay free on both sides.
	if by := claimed["p"]; by != "nav preview" {
		t.Errorf("keystroke %q is the preview toggle's (#126) and is claimed by %q", "p", by)
	}
	if by, taken := claimed["P"]; taken {
		t.Errorf("keystroke %q is gh-dash's preview-at-the-bottom and is claimed by %q", "P", by)
	}
}

// The hints teach the GROUPED spelling. The Python TUI spells them flat under a
// comment saying antler's verbs are never nested, which issue #33 made false. The
// flat names still resolve as hidden twins, so the old spelling would still
// run -- it is simply no longer what anything advertises, and a hint that
// teaches a retired name teaches the wrong one.
//
// That a template names a command the binary HAS is graded in internal/cli,
// against the real command tree. This only pins the spelling.
func TestTheHintsTeachTheGroupedNames(t *testing.T) {
	for _, a := range actions {
		if strings.Contains(a.Template, "pr-") || strings.Contains(a.Template, "issue-") {
			t.Errorf("key %q teaches a retired flat name: %q", a.Key, a.Template)
		}
	}
}

// A template the row cannot fill yields "", which the caller turns into "not
// available here". That is the honest answer for `t` on a pull request or `m`
// on a Jira issue -- and returning the template with the braces still in it
// would hand the user a command that cannot run.
func TestCommandForNeedsEveryFieldItsTemplateNames(t *testing.T) {
	approve := actionFor(rune1('v'))
	if got := commandFor(approve, map[string]string{"id": "823", "repo": "repo-one"}); got != "antler pr approve 823 --repo repo-one" {
		t.Fatalf("got %q", got)
	}
	if got := commandFor(approve, map[string]string{"id": "823"}); got != "" {
		t.Fatalf("a row missing {repo} rendered %q, want \"\"", got)
	}
	if got := commandFor(approve, map[string]string{"id": "823", "repo": ""}); got != "" {
		t.Fatalf("a row with an empty {repo} rendered %q, want \"\"", got)
	}
	// `t` on a pull-request row: the row has no {key}.
	transition := actionFor(rune1('t'))
	if got := commandFor(transition, map[string]string{"id": "823", "repo": "repo-one"}); got != "" {
		t.Fatalf("t on a PR row rendered %q, want \"\"", got)
	}
	if got := commandFor(nil, nil); got != "" {
		t.Fatalf("a nil action rendered %q", got)
	}
}

// The hint prefix and suffix are derived from one constant so yank, which
// strips them back off before copying, cannot drift out of sync with the
// wording. A test that spelled the wording twice would drift the same way.
func TestTheHintConstantsCarryTheirPlaceholder(t *testing.T) {
	if !strings.Contains(writeHint, "%s") {
		t.Error("writeHint has no placeholder for the command")
	}
	if !strings.Contains(readOnlyHint, "%s") {
		t.Error("readOnlyHint has no placeholder for the command")
	}
}

// The help text describes THIS build. It once named a separate TUI program's --read-only, a program
// that is going away; it must name the flag on the command that exists.
func TestTheHelpTextNamesThisBuildsCommand(t *testing.T) {
	help := helpText()
	if strings.Contains(help, "antler-tui") {
		t.Error("the help text still names antler-tui rather than antler tui")
	}
	if !strings.Contains(help, "antler tui --read-only") {
		t.Error("the help text must say how to turn the writes off")
	}
}

// helpText() itself, not the frame it is shown in: the frame golden is a
// 24x80 screenshot and helpText() runs to roughly fifty lines, so everything
// below the fold -- every description in "Writing (pull requests)", "Writing
// (Jira)" and the footer's safety sentence -- is graded by nothing else.
// Generating the help from the tables is not on its own enough if nothing
// then holds the generated text to what it said last time.
func TestHelpTextMatchesItsGolden(t *testing.T) {
	path := filepath.Join("..", "..", "tests", "fixtures", "tui", "help-text.txt")
	got := helpText()
	if *updateGoldens {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v\nrun: go test ./internal/tui/ -run %s -update", err, t.Name())
	}
	if got != string(want) {
		t.Errorf("helpText() has changed.\n--- on record ---\n%s\n--- now ---\n%s\n"+
			"if this is the change you meant, run: go test ./internal/tui/ -run %s -update",
			want, got, t.Name())
	}
}

// keysNamedInHelp reads the key column back out of the generated help.
//
// It keys off helpIndent and the two-space gap helpRow writes, rather than off
// a layout this test guessed at -- so what it grades is the help the program
// shows. Prose in the help starts at column 0 and is skipped, which is why
// helpFooter is not indented.
func keysNamedInHelp(help string) map[string]bool {
	out := map[string]bool{}
	for _, line := range strings.Split(help, "\n") {
		if !strings.HasPrefix(line, helpIndent) {
			continue
		}
		col := strings.TrimPrefix(line, helpIndent)
		if i := strings.Index(col, "  "); i >= 0 {
			col = col[:i]
		}
		for _, k := range strings.Fields(col) {
			out[k] = true
		}
	}
	return out
}

// `?` lists every key the tables define, and defines every key it lists.
//
// This is the half of #125 that is not the letters. helpText was a const, and
// NOTHING asserted it listed every key: a key added, removed or moved left the
// help silently wrong, and the only tests on it checked one word it must not
// say and one it must. Generating it from the tables is not on its own enough
// -- a generator can drop an entry, and this one does exactly that for an
// entry whose Group is not in helpSections. That is the failure this catches.
//
// Both directions matter. A key in a table and not in the help is an
// undocumented key; a key in the help and in no table is a key that does
// nothing, which is worse than no hint at all.
func TestTheHelpListsEveryKeyTheTablesDefine(t *testing.T) {
	named := keysNamedInHelp(helpText())
	defined := map[string]bool{}
	for _, e := range navEntries {
		for _, k := range e.Keys {
			defined[k] = true
			if !named[k] {
				t.Errorf("key %q (nav %q) is in the tables but not in the help", k, e.Name)
			}
		}
	}
	for _, a := range actions {
		defined[a.Key] = true
		if !named[a.Key] {
			t.Errorf("key %q (write %q) is in the tables but not in the help", a.Key, a.Name)
		}
	}
	for k := range named {
		if !defined[k] {
			t.Errorf("the help names key %q, which neither table defines", k)
		}
	}
}

// Every key says what it does. An entry with no Help renders a row holding a
// keystroke and nothing else, which passes the test above and teaches nobody
// anything -- the two checks are separate because they fail for different
// reasons and a reader should be told which.
func TestEveryKeyInTheTablesSaysWhatItDoes(t *testing.T) {
	for _, e := range navEntries {
		if strings.TrimSpace(e.Help) == "" {
			t.Errorf("nav key %v (%q) says nothing in the help", e.Keys, e.Name)
		}
	}
	for _, a := range actions {
		if strings.TrimSpace(a.Help) == "" {
			t.Errorf("write key %q (%q) says nothing in the help", a.Key, a.Name)
		}
	}
}

// g and G jump to the ends rather than moving one row. The Python used a very
// large delta and let the clamp do the work; so does this, and the clamp is
// clampInt, which is graded in pane_test.go.
func TestGAndCapitalGJumpToTheEnds(t *testing.T) {
	m := newModel(Options{})
	m.stack, m.marks = nil, nil
	m.push(Screen{Name: "s", rowsFn: func() []listRow {
		return []listRow{{Cells: []string{"a"}}, {Cells: []string{"b"}}, {Cells: []string{"c"}}, {Cells: []string{"d"}}}
	}})
	next, _ := m.Update(rune1('G'))
	if got := next.(model).list.Selected; got != 3 {
		t.Fatalf("G landed on row %d, want the last (3)", got)
	}
	next2, _ := next.(model).Update(rune1('g'))
	if got := next2.(model).list.Selected; got != 0 {
		t.Fatalf("g landed on row %d, want the first (0)", got)
	}
}

// ctrl+c quits even though it is not in the keymap: it is the terminal's own
// interrupt rather than a key this program assigns meaning to, so it must
// survive any rearrangement of the table.
func TestCtrlCQuitsWithoutBeingInTheKeymap(t *testing.T) {
	if navFor(tea.KeyMsg{Type: tea.KeyCtrlC}) != "" {
		t.Fatal("ctrl+c is in the keymap; this test is checking the wrong thing")
	}
	m := newModel(Options{})
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if cmd == nil {
		t.Fatal("ctrl+c did not quit")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatalf("ctrl+c produced %T, want tea.QuitMsg", cmd())
	}
}

// ? shows the help in the detail pane rather than in a mode of its own, which
// is what the Python did -- one fewer state to get out of.
func TestQuestionMarkShowsTheHelpInTheDetailPane(t *testing.T) {
	m := newModel(Options{})
	next, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	next, _ = next.(model).Update(rune1('?'))
	got := next.(model)
	if !strings.Contains(strings.Join(got.text.Lines, "\n"), "drill in") {
		t.Fatalf("the help is not in the detail pane: %q", got.text.Lines)
	}
}
