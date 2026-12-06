package tui

import (
	"bytes"
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bppdddqqqq/antler/internal/ci"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
)

// The CI tab. What a build's cells and its text SAY is internal/cli's, graded
// there against `antler ci builds` and `antler ci build`; what this package
// owes is drawing them, asking for a build's text no more often than the
// rules below allow, and offering no write at all.

var ciSection = config.Section{Title: "CI", Role: config.RoleCI}

var (
	ciRunning = ci.Build{Job: ci.JobPath{"app", "main"}, Number: 42, Running: true,
		Started: time.Date(2026, 11, 12, 10, 4, 0, 0, time.UTC)}
	ciFailed = ci.Build{Job: ci.JobPath{"app", "main"}, Number: 41, Result: "failure",
		Started: time.Date(2026, 11, 12, 9, 30, 0, 0, time.UTC)}
)

// ciList is two builds, newest first: one running, one failed -- the cells
// worded as internal/cli words them.
func ciList() []CIBuild {
	return []CIBuild{
		{Build: ciRunning, Status: "running", Commit: "abc1234", Job: "app/main"},
		{Build: ciFailed, Status: "failure", Commit: "def5678", Job: "app/main"},
	}
}

// ciSeams counts calls to both seams. builds is read on every call, so a test
// can change what the next list says.
type ciSeams struct {
	builds    []CIBuild
	listCalls int
	gotLimit  int
	got       []string // "<job>#<number>" per CIBuild call
}

func (c *ciSeams) wire(opts *Options) {
	opts.CIBuilds = func(_ context.Context, limit int) ([]CIBuild, error) {
		c.listCalls++
		c.gotLimit = limit
		return c.builds, nil
	}
	opts.CIBuild = func(_ context.Context, job ci.JobPath, number int) (CIBuildView, error) {
		c.got = append(c.got, strings.Join(job, "/")+"#"+strconv.Itoa(number))
		running := false
		for _, b := range c.builds {
			if b.Build.Number == number {
				running = b.Build.Running
			}
		}
		return CIBuildView{Running: running, Text: "app/main #" + strconv.Itoa(number) + "  " +
			map[bool]string{true: "running", false: "failure"}[running] + "\n  commit=abc1234\n  console line one"}, nil
	}
}

func ciOptions(t *testing.T) (Options, *ciSeams) {
	t.Helper()
	opts := dashOptions(t, ciSection)
	seams := &ciSeams{builds: ciList()}
	seams.wire(&opts)
	return opts, seams
}

// ciClockSession is newSession with the cache's clock held by the test.
func ciClockSession(t *testing.T, opts Options, width, height int) (*session, *time.Time) {
	t.Helper()
	t.Setenv("NO_COLOR", "1")
	if opts.selectDebounce == 0 {
		opts.selectDebounce = time.Nanosecond
	}
	opts.ciRedrawEvery = time.Nanosecond
	now := freshT0
	m := newModel(opts)
	m.cache.clock = func() time.Time { return now }
	s := &session{t: t, m: m, width: width, height: height}
	s.run(s.m.initCmd)
	s.send(tea.WindowSizeMsg{Width: width, Height: height})
	return s, &now
}

func rowWith(sc screenshot, text string) string {
	for _, r := range sc {
		if strings.Contains(r, text) {
			return r
		}
	}
	return ""
}

func TestTheCITabListsBuildsNewestFirstWithTheirCells(t *testing.T) {
	opts, seams := ciOptions(t)
	s := newSession(t, opts, 120, 24)
	if seams.listCalls != 1 || seams.gotLimit != 0 {
		t.Errorf("CIBuilds called %d times with limit %d, want once with 0 (internal/cli's default)", seams.listCalls, seams.gotLimit)
	}
	if got := s.m.list.Rows; len(got) != 2 {
		t.Fatalf("the list has %d rows, want 2", len(got))
	}
	first, second := s.m.list.Rows[0], s.m.list.Rows[1]
	if first.Cells[0] != "#42" || second.Cells[0] != "#41" {
		t.Errorf("rows are %v then %v, want #42 then #41 (newest first, as handed in)", first.Cells, second.Cells)
	}
	if second.Cells[1] != "failure" || second.Style != "error" {
		t.Errorf("the failed row is %v styled %q, want its status after its id and style error", second.Cells, second.Style)
	}
	// The start as every pane says a moment (when): the session's clock is
	// the wall clock, a fixture's 2026-11-12 well over a week before it.
	if second.Cells[2] != "2026-11-12" {
		t.Errorf("the failed row's when reads %q, want its date", second.Cells[2])
	}
	if first.Style != "warn" {
		t.Errorf("the running row is styled %q, want warn", first.Style)
	}
	row := rowWith(s.screen(), "#41")
	if !strings.Contains(row, "failure") {
		t.Errorf("the frame's #41 row %q does not say failure", row)
	}
	if tabs := s.screen().row(0); !strings.Contains(tabs, "CI (2)") {
		t.Errorf("the tab row %q does not read CI (2)", tabs)
	}
}

func TestACIRowShowsItsBuildInTheDetailPane(t *testing.T) {
	opts, seams := ciOptions(t)
	s := newSession(t, opts, 120, 24)
	s.press("j")
	if len(seams.got) != 2 || seams.got[1] != "app/main#41" {
		t.Fatalf("CIBuild calls %v, want the first row's then app/main#41", seams.got)
	}
	if !s.screen().contains("console line one") {
		t.Errorf("the detail pane does not show the build's text:\n%s", s.screen())
	}
	if !s.screen().contains("app/main #41") {
		t.Errorf("the detail pane is not titled after the build:\n%s", s.screen())
	}
	if keys := s.m.textKeys; len(keys) != 1 || keys[0] != ciBuildKey("", ciFailed) {
		t.Errorf("the detail's keys are %v, want the build's own", keys)
	}
}

func TestARunningRowSaysHowOldItIsWhenTheTimerIsOff(t *testing.T) {
	opts, _ := ciOptions(t)
	s, now := ciClockSession(t, opts, 120, 24)
	*now = now.Add(4 * time.Minute)
	s.run(s.m.reload())
	if got := s.m.list.Rows[0].Cells[1]; got != "running · 4m ago" {
		t.Errorf("with the timer off the running row's status reads %q, want %q", got, "running · 4m ago")
	}
	if got := s.m.list.Rows[1].Cells[1]; got != "failure" {
		t.Errorf("a finished row's status reads %q, want it unchanged", got)
	}
	// With the timer on, the row is refetched on it, so its age says nothing.
	// The screen is built directly: a session would sleep through the tick.
	on := opts
	on.RefetchEvery = 10 * time.Minute
	c := newCache(func() time.Time { return *now })
	c.put(sectionKey(ciSection), ciList())
	*now = now.Add(4 * time.Minute)
	scr := dashboardScreen(c, on, 0)
	if got := scr.rowsFn()[0].Cells[1]; got != "running" {
		t.Errorf("with the timer on the running row's status reads %q, want running", got)
	}
}

func TestATickRefetchesARunningBuildAndNotAFinishedOne(t *testing.T) {
	opts, seams := ciOptions(t)
	s, _ := refetchSession(t, opts, nil)
	s.press("j")
	if len(seams.got) != 2 {
		t.Fatalf("selecting both rows made %d CIBuild calls, want 2", len(seams.got))
	}
	s.send(refetchTickMsg{})
	if _, _, ok := s.m.cache.get(ciBuildKey("", ciRunning)); ok {
		t.Error("the tick left the running build's detail cached")
	}
	if _, _, ok := s.m.cache.get(ciBuildKey("", ciFailed)); !ok {
		t.Error("the tick dropped a finished build's detail")
	}
	if len(seams.got) != 2 {
		t.Errorf("the tick made a CIBuild call for a row not on show: %v", seams.got)
	}
	s.press("k")
	if len(seams.got) != 3 || seams.got[2] != "app/main#42" {
		t.Errorf("reselecting the running row made calls %v, want a third, for #42", seams.got)
	}
	s.press("j")
	if len(seams.got) != 3 {
		t.Errorf("reselecting the finished row asked again: %v", seams.got)
	}
}

// With the timer on, a tick re-asks the running build on show by itself: the
// detail follows the timer without anyone pressing a key.
func TestATickRefetchesTheRunningBuildOnShowWithoutAKeypress(t *testing.T) {
	opts, seams := ciOptions(t)
	s, _ := refetchSession(t, opts, nil)
	if len(seams.got) != 1 || seams.got[0] != "app/main#42" {
		t.Fatalf("landing on the tab made CIBuild calls %v, want one, for #42", seams.got)
	}
	s.send(refetchTickMsg{})
	if len(seams.got) != 2 || seams.got[1] != "app/main#42" {
		t.Errorf("a tick with the running build selected made CIBuild calls %v, want a second, for #42", seams.got)
	}
}

// With the timer off, a running row's age keeps moving while it is on show:
// a redraw tick rebuilds the rows from the cache and asks nothing.
func TestARedrawTickMovesARunningRowsAgeAndAsksNothing(t *testing.T) {
	opts, seams := ciOptions(t)
	s, now := ciClockSession(t, opts, 120, 24)
	if s.ciRedraws != 1 {
		t.Fatalf("a running row on show armed %d redraw ticks, want 1", s.ciRedraws)
	}
	s.press("j", "k")
	if s.ciRedraws != 1 {
		t.Errorf("moving the cursor armed %d redraw ticks in all, want still 1: one chain at a time", s.ciRedraws)
	}
	lists, builds := seams.listCalls, len(seams.got)
	*now = now.Add(5 * time.Minute)
	s.send(ciRedrawMsg{})
	if got := s.m.list.Rows[0].Cells[1]; got != "running · 5m ago" {
		t.Errorf("after a redraw the running row reads %q, want %q", got, "running · 5m ago")
	}
	if seams.listCalls != lists || len(seams.got) != builds {
		t.Errorf("a redraw asked the seams: %d list calls (was %d), %d build calls (was %d)",
			seams.listCalls, lists, len(seams.got), builds)
	}
	if s.ciRedraws != 2 {
		t.Errorf("the redraw did not arm its successor: %d armed in all, want 2", s.ciRedraws)
	}
}

func TestNoRedrawTickWithoutARunningRowOnShow(t *testing.T) {
	// No running build: nothing to age.
	opts, seams := ciOptions(t)
	seams.builds = seams.builds[1:]
	s := newSession(t, opts, 120, 24)
	if s.ciRedraws != 0 {
		t.Errorf("a CI tab with no running build armed %d redraw ticks", s.ciRedraws)
	}
	// A running build behind another tab: not on show.
	opts, _ = ciOptions(t)
	opts.Sections = []config.Section{mineSection, ciSection}
	s = newSession(t, opts, 120, 24)
	s.press("l", "h")
	if s.ciRedraws != 1 {
		t.Fatalf("visiting the CI tab armed %d redraw ticks, want 1", s.ciRedraws)
	}
	s.send(ciRedrawMsg{})
	if s.ciRedraws != 1 || s.m.ciRedrawArmed {
		t.Errorf("a redraw with the CI tab not on show re-armed (%d armed, armed=%v)", s.ciRedraws, s.m.ciRedrawArmed)
	}
	// The timer on: the refetch keeps the row current instead.
	opts, _ = ciOptions(t)
	rs, _ := refetchSession(t, opts, nil)
	if rs.ciRedraws != 0 {
		t.Errorf("with the timer on %d redraw ticks were armed", rs.ciRedraws)
	}
}

// A tab never shown is not touched by a tick: nothing was fetched for it.
func TestATickLeavesAnUnshownCITabsBuildsAlone(t *testing.T) {
	opts, seams := ciOptions(t)
	opts.Sections = []config.Section{mineSection, ciSection}
	s, _ := refetchSession(t, opts, nil)
	k := ciBuildKey("", ciRunning)
	// Planted as though it had been read: only the shown-tab rule stands
	// between the tick and these.
	s.m.cache.put(sectionKey(ciSection), ciList())
	s.m.cache.put(k, CIBuildView{Running: true})
	s.send(refetchTickMsg{})
	if _, _, ok := s.m.cache.get(k); !ok {
		t.Error("a tick dropped a running build's detail on a tab never shown")
	}
	if seams.listCalls != 0 {
		t.Errorf("an unshown CI tab was listed %d times", seams.listCalls)
	}
}

func TestABuildThatFinishedSinceDropsItsRunningDetail(t *testing.T) {
	m := freshModel()
	k42, k41 := ciBuildKey("", ciRunning), ciBuildKey("", ciFailed)
	m.cache.put(k42, CIBuildView{Running: true})
	m.cache.put(k41, CIBuildView{Running: false})
	finished := ciRunning
	finished.Running, finished.Result = false, "success"
	m.putLoaded(loadedMsg{key: sectionKey(ciSection), value: []CIBuild{
		{Build: finished, Status: "success"},
		{Build: ciFailed, Status: "failure"},
	}})
	if _, _, ok := m.cache.get(k42); ok {
		t.Error("a build the list says finished still has its running detail cached")
	}
	if _, _, ok := m.cache.get(k41); !ok {
		t.Error("a finished build whose detail agrees with its row was dropped")
	}
	// Another organisation's #42 is its own build.
	m.cache.put(ciBuildKey("other", ciRunning), CIBuildView{Running: true})
	m.putLoaded(loadedMsg{key: sectionKey(ciSection), value: []CIBuild{{Build: finished}}})
	if _, _, ok := m.cache.get(ciBuildKey("other", ciRunning)); !ok {
		t.Error("the acting organisation's list dropped another organisation's build")
	}
}

func TestTheCITabRefusesEveryWriteKey(t *testing.T) {
	opts, _ := ciOptions(t)
	opts.ReadOnly = false
	writers := 0
	opts.NewWriter = func(bool) (forge.CodeWriter, *bytes.Buffer, error) { writers++; return nil, nil, nil }
	opts.NewIssueWriter = func(bool) (IssueWriter, *bytes.Buffer, error) { writers++; return nil, nil, nil }
	s := newSession(t, opts, 120, 24)
	scr := s.m.current()
	if scr.onAction != nil || scr.onEnter == nil || scr.onSelect == nil {
		t.Fatalf("the CI tab has onAction=%v onEnter=%v onSelect=%v, want nil, set, set",
			scr.onAction != nil, scr.onEnter != nil, scr.onSelect != nil)
	}
	for _, k := range []string{"a", "c", "m"} {
		s.press(k)
		if s.m.modal != nil {
			t.Errorf("%s on a CI row opened a modal", k)
		}
		if writers != 0 {
			t.Errorf("%s on a CI row reached a writer seam", k)
		}
		if names := stackNames(s.m.stack); len(names) != 1 {
			t.Errorf("%s on a CI row moved the stack to %v", k, names)
		}
	}
	// Enter opens the build's own screen, as it does from the Overview's CI
	// widget, and that screen offers no write either.
	s.press("enter")
	if cur := s.m.current(); cur.Name != "build" || cur.onAction != nil || cur.load != nil || cur.Key.joined != "" {
		t.Errorf("enter on a CI row opened %q (onAction=%v load=%v key=%q), want a build screen with no write and no load",
			cur.Name, cur.onAction != nil, cur.load != nil, cur.Key.joined)
	}
	s.press("a")
	if s.m.modal != nil || writers != 0 {
		t.Error("a on a build's screen reached a write")
	}
}

func TestACITabWithNoSeamSaysSoOnItsOwnTab(t *testing.T) {
	opts := dashOptions(t, ciSection)
	s := newSession(t, opts, 120, 24)
	if tabs := s.screen().row(0); !strings.Contains(tabs, "CI (!)") {
		t.Errorf("the tab row %q does not read CI (!)", tabs)
	}
	if !s.screen().contains(errNoCI.Error()) {
		t.Errorf("the list does not say why:\n%s", s.screen())
	}
}

func TestCITabFrames(t *testing.T) {
	for _, tc := range []struct {
		golden        string
		width, height int
	}{
		{"ci", 100, 30},
		{"ci-narrow", 60, 16},
	} {
		t.Run(tc.golden, func(t *testing.T) {
			opts, _ := ciOptions(t)
			s := newSession(t, opts, tc.width, tc.height)
			s.assertFrame(t)
			s.screen().assertMatchesGolden(t, tc.golden)
		})
	}
}

// The modal swallows what it does not handle. A redraw tick swallowed with
// the rest would leave the chain marked armed with nothing out, and since
// armCIRedraw arms only when nothing is, the age would stop moving for the
// rest of the session.
func TestARedrawTickSwallowedByAModalLetsTheNextReloadArmAnother(t *testing.T) {
	opts, _ := ciOptions(t)
	s, _ := ciClockSession(t, opts, 120, 24)
	if s.ciRedraws != 1 {
		t.Fatalf("a running row on show armed %d redraw ticks, want 1", s.ciRedraws)
	}
	s.m.modal = &modal{}
	s.send(ciRedrawMsg{})
	s.m.modal = nil
	s.press("r")
	if s.ciRedraws != 2 {
		t.Errorf("after a redraw tick behind a modal, a reload armed %d ticks in all, want 2: the chain ended", s.ciRedraws)
	}
}

// The status row offers only keys that do something. Enter opens a CI row's
// build on a screen of its own, so the CI tab offers it as every tab does.
func TestTheCITabsStatusRowOffersEnter(t *testing.T) {
	opts, _ := ciOptions(t)
	opts.Sections = []config.Section{ciSection, mineSection}
	s := newSession(t, opts, 120, 24)
	if row := s.m.statusRow(120); !strings.Contains(row, "Enter open") {
		t.Errorf("the CI tab's status row does not offer Enter: %q", row)
	}
	s.press("l")
	if row := s.m.statusRow(120); !strings.Contains(row, "Enter open") {
		t.Errorf("the next tab's status row lost Enter: %q", row)
	}
}
