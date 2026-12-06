package tui

import (
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

// `antler tui --issue` and `--pr` open a screen at start, and the promise is that
// it is the SAME screen walking there would reach, on the same stack: Esc goes
// back to the landing screen rather than out of the program, and nothing about
// the screen tells the two routes apart. A strict full view with no way back
// was the alternative, and was declined for this.

func TestOpenIssueLandsOnTheIssueWithTheDashboardUnderIt(t *testing.T) {
	s := newSession(t, dashOptions(t, mineSection, assignedSection), 80, 24)
	walked := s.m.current()
	if walked == nil || walked.Name != "dashboard" {
		t.Fatalf("control: with nothing to open, the landing screen is the dashboard; got %+v", walked)
	}

	opts := dashOptions(t, mineSection, assignedSection)
	opts.Open = Open{Issue: "PROJ-100"}
	s = newSession(t, opts, 80, 24)
	top := s.m.current()
	if top == nil || top.Name != "issue" || top.Title != "PROJ-100" {
		t.Fatalf("--issue did not open the issue screen; on show: %+v", top)
	}
	if len(s.m.stack) != 2 || s.m.stack[0].Name != "dashboard" {
		t.Fatalf("the issue must sit on the dashboard, as though walked to; stack: %v", stackNames(s.m.stack))
	}
	sc := s.screen()
	sc.assertWellFormed(t, 80, 24)
	if !strings.Contains(strings.Join(sc, "\n"), "What happened") {
		t.Fatalf("the issue's detail never arrived in the pane:\n%s", strings.Join(sc, "\n"))
	}

	s.press("esc")
	if top := s.m.current(); top == nil || top.Name != "dashboard" {
		t.Fatalf("Esc from an opened issue must land on the dashboard; on show: %+v", top)
	}
}

func TestOpenPRLandsOnThePullRequestInItsRepository(t *testing.T) {
	opts := dashOptions(t, mineSection)
	code := opts.Code.(*fakeCode)
	code.pr = &code.prs[0]
	repo := forge.ParseRepoRef("PROJ/repo-two")
	opts.Open = Open{PR: "823", Repo: repo}
	s := newSession(t, opts, 80, 24)

	top := s.m.current()
	if top == nil || top.Name != "pr" || top.Title != "PROJ/repo-two #823" {
		t.Fatalf("--pr did not open the pull request in the repository it named; on show: %+v", top)
	}
	sc := s.screen()
	sc.assertWellFormed(t, 80, 24)
	if !strings.Contains(strings.Join(sc, "\n"), "Fix the thing") {
		t.Fatalf("the pull request's overview never arrived in the pane:\n%s", strings.Join(sc, "\n"))
	}

	s.press("esc")
	if top := s.m.current(); top == nil || top.Name != "dashboard" {
		t.Fatalf("Esc from an opened pull request must land on the dashboard; on show: %+v", top)
	}
}

// With no sections the landing screen is the menu, and an opened screen sits
// on that instead -- the same place Esc would take a walk that started there.
func TestOpenIssueWithNoDashboardSitsOnTheMenu(t *testing.T) {
	opts := demoOptions(t)
	opts.Open = Open{Issue: "PROJ-100"}
	s := newSession(t, opts, 80, 24)
	if len(s.m.stack) != 2 || s.m.stack[0].Name != "root" || s.m.stack[1].Name != "issue" {
		t.Fatalf("stack: %v, want [root issue]", stackNames(s.m.stack))
	}
	s.press("esc")
	if top := s.m.current(); top == nil || top.Name != "root" {
		t.Fatalf("Esc must land on the menu; on show: %+v", top)
	}
}
