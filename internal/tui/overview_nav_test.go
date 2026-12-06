package tui

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bppdddqqqq/antler/internal/ci"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// Moving around the Overview (Plan 3, Task 3): Tab between widgets, j/k within
// the focused one, Enter on a title opens the widget full screen and Enter on a
// row opens that item's own screen, and no write key acts on the Overview.

// ovCursor is the focused widget and its cursor.
func ovCursor(s *session) (widgetKind, int) {
	return s.m.ov.focus, s.m.ov.cursor[s.m.ov.focus]
}

func TestTabMovesBetweenWidgetsAndJKWithinTheFocusedOne(t *testing.T) {
	s := ovSession(t, overviewOptions(t), 120, 30)
	if k, c := ovCursor(s); k != widgetNeeds || c != -1 {
		t.Fatalf("the Overview opens on widget %v cursor %d, want Needs you on its title", k, c)
	}
	s.press("tab")
	if k, _ := ovCursor(s); k != widgetPRs {
		t.Fatalf("tab focused widget %v, want My PRs", k)
	}
	s.press("j", "j")
	if k, c := ovCursor(s); k != widgetPRs || c != 1 {
		t.Fatalf("j j left widget %v cursor %d, want My PRs on row 1", k, c)
	}
	s.press("shift+tab")
	if k, c := ovCursor(s); k != widgetNeeds || c != -1 {
		t.Fatalf("shift+tab left widget %v cursor %d, want Needs you on its title", k, c)
	}
	s.press("tab")
	if k, c := ovCursor(s); k != widgetPRs || c != 1 {
		t.Fatalf("tab back left widget %v cursor %d, want My PRs still on row 1", k, c)
	}
	// Wrapping both ways.
	s.press("tab", "tab", "tab")
	if k, _ := ovCursor(s); k != widgetNeeds {
		t.Errorf("tab past CI focused %v, want Needs you", k)
	}
	s.press("shift+tab")
	if k, _ := ovCursor(s); k != widgetCI {
		t.Errorf("shift+tab before Needs you focused %v, want CI", k)
	}
	// The cursor stays within the widget: -1 is the title and the last row
	// the floor's opposite.
	s.press("k", "k")
	if _, c := ovCursor(s); c != -1 {
		t.Errorf("k above the title left the cursor on %d, want -1", c)
	}
	s.press("G")
	if _, c := ovCursor(s); c != 1 {
		t.Errorf("G on CI's two rows left the cursor on %d, want 1", c)
	}
	s.press("j")
	if _, c := ovCursor(s); c != 1 {
		t.Errorf("j past CI's last row left the cursor on %d, want 1", c)
	}
	s.press("g")
	if _, c := ovCursor(s); c != -1 {
		t.Errorf("g left the cursor on %d, want the title", c)
	}
	// The cursor row carries the bar; the stack never moved.
	s.press("j")
	if r := rowWith(s.screen(), "#7"); !strings.Contains(r, "▌") {
		t.Errorf("the focused cursor row is not marked: %q\n%s", r, s.screen())
	}
	if names := stackNames(s.m.stack); len(names) != 1 {
		t.Errorf("moving on the Overview moved the stack to %v", names)
	}
}

func TestEnterOnAWidgetsTitleOpensItFullScreenAndEscReturnsWithItFocused(t *testing.T) {
	s := ovSession(t, overviewOptions(t), 120, 30)
	s.press("tab", "tab", "enter")
	cur := s.m.current()
	if cur.Name != "widget" || cur.Title != "My issues" {
		t.Fatalf("enter on My issues' title opened %q %q, want widget My issues", cur.Name, cur.Title)
	}
	sc := s.screen()
	sc.assertWellFormed(t, 120, 30)
	for _, want := range []string{"PROJ-1", "PROJ-2", "PROJ-3", "PROJ-4", "PROJ-5", "In Progress (3)"} {
		if !sc.contains(want) {
			t.Errorf("the full-screen widget has no %q\n%s", want, sc)
		}
	}
	if s.m.textWidth() == 0 {
		t.Error("the full-screen widget has no detail pane")
	}
	s.press("esc")
	if !s.m.onOverview() {
		t.Fatalf("esc from the widget landed on %v", stackNames(s.m.stack))
	}
	if k, c := ovCursor(s); k != widgetIssues || c != -1 {
		t.Errorf("esc came back to widget %v cursor %d, want My issues on its title", k, c)
	}
}

func TestEnterOnARowOpensTheItemsOwnScreenAndEscComesBack(t *testing.T) {
	s := ovSession(t, overviewOptions(t), 120, 30)
	s.press("tab", "j", "enter")
	cur := s.m.current()
	if cur.Name != "pr" || cur.Title != "PROJ/repo-one #823" {
		t.Fatalf("enter on My PRs' first row opened %q %q, want pr PROJ/repo-one #823", cur.Name, cur.Title)
	}
	s.press("esc")
	if !s.m.onOverview() {
		t.Fatalf("esc from the PR landed on %v", stackNames(s.m.stack))
	}
	if k, c := ovCursor(s); k != widgetPRs || c != 0 {
		t.Errorf("esc came back to widget %v cursor %d, want My PRs on row 0", k, c)
	}
}

func TestEnterOnAnotherOrganisationsRowOpensItThere(t *testing.T) {
	opts := overviewOptions(t)
	opts.OverviewWork = func(_ context.Context) (OverviewWork, error) { return OverviewWork{}, nil }
	withPublic(&opts, NotificationReport{}, OverviewWork{Issues: []tracker.Issue{{Key: "PROJ-9", Summary: "Theirs", Status: "To Do"}}}, nil)
	s := ovSession(t, opts, 120, 30)
	s.press("tab", "tab")
	if k, _ := ovCursor(s); k != widgetIssues {
		t.Fatalf("setup: focus is %v, want My issues", k)
	}
	// The heading, then PROJ-9.
	s.press("j", "j", "enter")
	cur := s.m.current()
	if cur.Name != "issue" || cur.org != "public" {
		t.Errorf("enter on public's PROJ-9 opened %q in organisation %q, want issue in public", cur.Name, cur.org)
	}
}

func TestEnterOnABuildRowOpensTheBuildsScreen(t *testing.T) {
	opts := overviewOptions(t)
	opts.CIBuild = func(_ context.Context, job ci.JobPath, n int) (CIBuildView, error) {
		return CIBuildView{Text: "build text for " + strings.Join(job, "/")}, nil
	}
	s := ovSession(t, opts, 120, 30)
	s.press("shift+tab")
	if k, _ := ovCursor(s); k != widgetCI {
		t.Fatalf("setup: focus is %v, want CI", k)
	}
	s.press("j", "enter")
	cur := s.m.current()
	if cur.Name != "build" || cur.Title != "app/PR-823 #7" {
		t.Fatalf("enter on CI's first row opened %q %q, want build app/PR-823 #7", cur.Name, cur.Title)
	}
	if sc := s.screen(); !sc.contains("build text for app/PR-823") {
		t.Errorf("the build's screen does not show the build\n%s", sc)
	}
}

func TestTheOverviewSurvivesATabSwitch(t *testing.T) {
	s := ovSession(t, overviewOptions(t), 120, 30)
	s.press("tab", "tab", "j", "l", "h")
	if !s.m.onOverview() {
		t.Fatalf("l h landed on %v", stackNames(s.m.stack))
	}
	if k, c := ovCursor(s); k != widgetIssues || c != 0 {
		t.Errorf("after l h the Overview is on widget %v cursor %d, want My issues row 0", k, c)
	}
}

func TestAResizeAcrossTheGridKeepsFocusAndTheCursorVisible(t *testing.T) {
	s := ovSession(t, overviewOptions(t), 120, 30)
	s.press("tab", "tab", "j", "j", "j", "j")
	if k, c := ovCursor(s); k != widgetIssues || c != 3 {
		t.Fatalf("setup: widget %v cursor %d, want My issues row 3", k, c)
	}
	for _, size := range [][2]int{{120, 30}, {100, 20}, {60, 16}} {
		s.width, s.height = size[0], size[1]
		s.send(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		sc := s.screen()
		sc.assertWellFormed(t, size[0], size[1])
		s.assertFrame(t)
		if k, c := ovCursor(s); k != widgetIssues || c != 3 {
			t.Errorf("at %dx%d the Overview is on widget %v cursor %d, want My issues row 3", size[0], size[1], k, c)
		}
		if r := rowWith(sc, "In Progress (3)"); !strings.Contains(r, "▌") {
			t.Errorf("at %dx%d the cursor row is not on screen and marked: %q\n%s", size[0], size[1], r, sc)
		}
	}
}

func TestNoWriteKeyActsOnTheOverview(t *testing.T) {
	opts := overviewOptions(t)
	opts.ReadOnly = false
	calls := 0
	opts.NewWriter = func(bool) (forge.CodeWriter, *bytes.Buffer, error) { calls++; return nil, nil, nil }
	opts.NewIssueWriter = func(bool) (IssueWriter, *bytes.Buffer, error) { calls++; return nil, nil, nil }
	opts.copyFn = func(string) (string, error) { calls++; return "pbcopy", nil }
	opts.openFn = func(string) error { calls++; return nil }
	s := ovSession(t, opts, 120, 30)
	// On a row, where a list would act.
	s.press("tab", "j")
	for _, k := range []string{"a", "c", "m", "y", "o", "/", "f", "I", "d", "s", "p", "V", "n"} {
		s.m.status = ""
		s.press(k)
		if s.m.modal != nil || s.m.prompt != nil {
			t.Errorf("%s on the Overview opened a modal or a prompt", k)
			s.m.modal, s.m.prompt = nil, nil
		}
		if calls != 0 {
			t.Errorf("%s on the Overview reached a seam", k)
		}
		if s.m.status != overviewForLooking {
			t.Errorf("%s on the Overview says %q, want %q", k, s.m.status, overviewForLooking)
		}
		if names := stackNames(s.m.stack); len(names) != 1 {
			t.Errorf("%s on the Overview moved the stack to %v", k, names)
		}
	}
	if s.m.previewHidden {
		t.Error("p on the Overview hid the detail pane")
	}
}

// The refusal is the status line until a person does something else: an
// unrelated section landing in the background must not overwrite it.
func TestARefusalOnTheOverviewSurvivesAnUnrelatedLanding(t *testing.T) {
	s := ovSession(t, overviewOptions(t), 120, 30)
	s.press("a")
	if s.m.status != overviewForLooking {
		t.Fatalf("setup: a says %q", s.m.status)
	}
	s.send(loadedMsg{key: sectionKey(mineSection), err: errors.New("somewhere else")})
	if s.m.status != overviewForLooking {
		t.Errorf("an unrelated landing replaced the refusal with %q", s.m.status)
	}
	// The Overview's own key still keeps the status in step.
	s.send(loadedMsg{key: overviewNeedsKey(""), value: ovNeedsReport()})
	if s.m.status == overviewForLooking {
		t.Error("the Overview's own landing left the status alone")
	}
}

func TestQuestionMarkOnTheOverviewShowsHelpWithTheBoardNotes(t *testing.T) {
	opts := overviewOptions(t)
	opts.BoardNotes = []string{"note: x"}
	s := ovSession(t, opts, 120, 30)
	s.press("?")
	cur := s.m.current()
	if cur.Name != "help" {
		t.Fatalf("? on the Overview opened %q, want help", cur.Name)
	}
	text := strings.Join(s.m.text.Lines, "\n")
	for _, want := range []string{"Board notes:", "note: x", "quit"} {
		if !strings.Contains(text, want) {
			t.Errorf("the help pane has no %q:\n%s", want, text)
		}
	}
	s.assertFrame(t)
	s.press("esc")
	if !s.m.onOverview() {
		t.Errorf("esc from help landed on %v", stackNames(s.m.stack))
	}
}

func TestTheWheelIsIgnoredOnTheOverview(t *testing.T) {
	s := ovSession(t, overviewOptions(t), 120, 30)
	s.press("tab", "j")
	before := s.m.ov.cursor[widgetPRs]
	// A sentinel the list's wheel path would clear by selecting a row.
	s.m.text.Title = "sentinel"
	cmd := s.m.wheel(tea.MouseEvent{Button: tea.MouseButtonWheelDown, Action: tea.MouseActionPress, X: 5, Y: 5})
	if cmd != nil {
		t.Error("the wheel on the Overview returned a command")
	}
	if s.m.text.Title != "sentinel" || s.m.ov.cursor[widgetPRs] != before {
		t.Errorf("the wheel on the Overview acted: text %q, cursor %d (was %d)", s.m.text.Title, s.m.ov.cursor[widgetPRs], before)
	}
}

func TestAWidgetsFullScreenListIsAnOrdinaryList(t *testing.T) {
	s := ovSession(t, overviewOptions(t), 120, 30)
	s.press("tab", "enter")
	cur := s.m.current()
	if cur.Name != "widget" || cur.Title != "My PRs" {
		t.Fatalf("setup: opened %q %q", cur.Name, cur.Title)
	}
	if s.m.list.Selected != 0 {
		t.Errorf("the full-screen widget opened on row %d, want 0", s.m.list.Selected)
	}
	s.press("j")
	if s.m.list.Selected != 1 {
		t.Errorf("j on the full-screen widget left row %d, want 1", s.m.list.Selected)
	}
	s.press("tab")
	if s.m.focus != focusText {
		t.Error("Tab on the full-screen widget did not focus the detail")
	}
	s.press("tab")
	// A PR's detail goes stale by age, as prDetail's does everywhere.
	d, _ := cur.onSelect(s.m.list.current(), 60)
	if !d.expires {
		t.Error("a PR row's detail on the full-screen widget does not expire")
	}
	// r drops every Overview key.
	held := 0
	s.hold = func(msg tea.Msg) bool {
		l, ok := msg.(loadedMsg)
		if ok && s.m.isOverviewKey(l.key) {
			held++
			return true
		}
		return false
	}
	s.press("r")
	for _, l := range overviewLoads(s.m.opts) {
		if _, _, ok := s.m.cache.get(l.key); ok {
			t.Errorf("r on the full-screen widget left %v cached", l.key)
		}
	}
	if held != len(overviewLoads(s.m.opts)) {
		t.Errorf("r on the full-screen widget asked for %d Overview keys, want %d", held, len(overviewLoads(s.m.opts)))
	}
}

func TestAFullScreenNeedsYouCarriesItsFooterAndNotes(t *testing.T) {
	opts := overviewOptions(t)
	opts.OverviewNeeds = func(context.Context) (NotificationReport, error) {
		r := ovNeedsReport()
		r.NoMarks, r.Notes = true, []string{"PROJ-99 could not be read"}
		r.Rows[0].Why = []string{"asked 2h ago"}
		return r, nil
	}
	s := ovSession(t, opts, 120, 30)
	s.press("enter")
	rows := s.m.list.Rows
	if n := len(rows); n != 5 {
		t.Fatalf("Needs you full screen has %d rows, want three items, the footer and the note: %v", n, rows)
	}
	for i, want := range []string{"no seen marks yet: every issue counts as new", "note: PROJ-99 could not be read"} {
		r := rows[3+i]
		if _, ok := r.Payload.(notificationNote); !ok || !strings.Contains(strings.Join(r.Cells, ""), want) {
			t.Errorf("row %d is %v (%T), want a note reading %q", 3+i, r.Cells, r.Payload, want)
		}
	}
	// A Needs row's detail says why it is there.
	// Enter on an item opens it, as from any list.
	s.press("enter")
	if s.m.current().Name != "pr" {
		t.Fatalf("enter on the first Needs row opened %q", s.m.current().Name)
	}
	s.press("esc")
	scr := s.m.current()
	d, _ := scr.onSelect(rows[0].Payload, 60)
	// The report's own reason and why lines, exactly, as the head of the
	// detail: not a prefix any other line could also start with.
	want := "YOU · asked 2h ago"
	head := strings.SplitN(d.Text, "\n", 2)[0]
	if len(d.Rows) > 0 {
		head = d.Rows[0].Text
	}
	if head != want {
		t.Errorf("a Needs row's detail is headed %q, want %q: %+v", head, want, d)
	}
}

// Every pane but the focused one is faint, contents included: the rows of an
// unfocused widget fade as its frame does, and come back when it has focus.
func TestAnUnfocusedWidgetsRowsAreFaint(t *testing.T) {
	s := ovSession(t, overviewOptions(t), 120, 30)
	at := rowIndex(s.screen(), "PROJ-1")
	if at < 0 {
		t.Fatalf("no PROJ-1 on the frame\n%s", s.screen())
	}
	colourOn(s)
	if p := sgrBefore(rawRow(s, at), "  PROJ-1"); !contains(p, "2") {
		t.Errorf("PROJ-1 in an unfocused widget is drawn with %v, want faint (2)\n%q", p, rawRow(s, at))
	}
	s.press("tab", "tab")
	if p := sgrBefore(rawRow(s, at), "  PROJ-1"); contains(p, "2") {
		t.Errorf("PROJ-1 in the focused widget is drawn faint: %v\n%q", p, rawRow(s, at))
	}
}

// A refetch tick is a timer nobody pressed: on a widget's full-screen list it
// must leave the cursor on the row it was on, or the next Enter -- or a write
// key -- would be aimed at a different row. The Overview's own widget cursor
// stays too.
func TestATickLeavesTheCursorOnAWidgetsFullScreenList(t *testing.T) {
	opts := overviewOptions(t)
	work := 0
	opts.OverviewWork = func(context.Context) (OverviewWork, error) {
		work++
		return ovWorkReport(), nil
	}
	s := ovSession(t, opts, 120, 30)
	s.press("tab", "tab", "j", "enter") // the To Do heading opens the widget
	if cur := s.m.current(); cur.Name != "widget" || cur.Title != "My issues" {
		t.Fatalf("setup: opened %q %q", cur.Name, cur.Title)
	}
	s.press("j", "j", "j", "j")
	before, asked := s.m.list.Selected, work
	if before < 4 {
		t.Fatalf("setup: the cursor is on row %d, want at least 4", before)
	}
	s.send(refetchTickMsg{})
	if work != asked+1 {
		t.Errorf("the tick asked for the work report %d times, want once", work-asked)
	}
	if s.m.list.Selected != before {
		t.Errorf("a refetch tick moved the cursor on the full-screen list from %d to %d", before, s.m.list.Selected)
	}

	// The same with the tick's answer still on its way: the rows on show are
	// the last ones that landed, not a "loading" row the cursor clamps to.
	s.hold = holdKey(overviewWorkKey(""))
	s.send(refetchTickMsg{})
	if s.m.list.Selected != before {
		t.Errorf("with the tick's read in flight the cursor moved from %d to %d", before, s.m.list.Selected)
	}
	if s.m.list.current() == nil {
		t.Error("with the tick's read in flight the row under the cursor has no payload")
	}
	s.hold = nil
	s.press("esc")
	if k, c := ovCursor(s); k != widgetIssues || c != 0 {
		t.Errorf("after the ticks the Overview is on widget %v cursor %d, want My issues row 0", k, c)
	}
}

// With the timer off nothing fetches on its own, but the Overview's clock,
// its "refreshed" age and every age in its widgets still move: the redraw
// chain a CI tab's running rows use runs while the Overview, or a widget's
// full-screen list, is on show -- from the cache alone.
func TestTheOverviewIsRedrawnWithTheTimerOffAndAsksForNothing(t *testing.T) {
	opts := overviewOptions(t)
	calls := 0
	opts.OverviewNeeds = func(context.Context) (NotificationReport, error) { calls++; return ovNeedsReport(), nil }
	opts.OverviewWork = func(context.Context) (OverviewWork, error) {
		calls++
		w := ovWorkReport()
		w.Builds = append(w.Builds, OverviewBuild{CIBuild: CIBuild{Build: ci.Build{Job: ci.JobPath{"app", "PR-812"}, Number: 8,
			Running: true, Started: ovNow}, Status: "running"}, Subject: "PR #812"})
		return w, nil
	}
	s, now := ovClockSession(t, opts, 120, 30)
	if s.ciRedraws != 1 {
		t.Fatalf("the Overview on show with the timer off armed %d redraw ticks, want 1", s.ciRedraws)
	}
	asked := calls
	*now = ovNow.Add(3 * time.Minute)
	s.send(ciRedrawMsg{})
	if s.ciRedraws != 2 {
		t.Errorf("the Overview's redraw did not arm its successor: %d armed in all, want 2", s.ciRedraws)
	}
	if calls != asked {
		t.Errorf("a redraw asked the seams %d times; it must only draw", calls-asked)
	}
	if sc := s.screen(); !sc.contains("12:03 · refreshed 3m ago") {
		t.Errorf("after the redraw the header does not say 12:03, 3m ago\n%s", sc)
	}

	// A widget's full-screen list is rows built once, so the redraw is what
	// moves a running build's age there.
	s.press("tab", "tab", "tab", "enter")
	if cur := s.m.current(); cur.Name != "widget" || cur.Title != "CI" {
		t.Fatalf("setup: opened %q %q", cur.Name, cur.Title)
	}
	armed := s.ciRedraws
	*now = ovNow.Add(7 * time.Minute)
	s.send(ciRedrawMsg{})
	if s.ciRedraws != armed+1 {
		t.Errorf("the widget screen's redraw did not arm its successor: %d armed, want %d", s.ciRedraws, armed+1)
	}
	found := false
	for _, r := range s.m.list.Rows {
		if strings.Contains(strings.Join(r.Cells, " "), "running · 7m ago") {
			found = true
		}
	}
	if !found {
		t.Errorf("after the redraw no full-screen row reads running · 7m ago: %v", s.m.list.Rows)
	}
	if calls != asked {
		t.Errorf("the redraws asked the seams %d times in all; they must only draw", calls-asked)
	}
}

// "Enter open" is offered only where Enter opens something: a build's own
// screen and the help have no onEnter.
func TestTheStatusRowOffersEnterOnlyWhereItOpensSomething(t *testing.T) {
	s := ovSession(t, overviewOptions(t), 160, 45)
	s.press("tab", "tab", "tab", "j", "enter")
	if cur := s.m.current(); cur.Name != "build" {
		t.Fatalf("setup: opened %q", cur.Name)
	}
	if row := s.m.statusRow(160); strings.Contains(row, "Enter open") {
		t.Errorf("a build's screen offers Enter: %q", row)
	}
	s.press("esc", "?")
	if cur := s.m.current(); cur.Name != "help" {
		t.Fatalf("setup: opened %q", cur.Name)
	}
	if row := s.m.statusRow(160); strings.Contains(row, "Enter open") {
		t.Errorf("the help screen offers Enter: %q", row)
	}
	s.press("esc", "tab", "enter")
	if row := s.m.statusRow(160); !strings.Contains(row, "Enter open") {
		t.Errorf("a widget's full-screen list does not offer Enter: %q", row)
	}
}
