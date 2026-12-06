package tui

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/bppdddqqqq/antler/internal/render"

	tea "github.com/charmbracelet/bubbletea"
)

// The screen harness.
//
// Everything else in this package tests a function: does this renderer
// produce these rows, does this key build this spec. That leaves the one gap
// CLAUDE.md names by name -- "a renderer can be wrong on screen while its unit
// test passes", which is how wrap_text collapsed the diff viewer's column
// alignment with a green suite. A unit test asserts what its author believed
// the function does; it cannot see the frame.
//
// This closes as much of that gap as is reachable without a terminal. It
// drives the model the way the bubbletea runtime does -- a message in,
// commands out, their messages back in until nothing is pending -- and then
// looks at the FRAME: the characters a person would see, with the styling
// stripped. Three things become checkable that were not:
//
//   - the frame's shape: every row exactly as wide as the terminal, and as
//     many rows as the terminal has, at any size;
//   - what is actually on it, by reading rows rather than by trusting that a
//     row a renderer produced reached the screen;
//   - that it does not change by accident, against a golden.
//
// What it still cannot see is a real terminal: escape sequences, the alt
// screen, a resize arriving mid-frame, and anything about how a terminal
// emulator interprets what it is handed. The walk in a real terminal stays an
// obligation -- this narrows what it has to catch, it does not replace it.

var updateGoldens = flag.Bool("update", false, "rewrite the screen goldens")

// session is a model being driven like the runtime drives it.
type session struct {
	t             *testing.T
	m             model
	width, height int
	// hold, when set, keeps a message from ever reaching the model: it is
	// still in flight, as far as the model can tell. That is how a frame is
	// taken with one dashboard section still loading -- the harness runs
	// every command to completion, so "not landed yet" has to be arranged
	// rather than waited for.
	hold func(tea.Msg) bool
	// ciRedraws counts the CI redraw ticks the model armed. They are always
	// held -- a tick that re-arms itself would never let the harness settle --
	// so a test delivers one by hand when it wants a redraw.
	ciRedraws int
}

// newSession starts one at a fixed size.
//
// The size arrives as a message, exactly as it does in the real program:
// bubbletea has no way to hand it over at construction, and a model that
// renders before the first WindowSizeMsg is a case worth having in the
// harness rather than around it.
//
// The debounce is cut to nothing. It is a property of the fetch schedule, not
// of the frame, and leaving it at 150ms would make every screen test sleep --
// its own behaviour is pinned by TestScrollingAListDoesNotFetchADetailPerRow
// PassedOver, which drives the tick by hand.
func newSession(t *testing.T, opts Options, width, height int) *session {
	t.Helper()
	return newSessionHolding(t, opts, width, height, nil)
}

// newSessionHolding is newSession with some messages never delivered. See
// session.hold.
func newSessionHolding(t *testing.T, opts Options, width, height int, hold func(tea.Msg) bool) *session {
	t.Helper()
	// Styling is stripped from the frame anyway, but NO_COLOR keeps the
	// bytes simple enough that a failure prints legibly.
	t.Setenv("NO_COLOR", "1")
	if opts.selectDebounce == 0 {
		opts.selectDebounce = time.Nanosecond
	}
	if opts.ciRedrawEvery == 0 {
		opts.ciRedrawEvery = time.Nanosecond
	}
	s := &session{t: t, m: newModel(opts), width: width, height: height, hold: hold}
	// The wall clock, in UTC: a detail pane says an old time as a date in the
	// clock's own location (when), which in the program is the machine's,
	// and a golden must not change with the zone of whoever runs it.
	s.m.cache.clock = func() time.Time { return time.Now().UTC() }
	s.run(s.m.initCmd)
	s.send(tea.WindowSizeMsg{Width: width, Height: height})
	return s
}

// send delivers one message and settles everything it sets off.
func (s *session) send(msg tea.Msg) {
	s.t.Helper()
	next, cmd := s.m.Update(msg)
	s.m = next.(model)
	s.run(cmd)
}

// run works a command's messages back into the model until nothing is
// pending, which is what the runtime's own loop does.
//
// The cap is a guard, not a limit anyone should reach: a model that answers
// every message with another one would otherwise hang the suite instead of
// failing it.
func (s *session) run(cmd tea.Cmd) {
	s.t.Helper()
	queue := runCmd(s.t, cmd)
	for i := 0; len(queue) > 0; i++ {
		if i > 256 {
			s.t.Fatal("the model has not settled after 256 messages; something is answering every message with another")
		}
		msg := queue[0]
		queue = queue[1:]
		if _, quit := msg.(tea.QuitMsg); quit {
			continue
		}
		if _, redraw := msg.(ciRedrawMsg); redraw {
			s.ciRedraws++
			continue
		}
		if s.hold != nil && s.hold(msg) {
			continue
		}
		next, next2 := s.m.Update(msg)
		s.m = next.(model)
		queue = append(queue, runCmd(s.t, next2)...)
	}
}

// press sends keystrokes, named the way the keymap names them.
func (s *session) press(keys ...string) {
	s.t.Helper()
	for _, k := range keys {
		s.send(keyMsg(s.t, k))
	}
}

// cursorTo presses j until match accepts the selected row's payload.
func (s *session) cursorTo(match func(any) bool) {
	s.t.Helper()
	for i := 0; i < 50; i++ {
		if match(s.m.list.current()) {
			return
		}
		s.press("j")
	}
	s.t.Fatal("no row matched")
}

// typeIn sends one character at a time, which is what a prompt sees.
func (s *session) typeIn(text string) {
	s.t.Helper()
	for _, r := range text {
		if r == ' ' {
			s.send(tea.KeyMsg{Type: tea.KeySpace})
			continue
		}
		s.send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
}

// keyMsg turns a key's name into the message bubbletea would deliver.
func keyMsg(t *testing.T, name string) tea.KeyMsg {
	t.Helper()
	switch name {
	case "enter":
		return tea.KeyMsg{Type: tea.KeyEnter}
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEsc}
	case "tab":
		return tea.KeyMsg{Type: tea.KeyTab}
	case "shift+tab":
		return tea.KeyMsg{Type: tea.KeyShiftTab}
	case "space":
		return tea.KeyMsg{Type: tea.KeySpace}
	case "backspace":
		return tea.KeyMsg{Type: tea.KeyBackspace}
	case "up":
		return tea.KeyMsg{Type: tea.KeyUp}
	case "down":
		return tea.KeyMsg{Type: tea.KeyDown}
	case "ctrl+d":
		return tea.KeyMsg{Type: tea.KeyCtrlD}
	case "ctrl+u":
		return tea.KeyMsg{Type: tea.KeyCtrlU}
	case "ctrl+c":
		return tea.KeyMsg{Type: tea.KeyCtrlC}
	case "left":
		return tea.KeyMsg{Type: tea.KeyLeft}
	case "right":
		return tea.KeyMsg{Type: tea.KeyRight}
	case "home":
		return tea.KeyMsg{Type: tea.KeyHome}
	case "end":
		return tea.KeyMsg{Type: tea.KeyEnd}
	case "delete":
		return tea.KeyMsg{Type: tea.KeyDelete}
	case "ctrl+a":
		return tea.KeyMsg{Type: tea.KeyCtrlA}
	case "ctrl+e":
		return tea.KeyMsg{Type: tea.KeyCtrlE}
	case "ctrl+w":
		return tea.KeyMsg{Type: tea.KeyCtrlW}
	}
	r := []rune(name)
	if len(r) != 1 {
		t.Fatalf("the harness does not know the key %q", name)
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: r}
}

// ansi matches the escape sequences lipgloss writes, and the OSC 52 sequence a
// copy to the terminal's clipboard rides ahead of the frame in -- which takes
// no cell on screen. The frame is compared with them removed: what a person
// reads is the characters, and a golden full of escapes fails on a palette
// change that nobody can see.
var ansi = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]|\x1b\][^\x07]*\x07`)

// reporter is as much of *testing.T as the shape check needs. It is an
// interface so the check can be run against a recorder and PROVED to bite --
// an assertion nobody has watched fail is an assertion that might be checking
// nothing, which is the same reasoning TestTheBoundaryScannerActuallyBites
// already runs on.
type reporter interface {
	Helper()
	Errorf(format string, args ...any)
}

// screenshot is one frame, one string per row, styling stripped.
type screenshot []string

// screen splits the frame the way bubbletea's renderer splits it, and
// DISCARDS NOTHING.
//
// It used to drop a trailing empty row, on the belief -- written down in a
// comment -- that "a trailing newline is the end of the last row, not a row of
// its own". That belief is wrong about the only reader that matters: the
// renderer splits on "\n" and counts what it gets, so a trailing newline IS a
// row. The harness therefore stripped the exact evidence of the defect it
// exists to catch, and a frame one row taller than the terminal -- whose top
// row bubbletea then drops -- reached users through a green suite.
func (s *session) screen() screenshot {
	return screenshot(strings.Split(ansi.ReplaceAllString(s.m.View(), ""), "\n"))
}

func (sc screenshot) String() string { return strings.Join(sc, "\n") + "\n" }

// contains reports whether any row holds the text. It is deliberately a check
// on the FRAME rather than on a renderer's return value: the two differ every
// time something is drawn off the bottom, cut off at the right, or drawn over.
func (sc screenshot) contains(text string) bool {
	for _, row := range sc {
		if strings.Contains(row, text) {
			return true
		}
	}
	return false
}

// row is the nth row, or "" past the end.
func (sc screenshot) row(n int) string {
	if n < 0 || n >= len(sc) {
		return ""
	}
	return sc[n]
}

// assertWellFormed is the shape check, and it is the half of this harness that
// catches what a unit test cannot.
//
// Every row must be exactly the terminal's width and there must be exactly as
// many rows as the terminal has lines. Both directions are failures a person
// sees and a renderer's own test does not: a row wider than the terminal wraps
// and shoves everything below it down a line, and a frame shorter than the
// terminal leaves the status bar floating in the middle of the screen instead
// of pinned to the bottom.
func (sc screenshot) assertWellFormed(t reporter, width, height int) {
	t.Helper()
	// The trailing-newline shape is called out by name rather than left to
	// the two generic complaints it would otherwise raise ("one row too
	// many", "row N is 0 cells wide"), because neither of those says what a
	// reader has to know to fix it: the extra row is a byte at the end of the
	// string, and the row a person LOSES to it is the first one, not the last.
	if len(sc) == height+1 && sc[len(sc)-1] == "" {
		t.Errorf("the frame ends with a trailing newline, so it splits into %d lines for a %d-row "+
			"terminal. bubbletea's renderer splits the view on \"\\n\" and keeps the LAST %d lines, "+
			"so the FIRST row (%q) would never be displayed: the pane headings vanish, every row "+
			"moves up one, and the status bar sits a row above the bottom. Return the rows joined "+
			"by \"\\n\" with nothing after them.", len(sc), height, height, sc.row(0))
	}
	if len(sc) != height {
		t.Errorf("the frame is %d rows for a %d-row terminal:\n%s", len(sc), height, sc)
	}
	for i, row := range sc {
		// Cells, not runes (#154): a terminal gives a wide character two
		// columns, so a rune count passes a row that wraps on screen.
		if n := render.Width(row); n != width {
			t.Errorf("row %d is %d cells wide, want %d: %q", i, n, width, row)
		}
		if strings.ContainsAny(row, "\t\r") {
			t.Errorf("row %d carries a control character: %q", i, row)
		}
	}
}

// assertMatchesGolden compares the frame with the one on record, or rewrites
// it under -update.
//
// The goldens live under tests/fixtures/ rather than in internal/tui/testdata/
// because the company-value scanner skips any directory named testdata, and a
// frame is exactly the kind of file a project key or a hostname would end up
// in.
func (sc screenshot) assertMatchesGolden(t *testing.T, name string) {
	t.Helper()
	path := filepath.Join("..", "..", "tests", "fixtures", "tui", "screens", name+".txt")
	if *updateGoldens {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(sc.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v\nrun: go test ./internal/tui/ -run %s -update", err, t.Name())
	}
	if got := sc.String(); got != string(want) {
		t.Errorf("the frame has changed.\n--- on record ---\n%s\n--- now ---\n%s\n"+
			"if this is the change you meant, run: go test ./internal/tui/ -run %s -update",
			want, got, t.Name())
	}
}

// recorder stands in for *testing.T so the shape check can be watched failing.
type recorder struct{ failures []string }

func (r *recorder) Helper() {}
func (r *recorder) Errorf(format string, args ...any) {
	r.failures = append(r.failures, fmt.Sprintf(format, args...))
}

// TestTheFrameCheckActuallyBites plants each defect the shape check exists for
// and requires it to be reported.
//
// A check that has never been watched failing might be checking nothing, and
// this one is the whole reason the harness exists -- it is what stands in for
// looking at a terminal. Both defects below were live in this package when it
// was first written: the frame was as tall as its content, and a tab in a
// diff line made a row three cells too wide.
func TestTheFrameCheckActuallyBites(t *testing.T) {
	for _, tc := range []struct {
		name string
		sc   screenshot
		want string
	}{
		{"a row wider than the terminal", screenshot{"12345", "1234", "1234"}, "cells wide"},
		{"a row narrower than the terminal", screenshot{"123", "1234", "1234"}, "cells wide"},
		// Four runes and six cells: a rune count passes it, a terminal wraps it (#154).
		{"a wide character counted as one cell", screenshot{"世界ab", "1234", "1234"}, "cells wide"},
		{"a frame shorter than the terminal", screenshot{"1234"}, "rows for a"},
		{"a frame taller than the terminal", screenshot{"1234", "1234", "1234", "1234"}, "rows for a"},
		{"a frame that ends with a trailing newline", screenshot{"1234", "1234", "1234", ""}, "trailing newline"},
		{"a tab that a terminal would expand", screenshot{"12\t4", "1234", "1234"}, "control character"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var r recorder
			tc.sc.assertWellFormed(&r, 4, 3)
			if len(r.failures) == 0 {
				t.Fatalf("the shape check passed %v; it must not", tc.sc)
			}
			var found bool
			for _, f := range r.failures {
				found = found || strings.Contains(f, tc.want)
			}
			if !found {
				t.Fatalf("reported %v, want something about %q", r.failures, tc.want)
			}
		})
	}
	// And it passes a frame that is actually the terminal's shape, or it
	// would be a check that fails on everything.
	var r recorder
	screenshot{"1234", "1234", "1234"}.assertWellFormed(&r, 4, 3)
	if len(r.failures) != 0 {
		t.Fatalf("a well-formed frame was reported: %v", r.failures)
	}

	// The tab row not counted in listHeight (#122). The same class as the two
	// defects above -- a row drawn that the arithmetic did not count -- and
	// the one the shape check CANNOT see on its own: View cuts the frame to
	// the terminal's height, so the frame stays exactly the right shape and
	// what is lost is the status bar, cut off the bottom by the row nobody
	// counted. So this is planted against assertStatusBarLast, which is what
	// the dashboard's frame tests run beside the shape check.
	t.Run("the tab row not counted in listHeight", func(t *testing.T) {
		planted := screenshot{"tabs", "head", "row1"} // "stat" was cut off
		var r recorder
		planted.assertWellFormed(&r, 4, 3)
		if len(r.failures) != 0 {
			t.Fatalf("the shape check reported %v -- this defect keeps the shape, which is the "+
				"point of planting it against the other check", r.failures)
		}
		planted.assertStatusBarLast(&r, "stat")
		if len(r.failures) == 0 || !strings.Contains(r.failures[0], "status bar") {
			t.Fatalf("a frame whose status bar was pushed off the bottom was reported as %v", r.failures)
		}
		var ok recorder
		screenshot{"tabs", "head", "stat"}.assertStatusBarLast(&ok, "stat")
		if len(ok.failures) != 0 {
			t.Fatalf("a frame ending in its status bar was reported: %v", ok.failures)
		}
	})
}

// assertStatusBarLast requires the frame's last row to be the status bar the
// model would draw. The shape check cannot see a row nobody counted: View cuts
// the frame to the terminal's height, so it stays the right shape and loses its
// BOTTOM row instead -- the status bar, where every hint and every refusal is
// said. It compares against the model's own statusRow rather than looking for
// "q quit", which a status line long enough to push the keys off would fail and
// a list row mentioning quitting would pass.
func (sc screenshot) assertStatusBarLast(t reporter, want string) {
	t.Helper()
	if got := sc.row(len(sc) - 1); got != want {
		t.Errorf("the last row is %q, want the status bar %q: a row the frame did not count "+
			"pushed it off the bottom", got, want)
	}
}

// assertFrame is both checks at the session's own size.
func (s *session) assertFrame(t *testing.T) {
	t.Helper()
	sc := s.screen()
	sc.assertWellFormed(t, s.width, s.height)
	sc.assertStatusBarLast(t, ansi.ReplaceAllString(s.m.statusRow(s.width), ""))
}

// TestTheFrameIsExactlyAsManyLinesAsTheTerminalHasRows grades View()'s STRING,
// which is the one thing the harness above structurally cannot.
//
// The property is bubbletea's, not this package's. Its standard renderer does
// `strings.Split(view, "\n")` and then, in its own words, "drops lines from
// the top of the render buffer" when the result is longer than the terminal:
//
//	if r.height > 0 && len(newLines) > r.height {
//	    newLines = newLines[len(newLines)-r.height:]
//	}
//
// (standard_renderer.go, v1.3.10). So the renderer's unit of a row is a
// split on "\n", and a frame of `height` rows followed by a trailing newline
// splits into `height+1` lines -- one too many, paid for by the FIRST row.
// That is what made every pane heading invisible, shifted every row up one,
// and left the status bar a row above the bottom of the terminal.
//
// This is NOT redundant with assertWellFormed, and deleting it as such is the
// mistake it exists to prevent: assertWellFormed reads a screenshot, and a
// screenshot is already the product of a split that the harness performs
// itself. This reads the bytes the renderer is handed.
func TestTheFrameIsExactlyAsManyLinesAsTheTerminalHasRows(t *testing.T) {
	for _, size := range []struct{ w, h int }{{80, 24}, {40, 12}, {200, 60}, {60, 15}, {132, 40}} {
		for _, walk := range []struct {
			name string
			keys []string
		}{
			{"the root menu", nil},
			{"a pull-request list", []string{"2", "j", "enter"}},
			{"one pull request", []string{"2", "j", "enter", "enter"}},
			{"a diff", []string{"2", "j", "enter", "enter", "j", "enter"}},
			{"my issues", []string{"1", "enter"}},
			{"the help", []string{"?"}},
		} {
			t.Run(fmt.Sprintf("%dx%d %s", size.w, size.h, walk.name), func(t *testing.T) {
				s := newSession(t, demoOptions(t), size.w, size.h)
				s.press(walk.keys...)
				lines := strings.Split(s.m.View(), "\n")
				if len(lines) != size.h {
					t.Errorf("View() splits into %d lines for a %d-row terminal; bubbletea keeps "+
						"the last %d and drops the rest from the TOP, so %d row(s) would never be "+
						"displayed. A trailing newline counts as a line here: %v",
						len(lines), size.h, size.h, len(lines)-size.h,
						strings.HasSuffix(s.m.View(), "\n"))
				}
			})
		}
	}
}
