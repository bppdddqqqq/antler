package tui

import (
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/config"
)

// A role that is filled and cannot be opened -- code on a source no adapter
// serves, a credential that is missing -- no longer stops the program (P3-B
// parked it): the rest opens, and that role's menu says, in one line, why it
// cannot open, in the words the command line uses for that source.

const unopenedCode = `source "the-code" is kind "bitbucket" under contract "bitbucket-cloud", ` +
	`which cannot fill the code role in this build`

func unopenedOptions(t *testing.T) Options {
	t.Helper()
	opts := demoOptions(t)
	opts.Code = nil
	opts.Unopened = map[config.Role]string{config.RoleCode: unopenedCode}
	return opts
}

func TestARoleThatCannotOpenSaysWhyInItsOwnMenu(t *testing.T) {
	s := newSession(t, unopenedOptions(t), 100, 24)
	// The menu still offers the role, so a person can find out what is wrong
	// with it rather than wonder where it went.
	if !s.screen().contains("the code host - pull requests") {
		t.Fatalf("the root menu leaves the role out:\n%s", s.screen())
	}
	s.press("2")
	sc := s.screen()
	s.assertFrame(t)
	if !sc.contains(`cannot open: source "the-code" is kind`) || !sc.contains("code role in this build") {
		t.Fatalf("the code menu does not say why the role cannot open:\n%s", sc)
	}
	if !strings.Contains(strings.Join(s.m.text.Lines, " "), "antler context") {
		t.Errorf("the detail does not say where to look: %q", s.m.text.Lines)
	}
	sc.assertMatchesGolden(t, "unopened-code")
	// ! has the whole of it, as for any error row.
	s.press("!")
	if !strings.Contains(strings.Join(s.m.text.Lines, " "), "cannot fill the code role in this build") {
		t.Errorf("! does not open the reason: %q", s.m.text.Lines)
	}

	// And the rest opened: the issues menu works as ever.
	s = newSession(t, unopenedOptions(t), 100, 24)
	s.press("1", "enter")
	if !s.screen().contains("PROJ-100") {
		t.Fatalf("the issues role did not open beside it:\n%s", s.screen())
	}
}
