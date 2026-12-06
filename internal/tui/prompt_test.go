package tui

import (
	"strings"
	"testing"
)

// G-P3: a prompt shows what is typed. It was cut on the right, so the end of a
// long JQL query -- the part being typed -- was off the screen, and nothing
// but Backspace moved within it.

// promptLine is the prompt's row on the frame, trailing blanks dropped.
func promptLine(t *testing.T, s *session) string {
	t.Helper()
	for _, row := range s.screen() {
		if strings.HasPrefix(row, "  /") {
			return strings.TrimRight(row, " ")
		}
	}
	t.Fatalf("no prompt row on the frame:\n%s", s.screen())
	return ""
}

const longQuery = `project = PROJ AND status in (Open, "In Progress") AND assignee = currentUser() ORDER BY updated`

// Regenerate with: go test ./internal/tui/ -run TestALongPromptScrollsToKeepTheCursorInView -update
func TestALongPromptScrollsToKeepTheCursorInView(t *testing.T) {
	s := newSession(t, demoOptions(t), 60, 20)
	s.press("2", "j", "enter", "/")
	s.typeIn(longQuery)
	s.assertFrame(t)
	s.screen().assertMatchesGolden(t, "prompt-scrolled")
	// The end is what is being typed, so the end is what shows -- with the
	// cursor after it and "…" where the start went.
	line := promptLine(t, s)
	if !strings.HasSuffix(line, "ORDER BY updated_") || !strings.HasPrefix(line, "  /…") {
		t.Fatalf("the prompt row is %q, want the end of the query and the cursor, its start elided", line)
	}
	if w := len([]rune(line)); w > 60 {
		t.Fatalf("the prompt row is %d cells", w)
	}

	// Home (and Ctrl+A) goes to the start, and the window follows it.
	for _, home := range []string{"home", "ctrl+a"} {
		s.press(home)
		line = promptLine(t, s)
		if !strings.HasPrefix(line, "  /project = PROJ AND") || !strings.HasSuffix(line, "…") {
			t.Fatalf("after %s the prompt row is %q, want its start and \"…\" where the rest is", home, line)
		}
		s.press("end")
	}
	// End and Ctrl+E come back.
	s.press("home", "ctrl+e")
	if line = promptLine(t, s); !strings.HasSuffix(line, "updated_") {
		t.Fatalf("after Ctrl+E the prompt row is %q", line)
	}
	s.assertFrame(t)
}

func TestAPromptEditsWhereTheCursorIs(t *testing.T) {
	s := newSession(t, demoOptions(t), 120, 20)
	s.press("2", "j", "enter", "/")
	s.typeIn("status = Open ORDER BY updated")
	// ← seven times lands on the "u" of "updated"; Ctrl+W deletes the word
	// before it, and what is typed then goes in there.
	for i := 0; i < len("updated"); i++ {
		s.press("left")
	}
	s.press("ctrl+w")
	if got := s.m.prompt.typed; got != "status = Open ORDER updated" {
		t.Fatalf("Ctrl+W left %q", got)
	}
	s.typeIn("BY ")
	// → and Delete: past "u", then the "p" is deleted.
	s.press("right", "delete")
	if got := s.m.prompt.typed; got != "status = Open ORDER BY udated" {
		t.Fatalf("typing, → and Delete left %q", got)
	}
	s.press("backspace")
	s.typeIn("up")
	if got := s.m.prompt.typed; got != "status = Open ORDER BY updated" {
		t.Fatalf("Backspace and typing left %q", got)
	}
	// Home, then typing, puts it at the start.
	s.press("home")
	s.typeIn("x ")
	s.press("backspace", "backspace")
	if got := s.m.prompt.typed; got != "status = Open ORDER BY updated" {
		t.Fatalf("typing at the start then deleting it left %q", got)
	}
	// Enter hands over the whole of it, wherever the cursor is.
	s.press("right", "right", "enter")
	if s.m.prompt != nil || s.m.searchQuery != "status = Open ORDER BY updated" {
		t.Fatalf("Enter handed over %q (prompt open: %v)", s.m.searchQuery, s.m.prompt != nil)
	}

	// Ctrl+U clears it.
	s.press("/")
	s.typeIn("something")
	s.press("left", "left", "ctrl+u")
	if got := s.m.prompt.typed; got != "" {
		t.Fatalf("Ctrl+U left %q", got)
	}
	if line := promptLine(t, s); line != "  /_" {
		t.Fatalf("a cleared prompt reads %q", line)
	}
}
