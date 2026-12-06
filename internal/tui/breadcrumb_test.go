package tui

import (
	"strings"
	"testing"
)

// Wide enough for the whole crumb beside every key: on a narrower row the
// crumb gives its room to the keys down to its last screen (G-S5).
func TestTheBreadcrumbNamesTheTabAndEveryScreenDrilledInto(t *testing.T) {
	s := newSession(t, twoTabOptions(t), 200, 30)
	s.press("enter", "j", "enter")
	if len(s.m.stack) < 3 {
		t.Fatalf("the walk did not drill in twice: %v", stackNames(s.m.stack))
	}
	want := "  " + mineSection.Title + " › " + s.m.stack[1].Title + " › " + s.m.stack[2].Title
	sc := s.screen()
	if got := sc.row(len(sc) - 1); !strings.HasPrefix(got, want) {
		t.Errorf("the status row is %q, want it to start %q", got, want)
	}
	s.assertFrame(t)
}

func TestTheBreadcrumbKeepsItsLastSegmentAtSixtyColumns(t *testing.T) {
	s := newSession(t, twoTabOptions(t), 60, 16)
	s.press("enter", "j", "enter")
	s.m.push(Screen{Name: "x", Title: "A rather long third screen title"})
	last := s.m.current().Title
	sc := s.screen()
	row := sc.row(len(sc) - 1)
	if !strings.Contains(row, last) {
		t.Errorf("the status row %q lost the deepest title %q", row, last)
	}
	if !strings.Contains(row, "…") {
		t.Errorf("the status row %q was cut without saying so", row)
	}
	sc.assertWellFormed(t, 60, 16)
}

func TestTheBreadcrumbNamesAnotherOrganisationsTab(t *testing.T) {
	opts := twoTabOptions(t)
	opts.Sections[1].From = "other"
	s := newSession(t, opts, 100, 24)
	s.press("l")
	if got := s.m.breadcrumb(); got != reviewSection.Title+" @other" {
		t.Errorf("breadcrumb = %q", got)
	}
}

func TestTheBreadcrumbIsOneLineWhateverATitleSays(t *testing.T) {
	s := newSession(t, twoTabOptions(t), 100, 24)
	s.m.push(Screen{Name: "x", Title: "bad\ntitle\r\nhere"})
	if got := s.m.breadcrumb(); strings.ContainsAny(got, "\r\n") {
		t.Errorf("breadcrumb %q is more than one line", got)
	}
	s.screen().assertWellFormed(t, 100, 24)
}

// The status outranks the crumb: "copied <url>" is feedback a person acts on,
// the crumb is orientation they can recover, so a row that does not fit loses
// the crumb's left first and the status last.
func TestATransientStatusIsWhollyVisibleAndTheCrumbIsWhatIsCut(t *testing.T) {
	s := newSession(t, twoTabOptions(t), 80, 24)
	s.press("enter", "j", "enter")
	s.m.push(Screen{Name: "x", Title: "A rather long third screen title"})
	const msg = "copied https://code.invalid/PROJ/repo-one/pull-requests/823"
	s.m.status = msg
	sc := s.screen()
	row := sc.row(len(sc) - 1)
	if !strings.Contains(row, msg) {
		t.Errorf("the status was cut: %q", row)
	}
	// Cut from its left, or -- with no room to say anything -- left off.
	if strings.Contains(row, mineSection.Title+" › ") {
		t.Errorf("the crumb was not the part cut: %q", row)
	}
	sc.assertWellFormed(t, 80, 24)
}

func TestTheBreadcrumbOfNothingDoesNotPanic(t *testing.T) {
	m := newModel(demoOptions(t))
	m.stack = nil
	if got := m.breadcrumbFit(10); got != "" {
		t.Errorf("breadcrumbFit of an empty stack = %q", got)
	}
	_ = m.statusRow(0)
}

// Under antler tui --fixtures, or $ANTLER_HTTP_REPLAY set by anything at all --
// a cloned repository's settings among them -- nothing on screen came from a
// server, and the command line's stderr notice cannot be shown here, where
// stderr is the screen. So the status row leads with it, on every frame, ahead
// of everything a narrow row cuts: the keys go first, then the crumb, and the
// marker never.
func TestTheStatusRowSaysWhenNothingCameFromAServer(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		set        func(*Options)
	}{
		{"replay", "  " + replayMarker + "   ", func(o *Options) { o.Replaying = "tests/fixtures/replay" }},
		{"record", "  " + recordMarker + "   ", func(o *Options) { o.Recording = "/tmp/rec" }},
	} {
		for _, size := range [][2]int{{120, 30}, {60, 16}, {40, 12}} {
			opts := twoTabOptions(t)
			tc.set(&opts)
			s := newSession(t, opts, size[0], size[1])
			s.press("enter", "j", "enter")
			s.m.status = "copied https://code.invalid/PROJ/repo-one/pull-requests/823"
			sc := s.screen()
			if row := sc.row(len(sc) - 1); !strings.HasPrefix(row, tc.want) {
				t.Errorf("%s at %dx%d: the status row is %q, want it to lead with %q", tc.name, size[0], size[1], row, tc.want)
			}
			s.assertFrame(t)
		}
	}
	plain := newSession(t, twoTabOptions(t), 120, 30)
	sc := plain.screen()
	if row := sc.row(len(sc) - 1); strings.Contains(row, replayMarker) || strings.Contains(row, recordMarker) {
		t.Errorf("with neither seam the status row still carries a marker: %q", row)
	}
}
