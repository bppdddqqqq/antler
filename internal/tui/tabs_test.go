package tui

import (
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bppdddqqqq/antler/pkg/transport"
)

// Every tab keeps its own history: its stack, the marks under it, and where
// its cursor and focus were. A tab is a browser tab, so h and l work from any
// depth and coming back lands exactly where it was left.

func twoTabOptions(t *testing.T) Options {
	t.Helper()
	return dashOptions(t, mineSection, reviewSection)
}

// twoFileDiffOptions is twoTabOptions with a diff of two files, so a walk can
// end on a pull request's Diff with its cursor off the first row.
func twoFileDiffOptions(t *testing.T) Options {
	t.Helper()
	opts := twoTabOptions(t)
	opts.Code.(*fakeCode).diff = previewDiff()
	return opts
}

func TestASwitchedAwayTabComesBackAtTheSameDepthRowAndFocus(t *testing.T) {
	s := newSession(t, twoFileDiffOptions(t), 100, 30)
	// Into the Diff and onto its second file: Tab on the pull request's own
	// Diff row is refused (a preview takes no focus), so the walk ends a
	// screen deeper, on a row that does take it.
	s.press("j", "enter", "j", "enter", "j", "tab")
	name, selected, depth := s.m.current().Name, s.m.list.Selected, len(s.m.stack)
	if depth < 2 || selected != 1 || s.m.focus != focusText {
		t.Fatalf("the walk is not where this test thinks: %v, row %d, focus %v",
			stackNames(s.m.stack), selected, s.m.focus)
	}
	s.press("l")
	if s.m.activeTab != 1 || len(s.m.stack) != 1 {
		t.Fatalf("l landed on tab %d with stack %v, want tab 1's dashboard alone", s.m.activeTab, stackNames(s.m.stack))
	}
	s.press("h")
	if got := s.m.current().Name; got != name {
		t.Errorf("back on tab 0 the screen on top is %q, want %q", got, name)
	}
	if s.m.list.Selected != selected {
		t.Errorf("back on tab 0 the cursor is on row %d, want %d", s.m.list.Selected, selected)
	}
	if s.m.focus != focusText {
		t.Errorf("back on tab 0 focus is %v, want the detail pane it was left on", s.m.focus)
	}
	if len(s.m.stack) != depth {
		t.Errorf("back on tab 0 the stack is %v, want %d deep", stackNames(s.m.stack), depth)
	}
	s.assertFrame(t)
}

func TestHAndLSwitchTabsFromAnyDepth(t *testing.T) {
	s := newSession(t, twoTabOptions(t), 100, 30)
	s.press("enter")
	if len(s.m.stack) != 2 {
		t.Fatalf("Enter did not drill in: %v", stackNames(s.m.stack))
	}
	s.press("l")
	if s.m.activeTab != 1 {
		t.Fatalf("l from a drilled-in screen left activeTab %d, want 1", s.m.activeTab)
	}
	if len(s.m.stack) != 1 || s.m.stack[0].Name != "dashboard" || s.m.stack[0].Title != reviewSection.Title {
		t.Fatalf("tab 1's stack is %v, want its own dashboard alone", stackNames(s.m.stack))
	}
	if strings.Contains(s.m.status, "switch sections on the dashboard") {
		t.Errorf("l off the dashboard was refused: %q", s.m.status)
	}
}

func TestTheTabBarIsDrawnAtEveryDepth(t *testing.T) {
	s := newSession(t, twoTabOptions(t), 100, 30)
	s.press("enter", "j", "enter") // the pull request, then its Diff
	if len(s.m.stack) < 3 {
		t.Fatalf("the walk did not drill in twice: %v", stackNames(s.m.stack))
	}
	if row := s.screen().row(0); !strings.Contains(row, "["+mineSection.Title) {
		t.Errorf("two screens deep the first row is %q, want the tab bar with %q active", row, mineSection.Title)
	}
	s.assertFrame(t)
}

func TestASystemMenuOpensOnTopOfTheTabAndEscReturnsToIt(t *testing.T) {
	s := newSession(t, twoTabOptions(t), 100, 30)
	s.press("j", "enter", "j")
	name, selected, depth := s.m.current().Name, s.m.list.Selected, len(s.m.stack)
	s.press("1")
	if got := s.m.current().Name; got != "jira-menu" {
		t.Fatalf("1 opened %q, want the Jira menu", got)
	}
	if len(s.m.stack) != depth+1 {
		t.Fatalf("1 left the stack %v; the menu belongs on top of the tab", stackNames(s.m.stack))
	}
	s.press("esc")
	if got := s.m.current().Name; got != name || s.m.list.Selected != selected || len(s.m.stack) != depth {
		t.Fatalf("Esc from the menu landed on %q row %d (stack %v), want %q row %d",
			got, s.m.list.Selected, stackNames(s.m.stack), name, selected)
	}
}

func TestALoadLandingForAHiddenTabDoesNotMoveTheVisibleCursor(t *testing.T) {
	var held []tea.Msg
	review := sectionKey(reviewSection)
	s := newSessionHolding(t, twoTabOptions(t), 100, 30, func(msg tea.Msg) bool {
		if l, ok := msg.(loadedMsg); ok && l.key.joined == review.joined {
			held = append(held, msg)
			return true
		}
		return false
	})
	s.press("l", "h", "j")
	if s.m.activeTab != 0 || s.m.list.Selected != 1 {
		t.Fatalf("the walk is not where this test thinks: tab %d row %d", s.m.activeTab, s.m.list.Selected)
	}
	if len(held) == 0 {
		t.Fatal("section 1's load was never sent, so there is nothing to deliver")
	}
	s.hold = nil
	for _, msg := range held {
		s.send(msg)
	}
	if s.m.activeTab != 0 {
		t.Errorf("a hidden tab's load moved the active tab to %d", s.m.activeTab)
	}
	if s.m.list.Selected != 1 {
		t.Errorf("a hidden tab's load moved the visible cursor to row %d", s.m.list.Selected)
	}
}

func TestATabSwitchClampsFocusWhileThePaneIsHidden(t *testing.T) {
	s := newSession(t, twoTabOptions(t), 100, 30)
	s.press("tab")
	if s.m.focus != focusText {
		t.Fatalf("Tab did not focus the detail pane: %v", s.m.focus)
	}
	s.press("l", "p", "h")
	if s.m.focus != focusList {
		t.Errorf("tab 0 came back with focus %v on a hidden pane, want the list", s.m.focus)
	}
	if !s.m.previewHidden {
		t.Errorf("the switch showed the detail pane again; p is one preference across tabs")
	}
}

func TestABannerAboutARowDoesNotFollowATabSwitch(t *testing.T) {
	opts := dashOptions(t, assignedSection, mineSection)
	opts.Issues.(*fakeIssues).detailErr = func(key string) error { return errors.New("cannot read " + key) }
	s := newSession(t, opts, 100, 30)
	if s.m.err == nil {
		t.Fatalf("the first row's detail failure is not on the banner:\n%s", s.screen())
	}
	s.press("l")
	if s.m.err != nil {
		t.Errorf("a banner about a row on tab 0 followed to tab 1: %v", s.m.err)
	}

	// A host-wide failure is about every read, so it stays. Checked on the
	// switch itself: any read landing afterwards says the host is back, which
	// is a different rule (clearErrFor).
	opts = dashOptions(t, assignedSection, mineSection)
	opts.Issues.(*fakeIssues).detailErr = func(string) error { return transport.ErrUnreachable }
	s = newSession(t, opts, 100, 30)
	if s.m.err == nil {
		t.Fatalf("the host-wide failure is not on the banner:\n%s", s.screen())
	}
	next, _ := s.m.Update(keyMsg(t, "l"))
	if m := next.(model); m.err == nil || m.activeTab != 1 {
		t.Errorf("after l (tab %d) the host-wide banner is %v, want it still up", m.activeTab, m.err)
	}
}

// A timed refetch's cursor mark belongs to the tab it was taken on. Its answer
// landing while another tab is on show spends it there and moves nothing.
func TestARefetchMarkIsNeverRestoredIntoAnotherTab(t *testing.T) {
	opts := dashOptions(t, mineSection, assignedSection)
	k := sectionKey(mineSection)
	s, _ := refetchSession(t, opts, nil)
	s.press("j")
	var held []tea.Msg
	s.hold = func(msg tea.Msg) bool {
		if _, tick := msg.(refetchTickMsg); tick {
			return true
		}
		if l, ok := msg.(loadedMsg); ok && l.key == k {
			held = append(held, msg)
			return true
		}
		return false
	}
	s.send(refetchTickMsg{})
	if s.m.refetchKey.joined != k.joined || s.m.refetchTab != 0 || s.m.refetchMark.selected != 1 {
		t.Fatalf("the tick took no mark on tab 0's dashboard: key %q tab %d row %d",
			s.m.refetchKey.joined, s.m.refetchTab, s.m.refetchMark.selected)
	}
	s.press("l")
	if s.m.list.Selected != 0 {
		t.Fatalf("tab 1 opened on row %d", s.m.list.Selected)
	}
	for _, msg := range held {
		s.send(msg)
	}
	if s.m.activeTab != 1 || s.m.list.Selected != 0 {
		t.Errorf("tab 0's refetch answer moved tab %d's cursor to row %d", s.m.activeTab, s.m.list.Selected)
	}
	if s.m.refetchKey.joined != "" {
		t.Errorf("the answer did not spend the mark: %q", s.m.refetchKey.joined)
	}

	// Drilled in, a tick takes no mark at all: the dashboard is not on show.
	s.press("h", "enter")
	s.send(refetchTickMsg{})
	if s.m.refetchKey.joined != "" {
		t.Errorf("a tick under a drilled-in screen took a mark for %q", s.m.refetchKey.joined)
	}
}

// A menu key on a menu replaces it rather than stacking another: a person
// trying 1, then 0, then 2 is looking for the right menu, not building a
// history of them, and one Esc goes back to where the first was opened.
func TestMenuKeysOnAMenuReplaceItAndOneEscReturns(t *testing.T) {
	s := newSession(t, twoFileDiffOptions(t), 100, 30)
	// Into the Diff and onto its second file: Tab on the pull request's own
	// Diff row is refused (a preview takes no focus), so the walk ends a
	// screen deeper, on a row that does take it.
	s.press("j", "enter", "j", "enter", "j", "tab")
	name, selected, depth := s.m.current().Name, s.m.list.Selected, len(s.m.stack)
	if s.m.focus != focusText {
		t.Fatalf("the walk is not where this test thinks: focus %v", s.m.focus)
	}
	for _, step := range []struct{ key, screen string }{
		{"1", "jira-menu"}, {"0", "root"}, {"2", "bb-menu"}, {"2", "bb-menu"},
		{"3", "cf-menu"}, {"0", "root"}, {"0", "root"}, {"1", "jira-menu"},
	} {
		s.press(step.key)
		if got := s.m.current().Name; got != step.screen {
			t.Fatalf("%s opened %q, want %q", step.key, got, step.screen)
		}
		if len(s.m.stack) != depth+1 || len(s.m.marks) != depth {
			t.Fatalf("after %s the stack is %v with %d marks, want one menu above the %d screens it was opened from",
				step.key, stackNames(s.m.stack), len(s.m.marks), depth)
		}
	}
	s.press("esc")
	if got := s.m.current().Name; got != name || s.m.list.Selected != selected || len(s.m.stack) != depth {
		t.Fatalf("one Esc from the menu landed on %q row %d (stack %v), want %q row %d",
			got, s.m.list.Selected, stackNames(s.m.stack), name, selected)
	}
	if s.m.focus != focusText {
		t.Errorf("one Esc from the menu came back with focus %v, want the detail pane it was left on", s.m.focus)
	}
}

// Enter on the root menu's row is the same menu-on-a-menu: the system menu
// takes the root's place, so Esc still goes straight back.
func TestEnterOnTheRootMenuReplacesIt(t *testing.T) {
	s := newSession(t, twoTabOptions(t), 100, 30)
	s.press("enter")
	depth := len(s.m.stack)
	s.press("0", "enter")
	if got := s.m.current().Name; got != "jira-menu" || len(s.m.stack) != depth+1 {
		t.Fatalf("Enter on the root menu left %v, want the Jira menu alone above the PR", stackNames(s.m.stack))
	}
	s.press("esc")
	if got := s.m.current().Name; got != "pr" {
		t.Fatalf("Esc from the Jira menu went to %q, want the PR it was opened from", got)
	}
}
