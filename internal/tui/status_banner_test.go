package tui

import (
	"errors"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/transport"
)

func statusRow(sc screenshot) string { return strings.TrimSpace(sc[len(sc)-1]) }

// #234: a menu loads nothing, so its status used to be whatever the screen
// before it had left there -- here the two-row PR list's count.
func TestAMenuSaysItsOwnStatusNotThePreviousScreens(t *testing.T) {
	s := newSession(t, demoOptions(t), 80, 24)
	s.press("2", "j", "enter")
	if got := statusRow(s.screen()); !strings.Contains(got, "   2 rows") {
		t.Fatalf("the PR list's own status is %q; the walk is not where this test thinks", got)
	}
	s.press("0")
	sc := s.screen()
	s.assertFrame(t)
	if got := statusRow(sc); !strings.Contains(got, "   3 rows ") {
		t.Fatalf("the system menu says %q, want its own 3 rows", got)
	}
}

func TestOneRowIsOneRow(t *testing.T) {
	m := newModel(demoOptions(t))
	m.list.Rows = []listRow{{Cells: []string{"x"}}}
	if got := m.describe(); got != "1 row" {
		t.Fatalf("describe = %q", got)
	}
}

func detailFailingOptions(t *testing.T, fail func(key string) error) Options {
	t.Helper()
	opts := demoOptions(t)
	opts.Issues.(*fakeIssues).detailErr = fail
	return opts
}

// #235: each row's detail fails. Walking down puts each failure up in turn;
// walking back must not leave the LAST one naming a row the cursor has left.
func TestTheBannerFollowsTheCursorRatherThanOutlivingIt(t *testing.T) {
	s := newSession(t, detailFailingOptions(t, func(key string) error {
		return errors.New("cannot read " + key)
	}), 100, 24)
	s.press("1", "enter")
	if !s.screen().contains("cannot read PROJ-100") {
		t.Fatalf("the first row's failure is not on the banner:\n%s", s.screen())
	}
	s.press("j")
	if sc := s.screen(); !sc.contains("cannot read PROJ-101") || sc.contains("cannot read PROJ-100") {
		t.Fatalf("after j the banner should name PROJ-101 alone:\n%s", sc)
	}
	s.press("k")
	sc := s.screen()
	s.assertFrame(t)
	if sc.contains("cannot read PROJ-101") {
		t.Fatalf("back on PROJ-100, the banner still names PROJ-101:\n%s", sc)
	}
}

// #235: a failed list followed the person to an unrelated screen.
func TestAListsFailureStaysOnThatList(t *testing.T) {
	opts := demoOptions(t)
	opts.Issues.(*fakeIssues).err = errors.New("search refused")
	s := newSession(t, opts, 100, 24)
	s.press("1", "enter")
	if !s.screen().contains("search refused") {
		t.Fatalf("the list's failure is not shown:\n%s", s.screen())
	}
	s.press("esc", "esc", "3")
	if sc := s.screen(); sc.contains("search refused") {
		t.Fatalf("the issue list's failure followed to the Confluence menu:\n%s", sc)
	}
}

// A host that does not answer is about every read, so that banner stays up
// wherever the cursor goes -- until something answers.
func TestAnUnreachableHostStaysOnTheBanner(t *testing.T) {
	s := newSession(t, detailFailingOptions(t, func(key string) error {
		return transport.ErrUnreachable
	}), 100, 24)
	s.press("1", "enter")
	if !s.screen().contains(transport.ErrUnreachable.Error()) {
		t.Fatalf("not shown:\n%s", s.screen())
	}
	s.press("esc", "3")
	if !s.screen().contains(transport.ErrUnreachable.Error()) {
		t.Fatalf("a host-wide failure was dropped on a screen change:\n%s", s.screen())
	}
}
