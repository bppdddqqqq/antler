package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

// G-P4: the pull request's own overview says what a reviewer opens it to
// learn -- whether CI passed and whether it can merge -- from the reads
// `antler pr checks` and `antler pr`'s merge check make; its description
// reads as Markdown, as an issue's does; and `t` is listed for what it does.

// checksSeam is Options.PRChecks: canned checks or a failure, counted.
type checksSeam struct {
	checks []forge.Check
	err    error
	calls  int
}

func (c *checksSeam) read(_ context.Context, _ forge.RepoRef, pr *forge.PullRequest) ([]forge.Check, error) {
	c.calls++
	if pr == nil {
		return nil, errors.New("no pull request handed over")
	}
	return c.checks, c.err
}

// prViewOptions is demoOptions with a merge check that finds a conflict, two
// checks, and a description in Markdown.
func prViewOptions(t *testing.T) (Options, *checksSeam, *fakeCode) {
	t.Helper()
	opts := demoOptions(t)
	code := opts.Code.(*fakeCode)
	code.prs[0].Description = "## Why\n* the thing broke\n+ twice\n\nSee the ticket."
	pr := code.prs[0]
	code.pr = &pr
	code.merge = &forge.MergeCheck{Conflicted: true, Vetoes: []forge.Veto{}}
	seam := &checksSeam{checks: []forge.Check{
		{Key: "build", Name: "build", State: forge.CheckSuccess},
		{Key: "lint", Name: "lint", State: forge.CheckFailure, Description: "2 problems"},
	}}
	opts.PRChecks = seam.read
	return opts, seam, code
}

func TestThePullRequestOverviewSaysItsChecksAndWhetherItCanMerge(t *testing.T) {
	opts, seam, code := prViewOptions(t)
	s := newSession(t, opts, 100, 30)
	s.press("2", "j", "enter")
	// Resting on a list row asks for neither: a list's rows are the
	// overviews its answer seeded, and a request per row passed over is the
	// spend that seeding removed.
	if seam.calls != 0 || code.prCalls != 0 || code.mergeCalls != 0 {
		t.Fatalf("the list asked for checks %d times, the pull request %d times and its merge check %d times",
			seam.calls, code.prCalls, code.mergeCalls)
	}
	s.press("enter")
	sc := s.screen()
	s.assertFrame(t)
	for _, want := range []string{"Checks   1 passed, 1 failed", "Merge    conflicted", "Checks (2)", "failure  lint  2 problems"} {
		if !sc.contains(want) {
			t.Errorf("the overview lacks %q:\n%s", want, sc)
		}
	}
	if seam.calls != 1 || code.mergeCalls != 1 || code.prCalls != 0 {
		t.Errorf("opening the pull request read its checks %d times, its merge check %d times and itself %d times, "+
			"want once, once and never (the listing seeded it)", seam.calls, code.mergeCalls, code.prCalls)
	}
	sc.assertMatchesGolden(t, "pr-checks")

	// The description is Markdown, drawn as an issue's is: a heading without
	// its hashes, bullets as bullets.
	for _, want := range []string{"│Why ", "- the thing broke", "- twice", "See the ticket."} {
		if !sc.contains(want) {
			t.Errorf("the description lacks %q:\n%s", want, sc)
		}
	}
	if sc.contains("## Why") || sc.contains("+ twice") {
		t.Errorf("the description is drawn as raw Markdown:\n%s", sc)
	}
}

// A read that fails costs its own line and nothing else: the overview is
// still drawn, nothing is raised over it, and the merge line still answers.
func TestAFailedChecksReadIsALineNotABlockedView(t *testing.T) {
	opts, seam, _ := prViewOptions(t)
	seam.err = errors.New("the commit has more than 100 reported checks; antler reads no further rather than summarise part of them")
	s := newSession(t, opts, 120, 30)
	s.press("2", "j", "enter", "enter")
	sc := s.screen()
	if !sc.contains("Checks   could not be read (below)") || !sc.contains("the commit has more than 100") {
		t.Errorf("the failure is not a line of the overview, with its reason:\n%s", sc)
	}
	for _, want := range []string{"Merge    conflicted", "Fix the thing", "Pat Sample"} {
		if !sc.contains(want) {
			t.Errorf("a failed checks read cost the overview %q:\n%s", want, sc)
		}
	}
	if s.m.err != nil {
		t.Errorf("a failed checks read raised the banner: %v", s.m.err)
	}
}

// A host that reports no checks is an answer, said as one; a pull request
// that is not open has no merge question, and no merge line.
func TestNoChecksAndAClosedPullRequestSayWhatTheyAre(t *testing.T) {
	opts, seam, code := prViewOptions(t)
	seam.checks = []forge.Check{}
	code.merge = nil
	s := newSession(t, opts, 100, 30)
	s.press("2", "j", "enter", "enter")
	sc := s.screen()
	if !sc.contains("Checks   none reported") {
		t.Errorf("no checks is not said:\n%s", sc)
	}
	if sc.contains("Merge ") {
		t.Errorf("a pull request with no merge question has a merge line:\n%s", sc)
	}
}

// `t` hands over a command that reads -- `antler issue transition KEY` with
// no target lists the moves and writes nothing -- so it is listed with the
// reads, and --read-only does not refuse it.
func TestTListsTransitionsAndIsListedWithTheReads(t *testing.T) {
	help := helpText()
	writes := help[strings.Index(help, "Writing (issues):"):]
	if strings.Contains(writes, "\n  t ") {
		t.Errorf("t is listed among the writes:\n%s", writes)
	}
	screen := help[strings.Index(help, "This screen:"):strings.Index(help, "Writing (pull requests):")]
	if !strings.Contains(screen, "\n  t ") {
		t.Errorf("t is not listed with this screen's reads:\n%s", screen)
	}
	for _, readOnly := range []bool{false, true} {
		opts := demoOptions(t)
		opts.ReadOnly = readOnly
		s := newSession(t, opts, 120, 24)
		s.press("1", "enter", "t")
		if want := "list them with:  antler issue transition PROJ-100      [y to copy]"; s.m.status != want {
			t.Fatalf("read-only %v: t says %q, want %q", readOnly, s.m.status, want)
		}
	}
}

// A row too long for the pane continues under its own column (P4-D's F): at
// 60 columns "Branch   walk/oak-parser →" sent "main" to column zero with
// the padding that lines the values up collapsed, and a check's description
// wrapped under its state, so the states were no longer a column.
func TestAWrappedOverviewRowKeepsItsColumns(t *testing.T) {
	opts, seam, code := prViewOptions(t)
	code.prs[0].Source.Display, code.prs[0].Target.Display = "walk/oak-parser", "main"
	pr := code.prs[0]
	code.pr = &pr
	seam.checks = []forge.Check{
		{Key: "build", Name: "ci/synthetic", State: forge.CheckSuccess, Description: "Synthetic oak build passed"},
		{Key: "lint", Name: "lint", State: forge.CheckFailure, Description: "2 problems"},
	}
	s := newSession(t, opts, 60, 30)
	s.press("2", "j", "enter", "enter")
	sc := s.screen()
	s.assertFrame(t)
	branch := rowIndex(sc, "Branch   walk/oak-parser →")
	if branch < 0 || !strings.Contains(sc.row(branch+1), "         main") {
		t.Errorf("the branch does not continue under its value:\n%s", sc)
	}
	check := rowIndex(sc, "success  ci/synthetic")
	if check < 0 || strings.Index(sc.row(check+1), "Synthetic oak") != strings.Index(sc.row(check), "ci/synthetic") {
		t.Errorf("the check does not continue under its name:\n%s", sc)
	}
	sc.assertMatchesGolden(t, "pr-overview-wrapped-60")
}
