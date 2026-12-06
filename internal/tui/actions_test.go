package tui

import (
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// onListOf is a model sitting on a static list of rows, for the keys that act
// on what is already on screen rather than on a server.
func onListOf(t *testing.T, opts Options, rows []listRow) model {
	t.Helper()
	m := newModel(opts)
	m.push(Screen{Name: "test", Title: "t", rowsFn: func() []listRow { return rows }})
	m.width, m.height = 100, 24
	return m
}

func rowsNamed(labels ...string) []listRow {
	out := make([]listRow, 0, len(labels))
	for _, l := range labels {
		out = append(out, listRow{Cells: []string{l}})
	}
	return out
}

// `/` asks for a query and then moves the selection to the first match.
func TestSearchMovesTheSelectionToTheFirstMatch(t *testing.T) {
	m := onListOf(t, Options{}, rowsNamed("alpha", "beta", "gamma"))
	next, cmd := m.Update(rune1('/'))
	m = next.(model)
	if m.prompt != nil {
		t.Fatal("/ opened the prompt without going through a message")
	}
	for _, msg := range runCmd(t, cmd) {
		n, _ := m.Update(msg)
		m = n.(model)
	}
	if m.prompt == nil {
		t.Fatal("/ did not open a prompt")
	}
	for _, r := range "gam" {
		n, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		m = n.(model)
	}
	n, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = n.(model)
	for _, msg := range runCmd(t, cmd) {
		n, _ := m.Update(msg)
		m = n.(model)
	}
	if m.list.Selected != 2 {
		t.Fatalf("selected = %d, want the matching row", m.list.Selected)
	}
}

// An empty query cancels rather than becoming the active search: "" is in
// every row, so it would turn / plus Enter into "select the next row".
func TestAnEmptySearchCancelsRatherThanMatchingEverything(t *testing.T) {
	m := onListOf(t, Options{}, rowsNamed("alpha", "beta"))
	m.applySearch("")
	if m.searchQuery != "" {
		t.Fatalf("the empty query became the active search")
	}
	if !strings.Contains(m.status, "cancel") {
		t.Fatalf("status = %q", m.status)
	}
}

// n and N wrap, and always start one step past the current row -- which is
// what makes them cycle through repeated matches rather than sticking on the
// first.
func TestNextAndPreviousCycleThroughEveryMatch(t *testing.T) {
	m := onListOf(t, Options{}, rowsNamed("match one", "other", "match two"))
	m.applySearch("match")
	if m.list.Selected != 2 {
		t.Fatalf("the first jump landed on %d", m.list.Selected)
	}
	m.searchStep(1)
	if m.list.Selected != 0 {
		t.Fatalf("n did not wrap: selected = %d", m.list.Selected)
	}
	m.searchStep(-1)
	if m.list.Selected != 2 {
		t.Fatalf("N did not wrap backwards: selected = %d", m.list.Selected)
	}
}

func TestSearchingWithNoActiveQuerySaysSo(t *testing.T) {
	m := onListOf(t, Options{}, rowsNamed("alpha"))
	m.searchStep(1)
	if !strings.Contains(m.status, "press / first") {
		t.Fatalf("status = %q", m.status)
	}
}

// Which pane `/` searches is resolved by focus, the same way `c` picks what it
// comments on: the pane you are looking at is the one you mean.
func TestSearchTargetsTheFocusedPane(t *testing.T) {
	m := onListOf(t, Options{}, rowsNamed("alpha", "beta"))
	m.text.setText("needle in the pane\nand more", 40)
	m.focus = focusText
	m.applySearch("needle")
	if m.list.Selected != 0 {
		t.Fatalf("a pane search moved the list to %d", m.list.Selected)
	}
	if len(m.text.Matches) != 1 {
		t.Fatalf("the pane found %d matches", len(m.text.Matches))
	}
	if !strings.Contains(m.status, "1 match") {
		t.Fatalf("status = %q", m.status)
	}
}

// `o` asks the model for a pull request's URL rather than assembling one: the
// adapter that knows its server's shape already built it, which is also why
// this reads correctly against a GitLab source.
func TestOpenUsesThePullRequestsOwnURL(t *testing.T) {
	var opened string
	opts := Options{openFn: func(u string) error { opened = u; return nil }}
	m := onListOf(t, opts, []listRow{{Cells: []string{"#1"}, Payload: forge.PullRequest{
		ID: 1, URL: "https://example.invalid/projects/P/repos/r/pull-requests/1"}}})
	m.openInBrowser()
	if opened != "https://example.invalid/projects/P/repos/r/pull-requests/1" {
		t.Fatalf("opened %q", opened)
	}
	if !strings.Contains(m.status, "opened") {
		t.Fatalf("status = %q", m.status)
	}
}

func TestOpenUsesTheCallersURLForAnIssueAndAPage(t *testing.T) {
	var opened string
	opts := Options{
		openFn:      func(u string) error { opened = u; return nil },
		URLForIssue: func(k string) string { return "https://jira.invalid/browse/" + k },
		URLForPage:  func(space, id string) string { return "https://wiki.invalid/" + space + "/pages/" + id },
	}
	m := onListOf(t, opts, []listRow{{Cells: []string{"PROJ-1"}, Payload: issuePick{Key: "PROJ-1"}}})
	m.openInBrowser()
	if opened != "https://jira.invalid/browse/PROJ-1" {
		t.Fatalf("opened %q", opened)
	}
	// The page's space reaches the link: a GitLab page is a slug inside a
	// project, and with several configured a link built without the space
	// names nothing (#176).
	m2 := onListOf(t, opts, []listRow{{Cells: []string{"home"}, Payload: pagePick{ID: "home", Space: "acme/gadgets"}}})
	m2.openInBrowser()
	if opened != "https://wiki.invalid/acme/gadgets/pages/home" {
		t.Fatalf("opened %q", opened)
	}
}

// A row matching none of the shapes says so rather than opening something.
// Guessing would send the browser to the wrong ticket.
func TestOpenOnARowItCannotIdentifySaysSo(t *testing.T) {
	var opened bool
	opts := Options{openFn: func(string) error { opened = true; return nil }}
	m := onListOf(t, opts, rowsNamed("a plain row"))
	m.openInBrowser()
	if opened {
		t.Fatal("a row with nothing identifiable opened a browser")
	}
	if !strings.Contains(m.status, "nothing to open") {
		t.Fatalf("status = %q", m.status)
	}
}

// A machine with no clipboard must not take the TUI down over a copy.
func TestAFailedCopyIsAStatusLineAndNothingMore(t *testing.T) {
	opts := Options{copyFn: func(string) (string, error) { return "", errors.New("no pbcopy") }}
	m := onListOf(t, opts, rowsNamed("a row"))
	m.copy("text", "copied")
	if !strings.Contains(m.status, "could not reach the clipboard") {
		t.Fatalf("status = %q", m.status)
	}
}

// `v` is refused three ways, each with its reason. The list declining is not
// a gap: a range is a pane concept, and there is nothing over there to anchor
// to.
func TestRangeSelectRefusesWhereItWouldMeanNothing(t *testing.T) {
	m := onListOf(t, Options{}, rowsNamed("a row"))
	m.toggleRange()
	if !strings.Contains(m.status, "Tab into the diff") {
		t.Fatalf("from the list: status = %q", m.status)
	}
	m.focus = focusText
	m.toggleRange()
	if !strings.Contains(m.status, "ranges are for diff lines") {
		t.Fatalf("off a diff screen: status = %q", m.status)
	}
	m.stack[len(m.stack)-1].Name = "diff"
	m.toggleRange()
	if !strings.Contains(m.status, "no diff lines") {
		t.Fatalf("with no nodes: status = %q", m.status)
	}
}

func TestRangeSelectMarksAndClearsOnADiff(t *testing.T) {
	m := onListOf(t, Options{}, rowsNamed("src/app.go"))
	m.stack[len(m.stack)-1].Name = "diff"
	m.focus = focusText
	m.text.setLines([]string{"+ 1 a", "+ 2 b"},
		[]node{{First: 0, End: 1, Text: "a", Ref: diffAnchor{Line: 1}},
			{First: 1, End: 2, Text: "b", Ref: diffAnchor{Line: 2}}}, nil)
	m.toggleRange()
	if !strings.Contains(m.status, "range started") {
		t.Fatalf("status = %q", m.status)
	}
	m.text.moveNode(1, 10)
	if _, _, ok := m.visibleRange(); !ok {
		t.Fatal("the range did not extend with the cursor")
	}
	m.toggleRange()
	if !strings.Contains(m.status, "range cleared") {
		t.Fatalf("status = %q", m.status)
	}
}

// Esc with a visible range clears it and stays on the Diff (#153); a second
// Esc then leaves. It used to pop straight away, taking the Diff with it,
// while the status line said "Esc clears".
func TestEscClearsAVisibleRangeBeforeItLeavesTheDiff(t *testing.T) {
	m := onListOf(t, Options{}, rowsNamed("src/app.go"))
	m.stack[len(m.stack)-1].Name = "diff"
	m.focus = focusText
	m.text.setLines([]string{"+ 1 a", "+ 2 b"},
		[]node{{First: 0, End: 1, Text: "a", Ref: diffAnchor{Line: 1}},
			{First: 1, End: 2, Text: "b", Ref: diffAnchor{Line: 2}}}, nil)
	m.toggleRange()
	depth := len(m.stack)

	n, _ := m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = n.(model)
	if len(m.stack) != depth {
		t.Fatalf("Esc with a range marked left the Diff (stack %d -> %d)", depth, len(m.stack))
	}
	if _, _, ok := m.visibleRange(); ok {
		t.Fatal("Esc did not clear the marked range")
	}
	if !strings.Contains(m.status, "range cleared") {
		t.Fatalf("status = %q", m.status)
	}

	n, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = n.(model)
	if len(m.stack) != depth-1 {
		t.Fatalf("a second Esc did not leave the Diff (stack %d -> %d)", depth, len(m.stack))
	}
}

// A range left behind by a Tab is invisible -- the pane highlights one only
// while it is focused -- so `y` must not act on it.
func TestARangeIsInvisibleFromTheListAndYankIgnoresIt(t *testing.T) {
	var copied string
	opts := Options{copyFn: func(s string) (string, error) { copied = s; return "pbcopy", nil }}
	m := onListOf(t, opts, rowsNamed("a row"))
	m.stack[len(m.stack)-1].Name = "diff"
	m.focus = focusText
	m.text.setLines([]string{"+ 1 a"},
		[]node{{First: 0, End: 1, Text: "the code", Ref: diffAnchor{Line: 1}}}, nil)
	m.toggleRange()
	m.focus = focusList
	m.status = "something else"
	m.yank()
	if copied == "the code" {
		t.Fatal("yank copied a range the user cannot see")
	}
}

func TestYankCopiesAMarkedRangesOwnText(t *testing.T) {
	var copied string
	opts := Options{copyFn: func(s string) (string, error) { copied = s; return "pbcopy", nil }}
	m := onListOf(t, opts, rowsNamed("a row"))
	m.stack[len(m.stack)-1].Name = "diff"
	m.focus = focusText
	m.text.setLines([]string{"+ 1 a", "+ 2 b"},
		[]node{{First: 0, End: 1, Text: "line one", Ref: diffAnchor{Line: 1}},
			{First: 1, End: 2, Text: "line two", Ref: diffAnchor{Line: 2}}}, nil)
	m.toggleRange()
	m.text.moveNode(1, 10)
	m.yank()
	if copied != "line one\nline two" {
		t.Fatalf("copied %q, want the lines' own source", copied)
	}
	if !strings.Contains(m.status, "2 lines") {
		t.Fatalf("status = %q", m.status)
	}
}

// `f` only applies where the rows are issues, and says so elsewhere.
func TestPickAssigneeRefusesAwayFromAnIssueList(t *testing.T) {
	m := onListOf(t, Options{}, rowsNamed("a row"))
	if cmd := m.pickAssignee(); cmd != nil {
		t.Fatal("f pushed a picker from a screen with no issues on it")
	}
	if !strings.Contains(m.status, "pick an assignee from an issue list") {
		t.Fatalf("status = %q", m.status)
	}
}

func TestPickAssigneeWaitsForTheIssuesToLand(t *testing.T) {
	opts := jiraOpts(&fakeIssues{})
	m := newModel(opts)
	m.push(myIssuesScreen(m.cache, opts))
	if cmd := m.pickAssignee(); cmd != nil {
		t.Fatal("f pushed a picker before anything had landed")
	}
	if !strings.Contains(m.status, "wait for the issues") {
		t.Fatalf("status = %q", m.status)
	}
}

func TestPickAssigneeRollsUpWhatIsOnScreen(t *testing.T) {
	src := &fakeIssues{issues: []tracker.Issue{issueFor("PROJ-1", "one", "Open", "", "Ann"), issueFor("PROJ-2", "two", "Open", "", "Ann")}}
	opts := jiraOpts(src)
	m := newModel(opts)
	screenRows(t, &m, myIssuesScreen(m.cache, opts))
	pushed := pushedBy(t, m.pickAssignee())
	if pushed.Name != "assignees" {
		t.Fatalf("pushed %q", pushed.Name)
	}
	// My issues has no scope of its own, so the picker must not print the
	// configured project over it as though it had one.
	if strings.Contains(pushed.Title, "PROJ") {
		t.Fatalf("title = %q", pushed.Title)
	}
	if len(pushed.rowsFn()) != 1 {
		t.Fatalf("rows = %+v, want the one person on screen", pushed.rowsFn())
	}
}
