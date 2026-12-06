package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func wheelAt(x, y int, down bool) tea.MouseMsg {
	b := tea.MouseButtonWheelUp
	if down {
		b = tea.MouseButtonWheelDown
	}
	return tea.MouseMsg{X: x, Y: y, Button: b, Action: tea.MouseActionPress}
}

// #233: over the detail pane the wheel scrolls the detail and leaves the list
// alone -- a terminal turning it into arrow keys moved the selection instead.
func TestTheWheelOverTheDetailScrollsItAndNotTheList(t *testing.T) {
	s := newSession(t, demoOptions(t), 80, 24)
	s.press("1", "enter")
	long := strings.Repeat("a line of the detail\n", 60)
	s.m.text.setText(long, s.m.textWidth())
	before := s.m.list.Selected

	s.send(wheelAt(60, 5, true))
	if s.m.list.Selected != before {
		t.Fatalf("the wheel over the detail moved the list from row %d to %d", before, s.m.list.Selected)
	}
	if s.m.text.Top != wheelLines {
		t.Fatalf("the detail scrolled to %d, want %d", s.m.text.Top, wheelLines)
	}
	s.send(wheelAt(60, 5, false))
	if s.m.text.Top != 0 {
		t.Fatalf("wheel up left the detail at %d", s.m.text.Top)
	}
}

func TestTheWheelOverTheListMovesTheCursor(t *testing.T) {
	s := newSession(t, demoOptions(t), 80, 24)
	s.press("1", "enter", "tab") // focus on the detail: the pointer decides, not focus
	s.send(wheelAt(5, 3, true))
	if s.m.list.Selected != 1 {
		t.Fatalf("the wheel over the list left the cursor on row %d", s.m.list.Selected)
	}
	s.assertFrame(t)
}

// The status bar is not a pane, and with the preview hidden the list is the
// whole row.
func TestTheWheelIgnoresTheStatusBarAndFollowsAHiddenPreview(t *testing.T) {
	s := newSession(t, demoOptions(t), 80, 24)
	s.press("1", "enter")
	s.send(wheelAt(5, 23, true))
	if s.m.list.Selected != 0 {
		t.Fatalf("a wheel over the status bar moved the cursor to %d", s.m.list.Selected)
	}
	s.press("p")
	s.send(wheelAt(70, 3, true))
	if s.m.list.Selected != 1 {
		t.Fatalf("with the preview hidden, the right half is the list; cursor on %d", s.m.list.Selected)
	}
}
