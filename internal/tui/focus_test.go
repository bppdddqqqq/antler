package tui

import "testing"

// Focus is part of where a person was, so it travels with the cursor: a list
// left with its detail focused comes back that way, and a list drilled into
// always starts on its rows. Before, focus was one model-wide switch that
// push/pop never touched, so Esc from a focused detail returned to a parent
// list whose keys now scrolled a pane the list did not own.

// prList lands on the pull-request list, which has two rows in demoOptions.
func prList(t *testing.T) *session {
	t.Helper()
	s := newSession(t, demoOptions(t), 100, 30)
	s.press("2", "j", "enter")
	if n := len(s.m.list.Rows); n < 2 {
		t.Fatalf("setup: the PR list has %d rows, want at least 2", n)
	}
	return s
}

func TestEscFromADetailWithFocusLandsOnTheListWithFocus(t *testing.T) {
	s := prList(t)
	s.press("enter", "tab")
	if s.m.focus != focusText {
		t.Fatalf("setup: focus %v, want text", s.m.focus)
	}
	s.press("esc")
	if s.m.focus != focusList {
		t.Fatalf("after Esc focus is %v, want the list", s.m.focus)
	}
	before := s.m.list.Selected
	s.press("j")
	if s.m.list.Selected == before {
		t.Fatal("j after Esc did not move the list cursor: focus is stuck on the detail")
	}
}

func TestEscRestoresTheFocusTheParentWasLeftWith(t *testing.T) {
	s := prList(t)
	s.press("tab")
	if s.m.focus != focusText {
		t.Fatalf("setup: focus %v, want text", s.m.focus)
	}
	s.press("enter")
	if s.m.focus != focusList {
		t.Fatalf("setup: the child should start on its list, got %v", s.m.focus)
	}
	s.press("esc")
	if s.m.focus != focusText {
		t.Fatalf("after Esc focus is %v, want the parent's detail", s.m.focus)
	}
}

func TestDrillingInAlwaysStartsOnTheList(t *testing.T) {
	s := prList(t)
	s.press("tab", "enter")
	if s.m.focus != focusList {
		t.Fatalf("the child screen has focus %v, want the list", s.m.focus)
	}
}

func TestARestoredDetailFocusIsClampedWhileThePaneIsHidden(t *testing.T) {
	s := prList(t)
	s.press("tab", "enter", "p")
	if !s.m.previewHidden {
		t.Fatal("setup: p did not hide the pane")
	}
	s.press("esc")
	if s.m.focus != focusList {
		t.Fatalf("a detail focus restored under a hidden pane is %v, want the list", s.m.focus)
	}
}
