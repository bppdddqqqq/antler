package tui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/render"
)

// G-S5: the footer teaches the keys. No screen mentioned `?`; at 80 columns
// hints were cut mid-word (`j/`, `Esc b`, `0 men`, a lone `E`); the pull
// request's breadcrumb left no room for them; write keys never appeared; and
// a modal's footer still said `q quit  j/k move` while q was typed into it.

// footerScreens is a walk to every kind of screen the footer differs on.
var footerScreens = []struct {
	name string
	keys []string
}{
	{"root", nil},
	{"prs", []string{"2", "j", "enter"}},
	{"pr", []string{"2", "j", "enter", "enter"}},
	{"diff", []string{"2", "j", "enter", "enter", "j", "enter"}},
	{"threads", []string{"2", "j", "enter", "enter", "j", "j", "enter"}},
	{"branches", []string{"2", "j", "j", "enter"}},
	{"issues", []string{"1", "enter"}},
	{"issue", []string{"1", "enter", "enter"}},
	{"help", []string{"?"}},
}

// keysPart is the row's keys: what follows its last three-space gap.
func keysPart(row string) string {
	row = strings.TrimRight(row, " ")
	if i := strings.LastIndex(row, "   "); i >= 0 {
		return row[i+3:]
	}
	return row
}

// wholeHints reports whether keys is some of hints, each whole, in the order
// they are drawn -- never a hint cut, never one the screen did not offer.
func wholeHints(keys string, hints []keyHint, sep string) bool {
	parts := strings.Split(keys, sep)
	at := 0
	for _, p := range parts {
		found := false
		for at < len(hints) {
			at++
			if hints[at-1].text() == p {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func TestEveryFooterOffersHelpAndCutsNoHintMidWord(t *testing.T) {
	for _, width := range []int{40, 60, 72, 80, 100, 132} {
		for _, walk := range footerScreens {
			t.Run(fmt.Sprintf("%d %s", width, walk.name), func(t *testing.T) {
				s := newSession(t, demoOptions(t), width, 24)
				s.press(walk.keys...)
				row := ansi.ReplaceAllString(s.m.statusRow(width), "")
				hints, sep := s.m.statusKeys(oneLine(s.m.status))
				keys := keysPart(row)
				if !strings.HasSuffix(keys, "? help") && !strings.HasSuffix(keys, "? close") {
					t.Fatalf("the row does not end in ? help: %q", row)
				}
				if !wholeHints(keys, hints, sep) {
					t.Fatalf("the keys %q are not whole hints of %v", keys, hints)
				}
			})
		}
	}
}

// The screens whose main write the footer names, and the breadcrumb giving
// up its room for it: the pull request's left none at 80 columns.
func TestTheFooterNamesTheScreensMainWrite(t *testing.T) {
	for _, c := range []struct {
		walk []string
		want string
	}{
		{[]string{"2", "j", "enter"}, "v approve"},
		{[]string{"2", "j", "enter", "enter"}, "v approve"},
		{[]string{"2", "j", "enter", "enter", "j", "enter"}, "c comment"},
		{[]string{"2", "j", "enter", "enter", "j", "j", "enter"}, "c reply"},
		{[]string{"2", "j", "j", "enter"}, "C new PR"},
		{[]string{"1", "enter"}, "a assign me"},
	} {
		s := newSession(t, demoOptions(t), 80, 24)
		s.press(c.walk...)
		row := ansi.ReplaceAllString(s.m.statusRow(80), "")
		if !strings.Contains(row, c.want) || !strings.Contains(row, "? help") {
			t.Errorf("on %s at 80 columns the row is %q, want %q and ? help", s.m.current().Name, row, c.want)
		}
		if !strings.Contains(row, "› ") && !strings.Contains(row, s.m.current().Title) {
			t.Errorf("on %s the breadcrumb is gone: %q", s.m.current().Name, row)
		}
	}
}

// x is the host's own word in the footer, as in the help; and under
// --read-only, where no write runs, no write key is offered.
func TestTheFootersWriteKeysFollowTheHostAndReadOnly(t *testing.T) {
	opts, _ := demoOn(t, githubLike)
	s := newSession(t, opts, 160, 24)
	s.press("2", "j", "enter", "enter")
	if row := ansi.ReplaceAllString(s.m.statusRow(160), ""); !strings.Contains(row, "x close") || strings.Contains(row, "decline") {
		t.Fatalf("on GitHub the pull request's row is %q, want x close", row)
	}
	bb := newSession(t, demoOptions(t), 160, 24)
	bb.press("2", "j", "enter", "enter")
	if row := ansi.ReplaceAllString(bb.m.statusRow(160), ""); !strings.Contains(row, "x decline") {
		t.Fatalf("on Bitbucket the pull request's row is %q, want x decline", row)
	}
	ro := demoOptions(t)
	ro.ReadOnly = true
	rs := newSession(t, ro, 160, 24)
	rs.press("2", "j", "enter", "enter")
	if row := ansi.ReplaceAllString(rs.m.statusRow(160), ""); strings.Contains(row, "approve") || strings.Contains(row, "merge") {
		t.Fatalf("under --read-only the row offers a write: %q", row)
	}
}

// A modal has its own footer: the keys that apply in its state, never the
// list's.
func TestAModalHasItsOwnFooter(t *testing.T) {
	for _, c := range []struct {
		name string
		keys []string
		want string
	}{
		{"a y confirmation", []string{"2", "j", "enter", "v"}, "y send · Esc cancel · r request"},
		{"a typed confirmation", []string{"2", "j", "enter", "m"}, "Enter send · Esc cancel · r request"},
		{"the request shown", []string{"2", "j", "enter", "v", "r"}, "y send · Esc cancel · r hide request"},
	} {
		t.Run(c.name, func(t *testing.T) {
			writer, _ := writerOpts(t, nil)
			opts := demoOptions(t)
			opts.NewWriter = writer.NewWriter
			s := newSession(t, opts, 100, 24)
			s.press(c.keys...)
			row := ansi.ReplaceAllString(s.m.statusRow(100), "")
			if !strings.HasSuffix(strings.TrimRight(row, " "), c.want) {
				t.Fatalf("the modal's row is %q, want it to end %q", row, c.want)
			}
			for _, not := range []string{"q quit", "j/k", "? help"} {
				if strings.Contains(row, not) {
					t.Errorf("the modal's row offers the list's %q: %q", not, row)
				}
			}
		})
	}
	// A failed write with text: e, y and ! apply, and any other key closes.
	m, _ := commentOnFailingPR(t, err409, t.TempDir(), typed("words"))
	m = drive(t, m, rune1('c'))
	m = drive(t, m, rune1('y'))
	row := ansi.ReplaceAllString(m.statusRow(160), "")
	if !strings.Contains(row, "e reopen in editor · y copy · ! error · any other key close") {
		t.Fatalf("the failed modal's row is %q", row)
	}
}

// While an error is up, `! error` is the last key to go but `? help`: at a
// width with room for two keys, those are the two.
func TestBangErrorRanksJustAfterHelp(t *testing.T) {
	hints := []keyHint{
		{"!", "error", keepError}, {"q", "quit", keepQuit}, {"Enter", "open", keepOpen},
		{"v", "approve", keepWrite}, {"?", "help", keepAlways},
	}
	row := fitStatusRow(40, "  ", []string{"antler"}, 6, "1 row", hints, "  ")
	if got := keysPart(row); got != "! error  ? help" {
		t.Fatalf("at 40 columns the keys are %q (row %q), want ! error and ? help", got, row)
	}
	// And ? help outlasts it.
	row = fitStatusRow(24, "  ", []string{"antler"}, 6, "1 row", hints, "  ")
	if got := keysPart(row); got != "? help" {
		t.Fatalf("at 24 columns the keys are %q (row %q), want ? help alone", got, row)
	}
}

// A prompt takes every key, so its footer is its own: Enter and Esc.
func TestAPromptHasItsOwnFooter(t *testing.T) {
	s := newSession(t, demoOptions(t), 100, 24)
	s.press("2", "j", "enter", "/")
	row := ansi.ReplaceAllString(s.m.statusRow(100), "")
	if !strings.HasSuffix(strings.TrimRight(row, " "), "Enter ok  Esc cancel") || strings.Contains(row, "q quit") {
		t.Fatalf("a prompt's row is %q", row)
	}
}

// The status is what a person acts on: a row too short for everything cuts
// it with "…" before it loses ? help, and keeps it whole while the keys and
// the breadcrumb can give way.
func TestTheStatusOutlastsTheKeysAndTheBreadcrumb(t *testing.T) {
	hints := []keyHint{{"q", "quit", keepQuit}, {"?", "help", keepAlways}}
	status := "copied: antler pr approve 823 --repo PROJ/repo-one"
	segs := []string{"antler", "Bitbucket", "PROJ/repo-one  (all-open)"}
	row := fitStatusRow(70, "  ", segs, crumbFloor(segs), status, hints, "  ")
	if !strings.Contains(row, status) || !strings.HasSuffix(row, "? help") {
		t.Fatalf("row = %q, want the whole status and ? help", row)
	}
	row = fitStatusRow(40, "  ", []string{"antler"}, 6, status, hints, "  ")
	if !strings.Contains(row, "…") || !strings.HasSuffix(row, "? help") {
		t.Fatalf("row = %q, want the status cut with … and ? help kept", row)
	}
}

// Under a modal the crumb gives way to the modal's keys entirely, and with
// next to no room it is left off rather than drawn as a stub ("PR…").
func TestACrumbWithNoRoomToSayAnythingIsLeftOff(t *testing.T) {
	hints := []keyHint{{"y", "send", keepAlways}, {"Esc", "cancel", keepAlways}}
	segs := []string{"antler", "Bitbucket", "PROJ/repo-one  (all-open)"}
	for width := 30; width <= 60; width++ {
		row := fitStatusRow(width, "  ", segs, 0, "2 rows, just now", hints, " · ")
		// crumb, status, keys -- or, with the crumb left off, two parts.
		if parts := strings.Split(strings.TrimPrefix(row, "  "), "   "); len(parts) == 3 && render.Width(parts[0]) < crumbLeast {
			t.Fatalf("at %d columns the crumb is a stub %q: %q", width, parts[0], row)
		}
	}
}
