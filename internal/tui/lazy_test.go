package tui

import (
	"strings"
	"testing"
)

// A tab past the first is fetched when it is first shown, not at launch: the
// startup cost is one tab's reads, and a tab never shown reads "…".

func TestOnlyTheLandingTabIsFetchedAtStart(t *testing.T) {
	opts := dashOptions(t, mineSection, reviewSection, assignedSection)
	code := opts.Code.(*fakeCode)
	issues := opts.Issues.(*fakeIssues)
	s := newSession(t, opts, 100, 24)
	if code.calls != 1 {
		t.Errorf("launch made %d listing calls, want 1, Mine's own", code.calls)
	}
	if len(issues.gotQuery) != 0 {
		t.Errorf("launch sent issue searches %+v, want none", issues.gotQuery)
	}
	row := s.screen().row(0)
	for _, want := range []string{"Review …", "Assigned to me …"} {
		if !strings.Contains(row, want) {
			t.Errorf("the tab row %q lacks %q", row, want)
		}
	}
}

func TestATabIsFetchedTheFirstTimeItIsShownAndNotAgain(t *testing.T) {
	opts := dashOptions(t, mineSection, reviewSection, assignedSection)
	code := opts.Code.(*fakeCode)
	s := newSession(t, opts, 100, 24)
	before := code.calls
	s.press("l")
	if code.calls != before+1 {
		t.Errorf("showing Review made %d listing calls, want 1", code.calls-before)
	}
	s.press("h", "l")
	if code.calls != before+1 {
		t.Errorf("revisiting made %d more listing calls, want none", code.calls-before-1)
	}
}

func TestRefreshAllRefetchesOnlyShownTabs(t *testing.T) {
	opts := dashOptions(t, mineSection, reviewSection, assignedSection)
	code := opts.Code.(*fakeCode)
	issues := opts.Issues.(*fakeIssues)
	s := newSession(t, opts, 100, 24)
	s.press("l")
	before := code.calls
	s.press("R")
	if got := code.calls - before; got != 2 {
		t.Errorf("R made %d listing calls, want 2, Mine and Review", got)
	}
	if len(issues.gotQuery) != 0 {
		t.Errorf("R searched issues for a tab never shown: %+v", issues.gotQuery)
	}
	if row := s.screen().row(0); !strings.Contains(row, "Assigned to me …") {
		t.Errorf("Assigned no longer reads …: %q", row)
	}
}

func TestATickRefetchesOnlyShownTabs(t *testing.T) {
	opts := dashOptions(t, mineSection, reviewSection, assignedSection)
	code := opts.Code.(*fakeCode)
	issues := opts.Issues.(*fakeIssues)
	s, armed := refetchSession(t, opts, nil)
	s.press("l")
	before := code.calls
	s.send(refetchTickMsg{})
	if got := code.calls - before; got != 2 {
		t.Errorf("the tick made %d listing calls, want 2", got)
	}
	if len(issues.gotQuery) != 0 {
		t.Errorf("the tick searched issues for a tab never shown: %+v", issues.gotQuery)
	}
	if *armed != 2 {
		t.Errorf("%d ticks armed, want 2", *armed)
	}
}

func TestAFirstVisitDoesNotResetAThrottleBudget(t *testing.T) {
	opts := dashOptions(t, mineSection, reviewSection, assignedSection)
	k := sectionKey(reviewSection)
	// Held, so no landed read resets the budget under the assertion: that
	// reset is the rail's other legitimate cause.
	s := newSessionHolding(t, opts, 100, 24, holdKey(k))
	s.m.throttleTries[k] = 1
	s.press("l")
	if got := s.m.throttleTries[k]; got != 1 {
		t.Errorf("a first visit changed the throttle budget to %d, want 1", got)
	}
}
