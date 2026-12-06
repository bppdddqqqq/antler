package tui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
)

// The dashboard's refetch timer (#124). No test here waits for a clock: the
// interval is a nanosecond so a re-armed tick is produced at once, and every
// tick is HELD by the harness and delivered by hand, so a test says when a
// tick happens and counts the ticks the model arms.

// refetchSession is a dashboard with the timer on, every refetch tick and
// every 429 self-heal held, and extra deciding what else is held.
func refetchSession(t *testing.T, opts Options, extra func(tea.Msg) bool) (*session, *int) {
	t.Helper()
	opts.RefetchEvery = time.Nanosecond
	armed := new(int)
	s := newSessionHolding(t, opts, 80, 24, func(msg tea.Msg) bool {
		switch msg.(type) {
		case refetchTickMsg:
			*armed++
			return true
		case throttleRetryMsg:
			return true
		}
		return extra != nil && extra(msg)
	})
	return s, armed
}

// Off by default: no interval is no timer, and a dashboard-less session has
// nothing to refetch whatever the interval says.
func TestNoIntervalOrNoSectionsArmsNoTimer(t *testing.T) {
	has := func(cmd tea.Cmd) bool {
		for _, msg := range runCmd(t, cmd) {
			if _, ok := msg.(refetchTickMsg); ok {
				return true
			}
		}
		return false
	}
	off := dashOptions(t, mineSection)
	if has(newModel(off).initCmd) {
		t.Error("a dashboard with no refetch interval armed a timer")
	}
	on := dashOptions(t, mineSection)
	on.RefetchEvery = time.Nanosecond
	if !has(newModel(on).initCmd) {
		t.Error("a dashboard with a refetch interval armed no timer at launch")
	}
	menuOnly := demoOptions(t)
	menuOnly.RefetchEvery = time.Nanosecond
	if has(newModel(menuOnly).initCmd) {
		t.Error("a session with no sections armed a refetch timer it has nothing to refetch for")
	}
}

// A tick asks every shown section again -- the one on show and the ones behind
// other tabs -- and arms exactly one successor.
func TestATickRefetchesEveryShownSectionAndArmsTheNext(t *testing.T) {
	opts := dashOptions(t, mineSection, reviewSection, assignedSection)
	code := opts.Code.(*fakeCode)
	issues := opts.Issues.(*fakeIssues)
	s, armed := refetchSession(t, opts, nil)
	if *armed != 1 {
		t.Fatalf("launch armed %d ticks, want 1", *armed)
	}
	s.press("l", "l", "l") // show every tab, ending on Mine
	codeBefore, issuesBefore := code.calls, len(issues.gotQuery)
	s.send(refetchTickMsg{})
	if got := code.calls - codeBefore; got != 2 {
		t.Errorf("the tick made %d listing calls, want 2, one per code section", got)
	}
	if got := len(issues.gotQuery) - issuesBefore; got != 1 {
		t.Errorf("the tick sent %d issue searches, want 1 for the section behind another tab", got)
	}
	if *armed != 2 {
		t.Errorf("after one tick %d ticks have been armed in all, want 2: each tick arms one successor", *armed)
	}
	if tabs := s.screen().row(0); strings.Contains(tabs, notFetched) {
		t.Errorf("after the refetch landed a tab still reads not-fetched: %q", tabs)
	}
	if s.m.status == "refreshing" {
		t.Errorf("the status line still says %q after the answer landed", s.m.status)
	}
}

// A key still in flight is neither dropped nor asked for again: a tick that
// comes round before a slow host has answered the last one costs nothing for
// that key, rather than a second request for it.
func TestATickLeavesAKeyStillInFlightAlone(t *testing.T) {
	opts := dashOptions(t, mineSection, reviewSection)
	code := opts.Code.(*fakeCode)
	s, _ := refetchSession(t, opts, holdKey(sectionKey(reviewSection)))
	s.press("l", "h") // show Review, whose load is held, and come back
	if !s.m.inflight[sectionKey(reviewSection)] {
		t.Fatal("Review's first-visit load is not in flight; the test is not testing anything")
	}
	before := code.calls
	s.send(refetchTickMsg{})
	if got := code.calls - before; got != 1 {
		t.Errorf("the tick made %d listing calls, want 1: Mine again, and nothing for Review, still in flight", got)
	}
	// And the one on show, held in flight in its turn, is not asked twice by
	// the tick after.
	s.hold = func(msg tea.Msg) bool {
		_, tick := msg.(refetchTickMsg)
		return tick || holdKey(sectionKey(mineSection))(msg) || holdKey(sectionKey(reviewSection))(msg)
	}
	s.send(refetchTickMsg{})
	before = code.calls
	s.send(refetchTickMsg{})
	if got := code.calls - before; got != 0 {
		t.Errorf("a tick with both sections in flight made %d listing calls, want none", got)
	}
}

// The rule that is easy to get wrong: a timed refetch must not clear the 429
// self-heal budget. Only a read that landed, or a person pressing r or R, does
// that. Were the tick to clear it, a host that never stops answering 429 would
// be handed two fresh self-heals on every tick, forever; left alone, the budget
// is spent once and each tick after costs exactly one request.
func TestATimedRefetchDoesNotClearTheThrottleBudget(t *testing.T) {
	for name, order := range map[string][]config.Section{
		"behind another tab": {mineSection, assignedSection},
		"on show":            {assignedSection, mineSection},
	} {
		t.Run(name, func(t *testing.T) {
			opts := dashOptions(t, order...)
			issues := &fakeIssues{err: throttle429(time.Millisecond)}
			opts.Issues = issues
			heals := 0
			k := sectionKey(assignedSection)
			var extra func(tea.Msg) bool
			if name == "behind another tab" {
				extra = holdKey(k)
			}
			s, _ := refetchSession(t, opts, extra)
			if name == "behind another tab" {
				// Show it, leave it with its answer still held, then let
				// a 429 land behind another tab: the background branch.
				s.press("l", "h")
				s.send(loadedMsg{key: k, err: throttle429(time.Millisecond)})
			}
			// Count the self-heals the model schedules. They are held, so
			// they never fire: every request below is the timer's own.
			s.hold = func(msg tea.Msg) bool {
				switch msg.(type) {
				case refetchTickMsg:
					return true
				case throttleRetryMsg:
					heals++
					return true
				}
				return false
			}
			if s.m.throttleTries[k] != 1 {
				t.Fatalf("the first 429 left tries=%d after one 429, want 1", s.m.throttleTries[k])
			}
			assertTicksLeaveTheBudget(t, s, k, &heals, func() int { return len(issues.gotQuery) })
		})
	}
}

const budgetTicks = 6

// assertTicksLeaveTheBudget sends budgetTicks timer ticks and requires that
// none cleared k's self-heal budget, that the heals counted in *heals spent
// it exactly, and that each tick sent exactly one search (searches counts
// them).
func assertTicksLeaveTheBudget(t *testing.T, s *session, k cacheKey, heals *int, searches func() int) {
	t.Helper()
	before := searches()
	for i := 0; i < budgetTicks; i++ {
		s.send(refetchTickMsg{})
		if s.m.throttleTries[k] == 0 {
			t.Fatalf("tick %d cleared the self-heal budget", i+1)
		}
	}
	// One heal was scheduled by the first tab's initial fetch, outside this count; the budget has
	// room for one more, and then none.
	if *heals != maxSelfHeals-1 {
		t.Errorf("%d ticks scheduled %d self-heals, want %d: the budget is being refilled by the timer",
			budgetTicks, *heals, maxSelfHeals-1)
	}
	if s.m.throttleTries[k] != maxSelfHeals {
		t.Errorf("tries = %d after %d ticks, want the budget spent at %d", s.m.throttleTries[k], budgetTicks, maxSelfHeals)
	}
	if got := searches() - before; got != budgetTicks {
		t.Errorf("%d ticks sent %d searches, want exactly one per tick", budgetTicks, got)
	}
}

// The other order: a self-heal still pending when a tick's refetch of the same
// section goes out. The heal fires while that refetch is in flight, and must
// not send a second search for it -- the in-flight rule has to hold whichever
// of the two clocks gets there first.
func TestASelfHealLandingOnATimedRefetchInFlightDoesNotAskTwice(t *testing.T) {
	opts := dashOptions(t, mineSection, assignedSection)
	issues := &fakeIssues{err: throttle429(time.Millisecond)}
	opts.Issues = issues
	k := sectionKey(assignedSection)
	s, _ := refetchSession(t, opts, nil)
	s.press("l", "h") // show Assigned (its first 429) and come back
	// The heal the first 429 scheduled is held; the tick's refetch goes
	// out and its answer is held too, so it is still in flight.
	s.hold = func(msg tea.Msg) bool {
		switch msg.(type) {
		case refetchTickMsg, throttleRetryMsg:
			return true
		}
		return holdKey(k)(msg)
	}
	s.send(refetchTickMsg{})
	if !s.m.inflight[k] {
		t.Fatal("the tick's refetch is not in flight; the test is not testing anything")
	}
	before := len(issues.gotQuery)
	s.send(throttleRetryMsg{key: k})
	if got := len(issues.gotQuery) - before; got != 0 {
		t.Errorf("a self-heal for a section whose timed refetch is in flight sent %d more searches, want none", got)
	}
}

// A tick fires whatever is on top. When that is a screen drilled into from the
// dashboard, its banner and status line are its own: the sections are still
// refetched underneath, and the screen on show is not told about it.
func TestATickLeavesAnotherScreensBannerAndStatusAlone(t *testing.T) {
	opts := dashOptions(t, mineSection, assignedSection)
	code := opts.Code.(*fakeCode)
	s, _ := refetchSession(t, opts, nil)
	s.press("enter")
	if s.m.onDashboard() {
		t.Fatal("Enter did not leave the dashboard")
	}
	s.m.err, s.m.status = errTest, "this screen's own status"
	before := code.calls
	s.send(refetchTickMsg{})
	if code.calls == before {
		t.Error("a tick while another screen was on top refetched nothing")
	}
	if s.m.err != errTest {
		t.Errorf("the tick replaced the banner of a screen it is not refetching: %v", s.m.err)
	}
	if s.m.status != "this screen's own status" {
		t.Errorf("the tick overwrote the status of a screen it is not refetching: %q", s.m.status)
	}
	// And back on the dashboard, the refetched answer is what is shown.
	s.press("esc")
	if tabs := s.screen().row(0); !strings.Contains(tabs, "[Mine (2)]") {
		t.Errorf("back on the dashboard the tab reads %q", tabs)
	}
}

// Dropping the section on show puts its "loading" row in place and clamps the
// cursor to the top. A timer nobody pressed must not leave the next Enter or
// write key aimed at a different row, so the answer puts the cursor back.
func TestATickOnTheSectionOnShowKeepsTheCursor(t *testing.T) {
	opts := dashOptions(t, mineSection, assignedSection)
	s, _ := refetchSession(t, opts, nil)
	s.press("j")
	if s.m.list.Selected != 1 {
		t.Fatalf("j left the cursor on row %d", s.m.list.Selected)
	}
	// Held first, to see the state in between.
	s.hold = func(msg tea.Msg) bool {
		_, tick := msg.(refetchTickMsg)
		return tick || holdKey(sectionKey(mineSection))(msg)
	}
	s.send(refetchTickMsg{})
	if s.m.status != "refreshing" {
		t.Errorf("status = %q while the section on show is being refetched", s.m.status)
	}
	// Then the answer, landing.
	s.send(loadedFor(t, runCmd(t, sectionLoad(s.m.cache, s.m.opts, 0)()), sectionKey(mineSection)))
	if s.m.list.Selected != 1 {
		t.Errorf("after the refetch the cursor is on row %d, want 1, where the tick found it", s.m.list.Selected)
	}
	if !strings.Contains(s.screen().row(3), "▌ #812") {
		t.Errorf("the cursor is not drawn on the row it was on:\n%s", s.screen())
	}
	// A later r on the same tab is a person's own refresh and starts at the
	// top as it always did: the mark was spent by the answer above.
	s.hold = func(msg tea.Msg) bool { _, tick := msg.(refetchTickMsg); return tick }
	s.press("r")
	if s.m.list.Selected != 0 {
		t.Errorf("r restored a spent refetch mark: cursor on row %d", s.m.list.Selected)
	}
}

// The answer a modal swallows spends the mark too. Left set, the next answer
// for that key -- a person's own r, after the modal closed -- would put the
// cursor back on a row they have long since stopped caring about.
func TestARefetchAnswerTheModalSwallowedSpendsTheCursorMark(t *testing.T) {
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
	if len(held) != 1 {
		t.Fatalf("held %d answers for the section on show, want the tick's one", len(held))
	}
	s.m.modal = &modal{}
	s.send(held[0])
	s.m.modal = nil
	s.hold = func(msg tea.Msg) bool { _, tick := msg.(refetchTickMsg); return tick }
	s.press("r")
	if s.m.list.Selected != 0 {
		t.Errorf("r after a swallowed refetch answer put the cursor on row %d; the mark outlived its answer", s.m.list.Selected)
	}
}

// The modal swallows every message while it is open. A tick must not be one of
// them -- each tick arms the next, so a swallowed one would end the timer for
// the session -- and it asks for nothing behind the modal, whose answers would
// be swallowed too.
func TestATickWhileAModalIsOpenReArmsAndAsksNothing(t *testing.T) {
	opts := dashOptions(t, mineSection, assignedSection)
	code := opts.Code.(*fakeCode)
	s, armed := refetchSession(t, opts, nil)
	s.m.modal = &modal{}
	before, armedBefore := code.calls, *armed
	s.send(refetchTickMsg{})
	if code.calls != before {
		t.Errorf("a tick behind an open modal made %d listing calls", code.calls-before)
	}
	if *armed != armedBefore+1 {
		t.Fatalf("a tick behind an open modal armed %d successors, want 1: the timer has stopped", *armed-armedBefore)
	}
	if _, _, ok := s.m.cache.get(sectionKey(mineSection)); !ok {
		t.Error("a tick behind an open modal dropped a section it did not ask for again")
	}
	s.m.modal = nil
	s.send(refetchTickMsg{})
	if code.calls == before {
		t.Error("the tick after the modal closed refetched nothing")
	}
}

// A pull request's checks and merge check are read off the pull request, but
// were read once, when its screen opened (P4-C's follow-up): the refetch timer
// re-read the list, and with it the pull request, and left them -- "running"
// stayed running beside a pull request the tick had just refreshed. They are
// asked again whenever the pull request is: a list's seed or its own read
// drops them, and the screen showing them reads them anew.
func TestATickRefetchesAPullRequestsChecksWithIt(t *testing.T) {
	opts := dashOptions(t, reviewSection)
	code := opts.Code.(*fakeCode)
	pr := code.prs[0]
	code.pr = &pr
	code.merge = &forge.MergeCheck{CanMerge: true, Vetoes: []forge.Veto{}}
	seam := &checksSeam{checks: []forge.Check{{Key: "build", Name: "build", State: forge.CheckRunning}}}
	opts.PRChecks = seam.read
	s, _ := refetchSession(t, opts, nil)
	s.press("enter")
	if c := s.m.current(); c == nil || c.Name != "pr" {
		t.Fatalf("Enter opened %+v, want the pull request's own screen", c)
	}
	if seam.calls != 1 || code.mergeCalls != 1 {
		t.Fatalf("opening the pull request read its checks %d times and its merge check %d, want once each",
			seam.calls, code.mergeCalls)
	}
	if !s.screen().contains("1 running") {
		t.Fatalf("the overview does not say the check is running:\n%s", s.screen())
	}

	seam.checks = []forge.Check{{Key: "build", Name: "build", State: forge.CheckSuccess}}
	s.send(refetchTickMsg{})
	if seam.calls != 2 || code.mergeCalls != 2 {
		t.Errorf("after the tick the checks were read %d times and the merge check %d, want twice each: "+
			"they refetch with the pull request", seam.calls, code.mergeCalls)
	}
	sc := s.screen()
	s.assertFrame(t)
	if !sc.contains("Checks   1 passed") || sc.contains("running") {
		t.Errorf("the overview still says what the tick re-read:\n%s", sc)
	}
	sc.assertMatchesGolden(t, "pr-checks-after-tick")

	// No spin: nothing but the next tick asks again.
	before := seam.calls
	s.press("j", "k")
	if seam.calls != before {
		t.Errorf("moving off and back asked for the checks again (%d reads, want %d)", seam.calls, before)
	}
}
