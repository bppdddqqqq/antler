package tui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// G-S9: a failed refresh keeps the last good data. It used to put the error
// where the rows had been, so a VPN blip during `r` or the refetch timer
// wiped a tab -- and the Overview's header said "refreshed just now" over
// widgets that all said "could not be read".

// errBlip is a refresh that failed after a read that did not.
var errBlip = errors.New("dial tcp: connect: network is unreachable -- is the VPN up?")

// clockAt is a session's cache clock, held where a test puts it.
func clockAt(s *session, start time.Time) *time.Time {
	now := start
	s.m.cache.clock = func() time.Time { return now }
	return &now
}

func TestAFailedRefreshOfAListKeepsItsRows(t *testing.T) {
	opts := demoOptions(t)
	code := opts.Code.(*fakeCode)
	s := newSession(t, opts, 80, 24)
	now := clockAt(s, ovNow)
	s.press("2", "j", "enter")
	// Seven minutes after the read that landed, a refresh fails; two minutes
	// after that, this is the frame.
	*now = now.Add(5 * time.Minute)
	code.err = errBlip
	s.press("r")
	*now = now.Add(2 * time.Minute)
	s.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	s.m.status = s.m.describe()

	sc := s.screen()
	s.assertFrame(t)
	for _, want := range []string{"#823", "#812", "Fix the thing"} {
		if !sc.contains(want) {
			t.Errorf("a failed refresh lost the row %q:\n%s", want, sc)
		}
	}
	if sc.contains("unreachable") {
		t.Errorf("the error is drawn where the rows were:\n%s", sc)
	}
	if want := "2 rows, 7m ago; refresh failed 2m ago — ! for why"; s.m.status != want {
		t.Errorf("status = %q, want %q: the age is the last success's", s.m.status, want)
	}
	if s.m.err != nil {
		t.Errorf("the banner rose over rows still on show: %v", s.m.err)
	}
	sc.assertMatchesGolden(t, "stale-list")

	// ! says why.
	s.press("!")
	if !strings.Contains(strings.Join(s.m.text.Lines, " "), "is the VPN up?") {
		t.Fatalf("! did not open the refresh's failure: %q", s.m.text.Lines)
	}
	s.press("esc")

	// A refresh that lands clears the mark.
	code.err = nil
	s.press("r")
	if strings.Contains(s.m.status, "refresh failed") {
		t.Fatalf("a refresh that landed still says %q", s.m.status)
	}
}

// A detail kept from before a failed refresh is not "expired" over and over:
// its stamp is its last success's, so the age rule would drop it on every
// reload -- the failure's own among them -- and ask again for ever.
func TestAKeptDetailIsNotAskedForAgainOnEveryReload(t *testing.T) {
	opts := demoOptions(t)
	code := opts.Code.(*fakeCode)
	s := newSession(t, opts, 80, 24)
	now := clockAt(s, ovNow)
	s.press("2", "j", "enter")
	*now = now.Add(defaultDetailExpiry + time.Minute)
	code.err = errBlip
	// Each row's detail expired, so each is asked for once as the cursor
	// passes it -- and its failure is not a reason to ask again.
	before := code.prCalls
	s.press("j", "k")
	if got := code.prCalls - before; got != 2 {
		t.Fatalf("two expired details were asked for %d times after their refreshes failed, want once each", got)
	}
	before = code.prCalls
	s.press("j", "k", "j", "k")
	if got := code.prCalls - before; got != 0 {
		t.Fatalf("details kept from failed refreshes were asked for %d more times", got)
	}
	if title := s.m.text.Title + " " + s.m.detailAgeSuffix(); !strings.Contains(title, "refresh failed just now") {
		t.Fatalf("the kept detail's title is %q", title)
	}
}

// M4: and yet asked for again in the end. A detail kept from a failed refresh
// stayed "refresh failed …" until `r`, while the list beside it refreshed.
// Its expiry is measured from the failure, not from the success it keeps, so
// it is asked again once per window -- never on every reload, which is the
// loop above.
func TestAKeptDetailIsAskedForAgainOncePerExpiryWindow(t *testing.T) {
	opts := demoOptions(t)
	code := opts.Code.(*fakeCode)
	s := newSession(t, opts, 80, 24)
	now := clockAt(s, ovNow)
	s.press("2", "j", "enter")
	*now = now.Add(defaultDetailExpiry + time.Minute)
	code.err = errBlip
	s.press("j", "k")
	// Inside the window after the failure: kept, and not asked again.
	*now = now.Add(defaultDetailExpiry - time.Second)
	before := code.prCalls
	s.press("j", "k")
	if got := code.prCalls - before; got != 0 {
		t.Fatalf("details kept from failed refreshes were asked for %d times inside the window", got)
	}
	// Past it: once each, and the failure that answers starts the next window.
	*now = now.Add(2 * time.Second)
	before = code.prCalls
	s.press("j", "k")
	if got := code.prCalls - before; got != 2 {
		t.Fatalf("two kept details were asked for %d times past the window, want once each", got)
	}
	before = code.prCalls
	s.press("j", "k", "j", "k")
	if got := code.prCalls - before; got != 0 {
		t.Fatalf("the retried details were asked for %d more times", got)
	}
	if title := s.m.text.Title + " " + s.m.detailAgeSuffix(); !strings.Contains(title, "refresh failed just now") {
		t.Fatalf("the kept detail's title is %q", title)
	}
	// One that lands is fresh again, the mark gone.
	*now = now.Add(defaultDetailExpiry + time.Second)
	code.err = nil
	s.press("j")
	if strings.Contains(s.m.detailAgeSuffix(), "refresh failed") {
		t.Fatalf("a retry that landed still says %q", s.m.detailAgeSuffix())
	}
}

// A throttled refresh is not retried by the clock (rail 429): its budget is
// reset only by a read that lands or a person, so a host still answering 429
// is asked again only when someone presses r.
func TestAKeptDetailAThrottledRefreshFailedWaitsForAPerson(t *testing.T) {
	m := newModel(Options{})
	now := freshT0
	m.cache = newCache(func() time.Time { return now })
	k := prKey("", freshRepo(), "823")
	for _, c := range []struct {
		err   error
		retry bool
	}{
		{errBlip, true},
		{&transport.StatusError{Code: 429, RetryAfter: time.Second}, false},
	} {
		m.cache.put(k, "the overview")
		m.cache.drop(k)
		m.cache.fail(k, c.err)
		now = now.Add(defaultDetailExpiry + time.Second)
		if got := m.expireDetail([]cacheKey{k}); got != c.retry {
			t.Errorf("a detail kept past %v, a window on: dropped %v, want %v", c.err, got, c.retry)
		}
	}
}

// I2: an issue's comments are one of those reads. The detail's read of them
// turned any failure into "there are none", which put a wrong answer over the
// last good one and marked nothing -- the one read 4.6's keeping missed.
func TestAFailedRefreshOfAnIssuesCommentsKeepsThem(t *testing.T) {
	// The reviewer's probe: comments cached, dropped as r or an expiry drops
	// them, and the read again fails.
	k := key("jira", "comments", "PROJ-1")
	m := newModel(Options{})
	good := []tracker.Comment{{ID: "1"}}
	m.cache.putBounded(k, good, nil)
	m.cache.drop(k)
	src := &fakeIssues{err: errors.New("HTTP 503 from jira.invalid")}
	next, _ := m.Update(loadIssueComments(context.Background(), k, jiraOpts(src), "PROJ-1"))
	m = next.(model)
	v, _, _ := m.cache.get(k)
	if cs, _ := v.([]tracker.Comment); len(cs) != 1 {
		t.Errorf("the last good comments were replaced after a failed refresh: %#v", v)
	}
	if _, _, marked := m.cache.failure(k); !marked {
		t.Error("the kept comments are not marked as kept past a failure")
	}
	if m.err != nil {
		t.Errorf("a comments read raised the banner: %v", m.err)
	}

	// And on screen: the issue's detail keeps its comments, its title says
	// the refresh failed, and the issue's Comments row still has them.
	opts := demoOptions(t)
	issues := opts.Issues.(*fakeIssues)
	s := newSession(t, opts, 80, 24)
	now := clockAt(s, ovNow)
	s.press("1", "enter")
	*now = now.Add(5 * time.Minute)
	issues.commentsErr = errors.New("HTTP 503 from jira.invalid")
	s.press("r")
	*now = now.Add(2 * time.Minute)
	s.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	sc := s.screen()
	sc.assertWellFormed(t, 80, 24)
	if !sc.contains("Reproduced on the second run.") {
		t.Errorf("a failed refresh lost the comments:\n%s", sc)
	}
	if !strings.Contains(sc.row(0), "refresh failed 2m ago") {
		t.Errorf("the kept comments do not say the refresh failed: %q", sc.row(0))
	}
	if s.m.err != nil {
		t.Errorf("the banner rose over comments still on show: %v", s.m.err)
	}
	sc.assertMatchesGolden(t, "issue-comments-stale")

	s.press("enter", "j")
	if sc := s.screen(); !sc.contains("Reproduced on the second run.") || sc.contains("(no comments)") {
		t.Errorf("the issue's Comments row lost the kept comments:\n%s", sc)
	}
	// And at 80 columns it says so: its title ("PROJ-100  2 comments") left
	// the mark no room and the edge dropped it, so the row read as current
	// (fix wave 4's follow-up). A failure mark outranks the title down to its
	// floor; the status row offers ! for the failure behind it.
	sc = s.screen()
	s.assertFrame(t)
	if !strings.Contains(sc.row(0), "refresh failed 2m ago") {
		t.Errorf("the Comments row's kept comments do not say the refresh failed: %q", sc.row(0))
	}
	if !strings.Contains(sc.row(23), "! error") {
		t.Errorf("the status row offers no ! for the failed refresh: %q", sc.row(23))
	}
	sc.assertMatchesGolden(t, "issue-comments-row-stale")
}

// With nothing to keep, a comments read that fails says so, in the detail
// and on the Comments screen -- never "(no comments)", and never the banner
// over a description that arrived (#235's scope).
func TestAFirstReadOfAnIssuesCommentsThatFailsSaysSo(t *testing.T) {
	opts := demoOptions(t)
	opts.Issues.(*fakeIssues).commentsErr = errors.New("HTTP 503 from jira.invalid")
	s := newSession(t, opts, 80, 24)
	s.press("1", "enter")
	sc := s.screen()
	if !sc.contains("What happened") || !sc.contains("could not be read") {
		t.Errorf("the detail does not say its comments could not be read:\n%s", sc)
	}
	if s.m.err != nil {
		t.Errorf("a comments read raised the banner over the description: %v", s.m.err)
	}
	s.press("enter", "j", "enter")
	sc = s.screen()
	if sc.contains("(no comments)") || !sc.contains("HTTP 503") {
		t.Errorf("the Comments screen does not say the read failed:\n%s", sc)
	}
}

// A first load that fails has nothing to keep, and still says so.
func TestAFirstLoadThatFailsStillShowsTheError(t *testing.T) {
	opts := demoOptions(t)
	opts.Code.(*fakeCode).err = errBlip
	s := newSession(t, opts, 80, 24)
	s.press("2", "j", "enter")
	if sc := s.screen(); !sc.contains("error: dial tcp") {
		t.Fatalf("a first load that failed does not say so:\n%s", sc)
	}
}

func TestAFailedRefreshOfADashboardSectionKeepsItsRows(t *testing.T) {
	opts := dashOptions(t, mineSection, assignedSection)
	code := opts.Code.(*fakeCode)
	s := newSession(t, opts, 80, 24)
	now := clockAt(s, ovNow)
	s.press("r")
	*now = now.Add(5 * time.Minute)
	code.err = errBlip
	// The refetch timer, which nobody pressed: the case the finding names.
	s.send(refetchTickMsg{})
	*now = now.Add(2 * time.Minute)
	s.m.status = s.m.describe()

	sc := s.screen()
	s.assertFrame(t)
	if !sc.contains("Fix the thing") || sc.contains("unreachable") {
		t.Errorf("the section lost its rows to a failed refetch:\n%s", sc)
	}
	if !strings.Contains(sc.row(0), "Mine (2!)") {
		t.Errorf("the tab %q does not say its count is from before a failed refresh", sc.row(0))
	}
	if want := "2 rows, 7m ago; refresh failed 2m ago — ! for why"; s.m.status != want {
		t.Errorf("status = %q, want %q", s.m.status, want)
	}
	sc.assertMatchesGolden(t, "stale-dashboard")
}

func TestAFailedRefreshOfTheOverviewKeepsItsWidgets(t *testing.T) {
	opts := overviewOptions(t)
	failing := false
	opts.OverviewWork = func(context.Context) (OverviewWork, error) {
		if failing {
			return OverviewWork{}, errBlip
		}
		return ovWorkReport(), nil
	}
	opts.OverviewNeeds = func(context.Context) (NotificationReport, error) {
		if failing {
			return NotificationReport{}, errBlip
		}
		return ovNeedsReport(), nil
	}
	s, now := ovClockSession(t, opts, 110, 30)
	*now = now.Add(5 * time.Minute)
	failing = true
	s.press("r")
	*now = now.Add(2 * time.Minute)

	sc := s.screen()
	s.assertFrame(t)
	for _, want := range []string{"Add the overview", "Write the spec", "PR #823"} {
		if !sc.contains(want) {
			t.Errorf("a failed refresh lost %q:\n%s", want, sc)
		}
	}
	if sc.contains("could not be read") {
		t.Errorf("a widget shows the failure in place of what it had:\n%s", sc)
	}
	if !strings.Contains(sc.row(1), "refreshed 7m ago") || !strings.Contains(sc.row(1), "refresh failed 2m ago — ! for why") {
		t.Errorf("the header %q does not say the last success and the failure", sc.row(1))
	}
	if !sc.contains("refresh failed 2m ago") {
		t.Errorf("no widget says its rows are from before a failed refresh:\n%s", sc)
	}
	sc.assertMatchesGolden(t, "stale-overview")

	s.press("!")
	if !strings.Contains(strings.Join(s.m.text.Lines, " "), "is the VPN up?") {
		t.Fatalf("! on the Overview did not open the refresh's failure: %q", s.m.text.Lines)
	}
}

// A board the timer refetches in place keeps its cards through a failure, and
// its status line says so as a list's does.
func TestAFailedRefetchOfABoardKeepsItsCards(t *testing.T) {
	opts, _, _ := boardListDash(t)
	failing := false
	good := boardViewFixture()
	opts.JiraBoard = func(context.Context, int64, int64) (JiraBoardView, error) {
		if failing {
			return JiraBoardView{}, errBlip
		}
		return good, nil
	}
	s := listSession(t, opts, 100, 30)
	failing = true
	s.send(refetchTickMsg{})
	if !s.screen().contains("SYN-5") {
		t.Fatalf("the board lost its cards to a failed refetch:\n%s", s.screen())
	}
	if !strings.Contains(s.m.describe(), "refresh failed just now — ! for why") {
		t.Fatalf("the board's status is %q", s.m.describe())
	}
}

// The header's "refreshed" is a success's age: a first load that failed
// everywhere is not "refreshed just now".
func TestTheOverviewHeaderDoesNotCallAFailureRefreshed(t *testing.T) {
	opts := overviewOptions(t)
	opts.OverviewWork = func(context.Context) (OverviewWork, error) { return OverviewWork{}, errBlip }
	opts.OverviewNeeds = func(context.Context) (NotificationReport, error) { return NotificationReport{}, errBlip }
	s := ovSession(t, opts, 110, 30)
	if h := s.screen().row(1); strings.Contains(h, "refreshed") || !strings.Contains(h, "read failed") {
		t.Fatalf("the header over reads that all failed is %q", h)
	}
}
