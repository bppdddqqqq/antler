package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/markup"
	"github.com/bppdddqqqq/antler/pkg/tracker"
	tea "github.com/charmbracelet/bubbletea"
)

var freshT0 = time.Date(2026, 9, 14, 10, 0, 0, 0, time.UTC)

// freshModel is a model whose cache clock is held at freshT0, so "stored at"
// is a value the test chooses rather than the wall clock.
func freshModel() model {
	m := newModel(Options{})
	m.cache = newCache(func() time.Time { return freshT0 })
	return m
}

func putIssueDetail(m model, org, k string) {
	m.cache.put(issueKeyFor(org, k), &tracker.Issue{Key: k})
	m.cache.put(issueCommentsKey(org, k), []tracker.Comment{})
}

func hasIssueDetail(m model, org, k string) (issue, comments bool) {
	_, _, issue = m.cache.get(issueKeyFor(org, k))
	_, _, comments = m.cache.get(issueCommentsKey(org, k))
	return
}

func jiraTime(t time.Time) string { return t.Format("2006-01-02T15:04:05.000-0700") }

func landIssues(m model, org string, issues ...tracker.Issue) {
	m.putLoaded(loadedMsg{key: scopedKey(org, "jira", "mine"), value: issues, org: org})
}

func TestAListWithANewerUpdatedDropsThatIssuesDetailAndComments(t *testing.T) {
	m := freshModel()
	putIssueDetail(m, "", "PROJ-100")
	putIssueDetail(m, "", "PROJ-101")
	landIssues(m, "",
		tracker.Issue{Key: "PROJ-100", Updated: jiraTime(freshT0.Add(time.Minute))},
		tracker.Issue{Key: "PROJ-101", Updated: jiraTime(freshT0.Add(-time.Hour))})
	if i, c := hasIssueDetail(m, "", "PROJ-100"); i || c {
		t.Errorf("PROJ-100 detail kept (issue=%v comments=%v) though the list says it changed since", i, c)
	}
	if i, c := hasIssueDetail(m, "", "PROJ-101"); !i || !c {
		t.Errorf("PROJ-101 detail dropped (issue=%v comments=%v) though it is newer than the list's word", i, c)
	}
}

func TestAListWithAnOlderUpdatedKeepsTheDetail(t *testing.T) {
	m := freshModel()
	putIssueDetail(m, "", "PROJ-100")
	landIssues(m, "", tracker.Issue{Key: "PROJ-100", Updated: jiraTime(freshT0.Add(-time.Second))})
	if i, c := hasIssueDetail(m, "", "PROJ-100"); !i || !c {
		t.Errorf("detail dropped (issue=%v comments=%v) for an issue last updated before it was stored", i, c)
	}
}

func TestAnUnparsableOrEmptyUpdatedDropsNothing(t *testing.T) {
	m := freshModel()
	putIssueDetail(m, "", "PROJ-100")
	putIssueDetail(m, "", "PROJ-101")
	landIssues(m, "", tracker.Issue{Key: "PROJ-100", Updated: ""}, tracker.Issue{Key: "PROJ-101", Updated: "yesterday"})
	for _, k := range []string{"PROJ-100", "PROJ-101"} {
		if i, c := hasIssueDetail(m, "", k); !i || !c {
			t.Errorf("%s detail dropped on an Updated that says nothing", k)
		}
	}
}

func TestParseIssueTimeTakesJiraAndRFC3339(t *testing.T) {
	for _, s := range []string{"2026-09-14T10:00:00.000+0200", "2026-09-14T10:00:00Z", "2026-09-14T10:00:00.5+02:00"} {
		if _, ok := parseIssueTime(s); !ok {
			t.Errorf("parseIssueTime(%q) refused", s)
		}
	}
	got, _ := parseIssueTime("2026-09-14T10:00:00.000+0200")
	if want := time.Date(2026, 9, 14, 8, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Errorf("parsed %v, want %v", got, want)
	}
	for _, s := range []string{"", "yesterday"} {
		if _, ok := parseIssueTime(s); ok {
			t.Errorf("parseIssueTime(%q) accepted", s)
		}
	}
}

func TestAKeyInFlightIsNotDropped(t *testing.T) {
	m := freshModel()
	putIssueDetail(m, "", "PROJ-100")
	m.markInflight(issueKeyFor("", "PROJ-100"))
	landIssues(m, "", tracker.Issue{Key: "PROJ-100", Updated: jiraTime(freshT0.Add(time.Minute))})
	if i, _ := hasIssueDetail(m, "", "PROJ-100"); !i {
		t.Error("an issue key whose read is in flight was dropped; its answer is already coming")
	}
	if !m.inflight[issueKeyFor("", "PROJ-100")] {
		t.Error("the in-flight mark was lost")
	}
	// The comments key is not in flight, so it goes: only the named key is spared.
	if _, c := hasIssueDetail(m, "", "PROJ-100"); c {
		t.Error("the comments key, not in flight, was kept")
	}
}

func TestAnotherOrganisationsDetailIsLeftAlone(t *testing.T) {
	m := freshModel()
	putIssueDetail(m, "", "PROJ-100")
	putIssueDetail(m, "public", "PROJ-100")
	landIssues(m, "public", tracker.Issue{Key: "PROJ-100", Updated: jiraTime(freshT0.Add(time.Minute))})
	if i, _ := hasIssueDetail(m, "", "PROJ-100"); !i {
		t.Error("the acting organisation's PROJ-100 was dropped by another organisation's list")
	}
	if i, _ := hasIssueDetail(m, "public", "PROJ-100"); i {
		t.Error("the listing organisation's own PROJ-100 detail was kept")
	}
}

func freshRepo() forge.RepoRef { return forge.ParseRepoRef("PROJ/repo-one") }

func TestAPRListWithANewerUpdatedDropsItsComments(t *testing.T) {
	repo := freshRepo()
	m := freshModel()
	m.cache.put(commentsKey("", repo, "823"), []forge.Comment{})
	m.cache.put(commentsKey("", repo, "812"), []forge.Comment{})
	prs := []forge.PullRequest{
		{ID: 823, Updated: freshT0.Add(time.Minute)},
		{ID: 812, Updated: freshT0.Add(-time.Hour)},
	}
	m.putLoaded(loadedMsg{key: prsKey("", repo, "open"), value: prs, org: "", repo: repo, seed: prSeeds("", repo, prs)})
	if _, _, ok := m.cache.get(commentsKey("", repo, "823")); ok {
		t.Error("PR 823's comments kept though the list says it changed since")
	}
	if _, _, ok := m.cache.get(commentsKey("", repo, "812")); !ok {
		t.Error("PR 812's comments dropped though it is older than them")
	}
	if _, _, ok := m.cache.get(prKey("", repo, "823")); !ok {
		t.Error("PR 823's overview was not reseeded by the list")
	}
}

func TestASectionAndANotificationListDropTheirPRCommentsToo(t *testing.T) {
	repo := freshRepo()
	m := freshModel()
	m.cache.put(commentsKey("", repo, "1"), nil)
	m.cache.put(commentsKey("public", repo, "2"), nil)
	newer := freshT0.Add(time.Minute)
	m.putLoaded(loadedMsg{key: key("section", "code", "Mine"), org: "",
		value: []sectionPR{{Repo: repo, PR: forge.PullRequest{ID: 1, Updated: newer}}}})
	if _, _, ok := m.cache.get(commentsKey("", repo, "1")); ok {
		t.Error("a code section's list kept a stale PR's comments")
	}
	m.putLoaded(loadedMsg{key: key("section", "notifications", "Log"), org: "",
		value: NotificationReport{Rows: []Notification{{Org: "public", Repo: repo, PR: &forge.PullRequest{ID: 2, Updated: newer}}}}})
	if _, _, ok := m.cache.get(commentsKey("public", repo, "2")); ok {
		t.Error("a notifications list kept a stale PR's comments, under the row's own organisation")
	}
}

// A bound organisation's Overview needs report leaves its rows' Org empty --
// it is that organisation's own list -- so the organisation the report was
// read from stands in. Falling back to the acting one would drop the wrong
// organisation's comments and keep the stale ones.
func TestAnOverviewNeedsRowWithNoOrgDropsItsReportsOrganisationsComments(t *testing.T) {
	repo := freshRepo()
	m := freshModel()
	m.cache.put(commentsKey("public", repo, "3"), nil)
	m.cache.put(commentsKey("", repo, "3"), nil)
	newer := freshT0.Add(time.Minute)
	m.putLoaded(loadedMsg{key: overviewNeedsKey("public"), org: "public",
		value: NotificationReport{Rows: []Notification{{Repo: repo, PR: &forge.PullRequest{ID: 3, Updated: newer}, Needs: "reply"}}}})
	if _, _, ok := m.cache.get(commentsKey("public", repo, "3")); ok {
		t.Error("public's needs report kept public's stale PR comments")
	}
	if _, _, ok := m.cache.get(commentsKey("", repo, "3")); !ok {
		t.Error("public's needs report dropped the acting organisation's comments for its own PR")
	}
}

func TestSelectingADroppedRowFetchesItsDetailAgain(t *testing.T) {
	opts := demoOptions(t)
	src := opts.Issues.(*fakeIssues)
	s := newSession(t, opts, 100, 30)
	s.press("1", "enter")
	s.cursorTo(func(p any) bool { ip, ok := p.(issuePick); return ok && ip.Key == "PROJ-100" })
	s.press("j", "k") // away and back, so the row is selected after the list is settled
	first := 0
	for _, k := range src.gotPaths {
		if k == "PROJ-100" {
			first++
		}
	}
	if first != 1 {
		t.Fatalf("setup: PROJ-100 fetched %d times, want 1", first)
	}

	changed := *src.issue
	changed.Description = tracker.Doc{Rows: markup.WikiToLines("A brand new description")}
	src.issue = &changed
	src.issues[0].Updated = jiraTime(time.Now().Add(time.Hour))

	s.press("r")
	s.cursorTo(func(p any) bool { ip, ok := p.(issuePick); return ok && ip.Key == "PROJ-100" })
	s.press("j", "k")
	n := 0
	for _, k := range src.gotPaths {
		if k == "PROJ-100" {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("PROJ-100 fetched %d times, want 2 (the list said it changed)", n)
	}
	if !s.screen().contains("A brand new description") {
		t.Errorf("the pane does not show the new description:\n%v", s.screen())
	}
}

// ---------- the detail's own age ----------

// clockSession is a session on one screen whose cache clock is the test's:
// *now is what every "stored at" and every age reads, so a test says how long
// ago a detail was fetched by moving it rather than by waiting.
func clockSession(t *testing.T, opts Options, scr func(*cache) Screen) (*session, *time.Time) {
	t.Helper()
	t.Setenv("NO_COLOR", "1")
	if opts.selectDebounce == 0 {
		opts.selectDebounce = time.Nanosecond
	}
	now := freshT0
	m := newModel(opts)
	m.cache.clock = func() time.Time { return now }
	s := &session{t: t, m: m, width: 100, height: 24}
	s.send(tea.WindowSizeMsg{Width: 100, Height: 24})
	s.run(s.m.push(scr(s.m.cache)))
	return s, &now
}

func twoPRs() *fakeCode {
	return &fakeCode{
		prs: []forge.PullRequest{{ID: 823, Title: "one", State: "OPEN"}, {ID: 824, Title: "two", State: "OPEN"}},
		pr:  &forge.PullRequest{ID: 823, Title: "one", State: "OPEN"},
	}
}

func prSession(t *testing.T, code *fakeCode, every time.Duration) (*session, *time.Time) {
	opts := Options{Code: code, Repo: freshRepo(), RefetchEvery: every}
	return clockSession(t, opts, func(c *cache) Screen { return prsScreen(c, opts, opts.Repo, "open") })
}

func TestROnAListAlsoRefetchesTheSelectedRowsDetail(t *testing.T) {
	is := &fakeIssues{
		issues:   []tracker.Issue{{Key: "PROJ-1", Summary: "s"}},
		issue:    &tracker.Issue{Key: "PROJ-1", Summary: "s"},
		comments: []tracker.Comment{},
	}
	opts := jiraOpts(is)
	s, _ := clockSession(t, opts, func(c *cache) Screen {
		return issuesScreen(c, opts, issueScope{Project: "PROJ"}, "updated")
	})
	before := len(is.gotPaths)
	if before == 0 {
		t.Fatal("selecting the first row fetched no issue; the test has nothing to compare")
	}
	s.press("r")
	if got := len(is.gotPaths) - before; got != 1 {
		t.Errorf("r made %d GetIssue calls, want 1: the list is refreshed and so is the row's detail", got)
	}
}

func TestAPRDetailOlderThanTheIntervalIsFetchedAgainWhenSelected(t *testing.T) {
	code := twoPRs()
	s, now := prSession(t, code, 0)
	// The list seeds each overview, so landing it costs no per-row read.
	if code.prCalls != 0 {
		t.Fatalf("first selection made %d PR calls, want 0 (the list seeded it)", code.prCalls)
	}
	*now = now.Add(6 * time.Minute)
	s.press("j", "k")
	if code.prCalls != 2 {
		t.Errorf("after 6m and a walk to #824 and back there were %d PR calls, want 2, one per stale overview", code.prCalls)
	}
}

func TestAPRDetailYoungerThanTheIntervalIsNotFetchedAgain(t *testing.T) {
	code := twoPRs()
	s, now := prSession(t, code, 0)
	*now = now.Add(4 * time.Minute)
	s.press("j", "k")
	if code.prCalls != 0 {
		t.Errorf("%d PR calls, want 0; 4m is inside the interval", code.prCalls)
	}
}

func TestTheIntervalFollowsRefetchMinutesWhenSet(t *testing.T) {
	code := twoPRs()
	s, now := prSession(t, code, 10*time.Minute)
	*now = now.Add(6 * time.Minute)
	s.press("j", "k")
	if code.prCalls != 0 {
		t.Errorf("%d PR calls, want 0: 6m is inside a 10m interval", code.prCalls)
	}
	m := newModel(Options{RefetchEvery: 10 * time.Minute})
	if m.detailExpiry() != 10*time.Minute || func() time.Duration { d := newModel(Options{}); return d.detailExpiry() }() != defaultDetailExpiry {
		t.Error("detailExpiry must be RefetchEvery when positive, else the default")
	}
}

func TestTheDetailTitleSaysHowOldItIs(t *testing.T) {
	code := twoPRs()
	s, now := prSession(t, code, time.Hour*24)
	if s.screen().contains("fetched") {
		t.Errorf("a just-fetched detail already carries an age:\n%s", s.screen())
	}
	*now = now.Add(2 * time.Hour)
	s.send(tea.WindowSizeMsg{Width: 100, Height: 24})
	if !strings.Contains(s.screen().row(0), "fetched 2h ago") {
		t.Errorf("the detail's top edge does not say how old it is:\n%s", s.screen())
	}
}

func TestATimerTickNeverResetsAThrottleBudget(t *testing.T) {
	code := twoPRs()
	s, _ := prSession(t, code, time.Nanosecond)
	k := s.m.listKey
	s.m.throttleTries[k] = 2
	for _, dk := range s.m.detailKeys() {
		s.m.throttleTries[dk] = 2
	}
	next, _ := s.m.Update(refetchTickMsg{})
	m := next.(model)
	if m.throttleTries[k] != 2 {
		t.Errorf("a tick reset the list's budget to %d", m.throttleTries[k])
	}
	for _, dk := range m.detailKeys() {
		if m.throttleTries[dk] != 2 {
			t.Errorf("a tick reset %v's budget to %d", dk, m.throttleTries[dk])
		}
	}
}

// ---------- a screen's own list is never dropped by freshness ----------

func threeIssueComments() []tracker.Comment {
	out := make([]tracker.Comment, 3)
	for i := range out {
		out[i] = tracker.Comment{Author: tracker.User{DisplayName: "Ann"},
			Body: tracker.Doc{Rows: markup.WikiToLines("comment")}}
	}
	return out
}

// The comments key is both the issue's detail and the Comments screen's own
// list. Dropping it under that screen reloads it to its placeholder, reload
// clamps the cursor to 0, and the answer lands with the cursor still there --
// so the next `c` aims at the wrong comment.
func TestAListLandingNeverDropsTheKeyTheCommentsScreenIsShowing(t *testing.T) {
	is := &fakeIssues{issue: &tracker.Issue{Key: "PROJ-100"}, comments: threeIssueComments()}
	opts := jiraOpts(is)
	s, _ := clockSession(t, opts, func(c *cache) Screen { return issueCommentsScreen(c, opts, "PROJ-100") })
	s.press("j", "j")
	if s.m.list.Selected != 2 {
		t.Fatalf("setup: cursor on row %d, want 2", s.m.list.Selected)
	}
	calls := is.commentCalls
	s.send(loadedMsg{key: scopedKey("", "jira", "mine"), org: "",
		value: []tracker.Issue{{Key: "PROJ-100", Updated: jiraTime(freshT0.Add(time.Minute))}}})
	// The session settles every command, so a dropped key is already fetched
	// again by now: the call count is what says it was dropped.
	if _, _, ok := s.m.cache.get(issueCommentsKey("", "PROJ-100")); !ok || is.commentCalls != calls {
		t.Errorf("a landing list dropped the key the Comments screen on show reads (%d more Comments calls)",
			is.commentCalls-calls)
	}
	if s.m.list.Selected != 2 {
		t.Errorf("after a list landed the cursor is on row %d, want 2", s.m.list.Selected)
	}
}

func threePRThreads() []forge.Comment {
	return []forge.Comment{{ID: 1, Text: "one"}, {ID: 2, Text: "two"}, {ID: 3, Text: "three"}}
}

// The same on another tab: tab A rests on a pull request's Comments, tab B's
// overview of that pull request ages out, and coming back to A must land on
// the thread it was left on.
func TestAnExpiryOnAnotherTabNeverDropsATabsCommentsScreen(t *testing.T) {
	opts := dashOptions(t, mineSection, reviewSection)
	code := opts.Code.(*fakeCode)
	code.comments = threePRThreads()
	repo := forge.ParseRepoRef("PROJ/repo-one")
	t.Setenv("NO_COLOR", "1")
	opts.selectDebounce = time.Nanosecond
	now := freshT0
	s := &session{t: t, m: newModel(opts), width: 100, height: 30}
	s.m.cache.clock = func() time.Time { return now }
	s.run(s.m.initCmd)
	s.send(tea.WindowSizeMsg{Width: 100, Height: 30})

	s.run(s.m.push(prCommentsScreen(s.m.cache, opts, repo, "823")))
	s.press("j", "j")
	if s.m.current().Name != "pr-comments" || s.m.list.Selected != 2 {
		t.Fatalf("setup: on %q row %d, want pr-comments row 2", s.m.current().Name, s.m.list.Selected)
	}
	s.press("l")
	if cur, ok := s.m.list.current().(sectionPR); !ok || cur.PR.ID != 823 {
		t.Fatalf("setup: tab 1's cursor is on %#v, want PR 823", s.m.list.current())
	}
	now = now.Add(6 * time.Minute)
	s.press("j", "k")
	if code.prCalls == 0 {
		t.Fatal("setup: PR 823's overview did not expire, so nothing was tested")
	}
	if _, _, ok := s.m.cache.get(commentsKey("", repo, "823")); !ok {
		t.Error("an expiry on tab 1 dropped the key tab 0's Comments screen reads")
	}
	s.press("h")
	if s.m.current().Name != "pr-comments" || s.m.list.Selected != 2 {
		t.Errorf("back on tab 0: %q row %d, want pr-comments row 2", s.m.current().Name, s.m.list.Selected)
	}
}

// ---------- what the clock may not touch ----------

// A cached error is not a detail that went stale: it is an answer, and the
// one way to ask again is a person pressing `r` -- a 429 whose self-heal
// budget is spent must not be re-asked by the clock, which would be the spin
// the budget exists to stop. Nor does the title age it as "fetched".
func TestAnErrorEntryNeitherExpiresNorCarriesAnAge(t *testing.T) {
	m := newModel(Options{})
	now := freshT0
	m.cache = newCache(func() time.Time { return now })
	k := prKey("", freshRepo(), "823")
	m.cache.put(k, errTest)
	now = now.Add(2 * time.Hour)
	m.textKeys = []cacheKey{k}
	if got := m.detailAgeSuffix(); got != "" {
		t.Errorf("an error entry's title says %q; a failure was never fetched", got)
	}
	if m.expireDetail([]cacheKey{k}) {
		t.Error("expireDetail reported dropping an error entry")
	}
	if _, _, ok := m.cache.get(k); !ok {
		t.Error("the clock dropped a cached error; only r may ask again")
	}
}

// A hidden pane owes no fetch, so it may not drop anything either: the drop
// would buy a request nobody can see the answer to, and leave the row's
// detail missing for nothing.
func TestAHiddenPaneNeverExpiresADetail(t *testing.T) {
	code := twoPRs()
	s, now := prSession(t, code, 0)
	s.press("p")
	if !s.m.previewHidden {
		t.Fatal("setup: p did not hide the pane")
	}
	*now = now.Add(6 * time.Minute)
	s.press("j")
	k := prKey("", freshRepo(), "824")
	if _, _, ok := s.m.cache.get(k); !ok {
		t.Error("moving the cursor with the pane hidden dropped #824's overview")
	}
	if code.prCalls != 0 {
		t.Errorf("%d PR calls with the pane hidden, want 0", code.prCalls)
	}
}
