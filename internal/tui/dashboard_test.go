package tui

import (
	"bytes"
	"context"
	"fmt"
	"go/ast"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// The dashboard (#122). Every test here drives a whole session through the
// harness and reads the frame, because the dashboard's promises are all about
// what is on screen: a count that says which of three things it means, a tab
// bar that does not push the status bar off, a failing section that costs its
// own tab and nothing else.

// The retired stand-ins' shape, spelled out: the frames on record are drawn
// from these sections, whatever the board hands the program today.
var (
	mineSection     = config.Section{Title: "Mine", Role: config.RoleCode, Code: config.CodeSection{Mine: true, State: "open"}}
	reviewSection   = config.Section{Title: "Review", Role: config.RoleCode, Code: config.CodeSection{ReviewerMine: true, State: "open"}}
	assignedSection = config.Section{Title: "Assigned to me", Role: config.RoleIssues, Issues: config.IssuesSection{Mine: true}}
)

// sectionQueryStub stands in for internal/cli's sectionIssueQuery, which is
// graded there against the commands it mirrors. What this package owes is
// that the query it is handed is the one sent -- so the stub makes one that
// names the section, and a test can read it back off the fake.
func sectionQueryStub(s config.Section) (tracker.Query, error) {
	return tracker.Query{Raw: "section: " + s.Title}, nil
}

// dashOptions is demoOptions with a dashboard on it.
func dashOptions(t *testing.T, sections ...config.Section) Options {
	t.Helper()
	opts := demoOptions(t)
	// One repository, so a code section's rows are the fake's two pull
	// requests once and the repository column stays out of the frames on
	// record; TestASectionOverSeveralRepositoriesNamesEachRowsOwn covers two.
	opts.Repos = opts.Repos[:1]
	opts.Sections = sections
	opts.SectionIssues = sectionQueryStub
	opts.RepoFor = func(name string) (forge.RepoRef, error) { return forge.ParseRepoRef("PROJ/" + name), nil }
	return opts
}

// holdKey keeps one key's result in flight for good.
func holdKey(k cacheKey) func(tea.Msg) bool {
	return func(msg tea.Msg) bool {
		l, ok := msg.(loadedMsg)
		return ok && l.key.joined == k.joined
	}
}

// failingIssues answers every issue read with an error, so a section on it
// fails while the code sections beside it land.
func failingIssues() *fakeIssues { return &fakeIssues{err: errTest} }

// The goldens the issue asks for: the dashboard at 80x24 and at a narrow width,
// with one section still loading and one failed, and a shipped section that
// was dropped named on the tab row. Regenerate with -update and read the diff.
func TestTheDashboardLooksLikeThis(t *testing.T) {
	dropped := []DroppedSection{{Title: "Runbooks", Note: "note: the built-in \"Runbooks\" section is not on this dashboard."}}
	for _, tc := range []struct {
		golden        string
		width, height int
		keys          []string
	}{
		{"dashboard", 80, 24, nil},
		{"dashboard-narrow", 50, 16, nil},
		// The failed section on show: its tab is the one bracketed, and the
		// list says what went wrong rather than looking empty.
		{"dashboard-failed", 80, 24, []string{"l", "l"}},
	} {
		t.Run(tc.golden, func(t *testing.T) {
			opts := dashOptions(t, mineSection, reviewSection, assignedSection)
			opts.Issues = failingIssues()
			opts.Dropped = dropped
			s := newSessionHolding(t, opts, tc.width, tc.height, holdKey(sectionKey(reviewSection)))
			s.press(tc.keys...)
			s.assertFrame(t)
			s.screen().assertMatchesGolden(t, tc.golden)
		})
	}
}

// The count says which of three things it means, and cache.get's third return
// is what tells the first two apart. "…" and "(0)" looking alike on a screen
// whose job is "is anything waiting on me" is the defect the issue names.
func TestATabCountTellsNotFetchedFromEmptyFromFailed(t *testing.T) {
	empty := config.Section{Title: "Nothing", Role: config.RoleWiki, Wiki: config.WikiSection{Space: "ENG"}}
	opts := dashOptions(t, mineSection, reviewSection, empty, assignedSection)
	opts.Wiki = &fakeWiki{}
	opts.Issues = failingIssues()
	s := newSessionHolding(t, opts, 120, 24, holdKey(sectionKey(reviewSection)))
	// A tab is fetched when first shown, so walk all four and come back.
	s.press("l", "l", "l", "l")
	tabs := s.screen().row(0)
	for _, want := range []string{"[Mine (2)]", " Review … ", " Nothing (0) ", " Assigned to me (!) "} {
		if !strings.Contains(tabs, want) {
			t.Errorf("the tab row %q does not carry %q", tabs, want)
		}
	}
}

// Each shown section's load lands as its own message -- so the one that fails
// costs its own tab and the error banner stays off the section on show. (D3
// sent every load at launch; tabs are now fetched when first shown, so the
// test shows each one first.)
func TestEverySectionIsFetchedAndAFailureCostsOnlyItsTab(t *testing.T) {
	opts := dashOptions(t, mineSection, reviewSection, assignedSection)
	issues := failingIssues()
	opts.Issues = issues
	code := opts.Code.(*fakeCode)
	// Assigned's answer is held until its tab has been left, so it lands
	// BEHIND another tab, which is the case this test is about.
	s := newSessionHolding(t, opts, 80, 24, holdKey(sectionKey(assignedSection)))
	// Show Assigned (h wraps to it) and Review, ending on Mine.
	s.press("h", "l", "l", "h")

	if len(issues.gotQuery) != 1 || issues.gotQuery[0].Raw != "section: Assigned to me" {
		t.Errorf("the issues section sent %+v when it was first shown, want the one SectionIssues built for it", issues.gotQuery)
	}
	// Two code sections over the one configured repository: two listings,
	// before any key is pressed.
	if code.calls != 2 {
		t.Errorf("the code sections made %d listing calls, want 2, one per section", code.calls)
	}
	if s.m.err != nil {
		t.Errorf("a failure behind another tab reached the banner over the section on show: %v", s.m.err)
	}
	sc := s.screen()
	if sc.contains("Is the VPN up?") {
		t.Errorf("the failing section's error is on screen while another section is showing:\n%s", sc)
	}
	if !sc.contains("#823") {
		t.Errorf("the section on show did not render beside the failing one:\n%s", sc)
	}
	// Any success after a failure clears the banner -- so a failure that
	// landed early can pass by luck. A failure landing LAST, with nothing after it, is the
	// case that must still leave the section on show alone.
	s.hold = nil
	s.send(loadedMsg{key: sectionKey(assignedSection), err: errTest})
	if s.m.err != nil || s.m.status == "read failed" {
		t.Errorf("a failure landing last behind another tab reached the section on show: err=%v status=%q",
			s.m.err, s.m.status)
	}
	if sc := s.screen(); sc.contains("Is the VPN up?") {
		t.Errorf("a failure landing last behind another tab is on screen:\n%s", sc)
	}
	// And switching to it says what went wrong, in its own list.
	s.press("l", "l")
	if sc := s.screen(); !sc.contains("error: Is the VPN up?") {
		t.Errorf("the failed section's own tab does not say why:\n%s", sc)
	}
}

// A section whose answer is still in flight is not asked for again when its
// tab is visited -- otherwise every tab walked through during the first burst
// is a duplicate request.
func TestVisitingATabStillInFlightDoesNotAskTwice(t *testing.T) {
	opts := dashOptions(t, mineSection, reviewSection)
	code := opts.Code.(*fakeCode)
	s := newSessionHolding(t, opts, 80, 24, holdKey(sectionKey(reviewSection)))
	before := code.calls
	s.press("l")
	if code.calls != before+1 {
		t.Fatalf("the first visit made %d listing calls, want 1", code.calls-before)
	}
	s.press("h", "l")
	if code.calls != before+1 {
		t.Errorf("revisiting a tab whose load is in flight made %d more listing call(s)", code.calls-before-1)
	}
	if !s.screen().contains("[Review …]") {
		t.Errorf("the tab still loading is not the one on show:\n%s", s.screen())
	}
}

// h and l are gh-dash's previous and next section, wrapping at both ends; and
// switching back to a tab already fetched costs nothing.
func TestHAndLSwitchSectionsAndWrap(t *testing.T) {
	opts := dashOptions(t, mineSection, reviewSection, assignedSection)
	code := opts.Code.(*fakeCode)
	s := newSession(t, opts, 100, 24)
	for _, step := range []struct{ key, active string }{
		{"l", "[Review (2)]"}, {"l", "[Assigned to me (2)]"}, {"l", "[Mine (2)]"},
		{"h", "[Assigned to me (2)]"}, {"h", "[Review (2)]"},
	} {
		s.press(step.key)
		if tabs := s.screen().row(0); !strings.Contains(tabs, step.active) {
			t.Fatalf("after %s the tab row is %q, want %q active", step.key, tabs, step.active)
		}
	}
	if code.calls != 2 {
		t.Errorf("walking the tabs made %d listing calls in all, want the 2 the first showing of each tab made", code.calls)
	}
	// Off the dashboard they still switch: every tab keeps its own history,
	// so h from a drilled-in screen leaves it for the previous tab.
	s.press("enter")
	s.press("h")
	if tabs := s.screen().row(0); !strings.Contains(tabs, "[Mine (2)]") {
		t.Errorf("h off the dashboard left the tab row %q, want the previous tab active", tabs)
	}
}

// D1: Enter pushes today's screens, and Esc comes back to the same tab.
func TestEnterPushesTheExistingScreenAndEscReturnsToTheSameTab(t *testing.T) {
	opts := dashOptions(t, mineSection, assignedSection)
	s := newSession(t, opts, 80, 24)
	s.press("enter")
	if s.m.current().Name != "pr" {
		t.Fatalf("Enter on a code section's row pushed %q, want the pull request's own screen", s.m.current().Name)
	}
	s.press("esc", "l", "enter")
	if s.m.current().Name != "issue" {
		t.Fatalf("Enter on an issues section's row pushed %q, want the issue's own screen", s.m.current().Name)
	}
	s.press("esc")
	if tabs := s.screen().row(0); !strings.Contains(tabs, "[Assigned to me") {
		t.Fatalf("Esc came back to %q, want the tab it was left on", tabs)
	}
}

// D1's other half: the menus stay reachable. 0 is the system menu, 1/2/3 each
// system's own, all on top of the dashboard.
func TestTheMenusStayReachableFromTheDashboard(t *testing.T) {
	s := newSession(t, dashOptions(t, mineSection), 80, 24)
	for _, tc := range []struct{ key, screen string }{
		{"0", "root"}, {"1", "jira-menu"}, {"2", "bb-menu"}, {"3", "cf-menu"},
	} {
		s.press(tc.key)
		if got := s.m.current().Name; got != tc.screen {
			t.Fatalf("%s opened %q, want %q", tc.key, got, tc.screen)
		}
		if len(s.m.stack) != 2 || s.m.stack[0].Name != "dashboard" {
			t.Fatalf("%s left the stack %v; the menu belongs on top of the dashboard", tc.key, stackNames(s.m.stack))
		}
		s.press("esc")
		if s.m.current().Name != "dashboard" {
			t.Fatalf("Esc from %q went to %q, want the dashboard", tc.screen, s.m.current().Name)
		}
	}
}

func stackNames(stack []Screen) []string {
	var out []string
	for _, s := range stack {
		out = append(out, s.Name)
	}
	return out
}

// A deliberate "sections": [] starts on the root menu, which is the one screen
// useful with nothing written down. 0 on it is harmless.
func TestNoSectionsLandsOnTheMenu(t *testing.T) {
	s := newSession(t, dashOptions(t), 80, 24)
	if s.m.current().Name != "root" {
		t.Fatalf("with no sections the landing screen is %q, want the root menu", s.m.current().Name)
	}
	if strings.Contains(s.screen().row(0), "[") {
		t.Errorf("a tab row was drawn with no sections: %q", s.screen().row(0))
	}
	s.press("2", "0")
	if s.m.current().Name != "root" || len(s.m.stack) != 1 {
		t.Fatalf("0 with no dashboard left %v, want the root menu alone", stackNames(s.m.stack))
	}
}

// The held note (#139) reaches the screen: the tab row names every dropped
// section, and `?` carries each sentence whole -- the capability note and
// #151's no-project note alike.
func TestTheDroppedSectionNotesReachTheScreen(t *testing.T) {
	opts := dashOptions(t, mineSection)
	opts.Dropped = []DroppedSection{
		{Title: "Review", Note: "note: the built-in \"Review\" section is not on this dashboard: it needs \"code.reviewerMine\"."},
		{Title: "Assigned to me", Note: "note: the built-in \"Assigned to me\" section is not on this dashboard: it names no issues.project."},
	}
	s := newSession(t, opts, 120, 30)
	if tabs := s.screen().row(0); !strings.Contains(tabs, "not shown: Review, Assigned to me (? says why)") {
		t.Errorf("the tab row %q does not name the dropped sections", tabs)
	}
	s.press("?")
	sc := s.screen()
	for _, want := range []string{"Not on this dashboard:", `"Review" section is not on this`,
		`"Assigned to me" section is not on this`, "it names no issues.project"} {
		if !sc.contains(want) {
			t.Errorf("? does not show %q:\n%s", want, sc)
		}
	}
}

// With every shipped section dropped -- a GitLab organisation with several
// repositories drops all three -- there is no tab row to name them on, and the
// program lands on the menu. The notes must still reach the screen: the status
// line names them, and `?` there carries the sentences.
func TestDroppedNotesReachTheScreenWhenNoSectionIsLeft(t *testing.T) {
	opts := dashOptions(t)
	opts.Dropped = []DroppedSection{
		{Title: "Mine", Note: "note: the built-in \"Mine\" section is not on this dashboard: it needs \"code.mine\"."},
		{Title: "Assigned to me", Note: "note: the built-in \"Assigned to me\" section is not on this dashboard: it names no issues.project."},
	}
	s := newSession(t, opts, 100, 30)
	if s.m.current().Name != "root" {
		t.Fatalf("with no section left the landing screen is %q, want the menu", s.m.current().Name)
	}
	if last := s.screen().row(29); !strings.Contains(last, "Mine, Assigned to me not shown -- ? says why") {
		t.Errorf("the status line %q does not name the dropped sections", last)
	}
	s.press("?")
	if sc := s.screen(); !sc.contains("Not on this dashboard:") || !sc.contains("it names no") {
		t.Errorf("? on the landing menu does not carry the notes:\n%s", sc)
	}
	// The menu reached with 0 from a dashboard is not the landing screen, and
	// the dashboard's own ? has them there.
	withTabs := dashOptions(t, assignedSection)
	withTabs.Dropped = opts.Dropped
	d := newSession(t, withTabs, 100, 30)
	d.press("0", "?")
	if d.screen().contains("Not on this dashboard:") {
		t.Error("? on the menu over a dashboard repeats the notes the dashboard's own ? carries")
	}
}

// A code section walks its repositories through prFilter -- the filter `antler pr
// list` builds -- one call each, and a section naming its own repositories
// asks about those rather than the configured ones.
func TestACodeSectionAsksEachRepositoryWithTheSectionsFilter(t *testing.T) {
	named := config.Section{Title: "Merged", Role: config.RoleCode, Limit: 7,
		Code: config.CodeSection{Repos: []string{"repo-three"}, State: "merged"}}
	opts := dashOptions(t, mineSection, named)
	code := opts.Code.(*fakeCode)
	code.sawRefs = nil
	s := newSession(t, opts, 80, 24)
	s.press("l") // Merged is fetched when first shown
	got := fmt.Sprint(code.sawRefs)
	if got != "[PROJ/repo-one PROJ/repo-three]" {
		t.Errorf("the code sections asked about %s, want the configured one for Mine, then the named one for Merged", got)
	}
	// Mine is prFilter's own, at the list screen's default size since the
	// section states no limit; Merged carries its own.
	want := []forge.PRFilter{{State: "open", AuthorMine: true, Limit: prFetchLimit}, {State: "merged", Limit: 7}}
	if fmt.Sprint(code.sawFils) != fmt.Sprint(want) {
		t.Errorf("the sections sent %+v, want %+v", code.sawFils, want)
	}
}

// A section over several repositories asks each, and names each row's own
// repository -- Enter on the second repository's row must open that one.
func TestASectionOverSeveralRepositoriesNamesEachRowsOwn(t *testing.T) {
	opts := dashOptions(t, mineSection)
	opts.Repos = demoOptions(t).Repos
	code := opts.Code.(*fakeCode)
	s := newSession(t, opts, 80, 24)
	if fmt.Sprint(code.sawRefs) != "[PROJ/repo-one PROJ/repo-two]" {
		t.Fatalf("Mine asked about %v, want both configured repositories", code.sawRefs)
	}
	sc := s.screen()
	if !sc.contains("[Mine (4)]") || !sc.contains("repo-two") {
		t.Fatalf("a section over two repositories does not name them:\n%s", sc)
	}
	s.press("j", "j", "enter")
	if got := s.m.current().Title; !strings.HasPrefix(got, "PROJ/repo-two") {
		t.Errorf("Enter on the second repository's row opened %q", got)
	}
}

// A wiki section's query is the spaces list's own rule for a space, and `antler
// cql`'s bare-words rule for a cql -- both narrow together.
func TestAWikiSectionSendsTheExistingCQLRule(t *testing.T) {
	for _, tc := range []struct {
		section config.WikiSection
		want    string
	}{
		{config.WikiSection{Space: "ENG"}, `space = "ENG" ORDER BY lastmodified DESC`},
		{config.WikiSection{CQL: "release"}, `cql(release)`},
		{config.WikiSection{Space: "ENG", CQL: "release"}, `space = "ENG" AND (cql(release))`},
	} {
		w := &fakeWiki{}
		opts := dashOptions(t, config.Section{Title: "Pages", Role: config.RoleWiki, Wiki: tc.section})
		opts.Wiki = w
		opts.CQL = func(q string) string { return "cql(" + q + ")" }
		newSession(t, opts, 80, 24)
		if len(w.gotQuery) != 1 || w.gotQuery[0].Raw != tc.want {
			t.Errorf("%+v sent %+v, want Raw %q", tc.section, w.gotQuery, tc.want)
		}
	}
	// Neither is nothing to search, and says so on its own tab.
	opts := dashOptions(t, config.Section{Title: "Pages", Role: config.RoleWiki})
	w := &fakeWiki{}
	opts.Wiki = w
	s := newSession(t, opts, 80, 24)
	if len(w.gotQuery) != 0 || !s.screen().contains(`"Pages" states neither`) {
		t.Errorf("a wiki section stating nothing sent %+v and showed:\n%s", w.gotQuery, s.screen())
	}
}

// An issues section searches at the issue lists' own size unless it states
// one, and at its own when it does.
func TestAnIssuesSectionSearchesAtItsOwnLimit(t *testing.T) {
	limited := config.Section{Title: "Few", Role: config.RoleIssues, Limit: 5, Issues: config.IssuesSection{Mine: true}}
	opts := dashOptions(t, assignedSection, limited)
	issues := opts.Issues.(*fakeIssues)
	s := newSession(t, opts, 80, 24)
	s.press("l") // Few is fetched when first shown
	if fmt.Sprint(issues.gotLimit) != fmt.Sprint([]int{jiraSearchLimit, 5}) {
		t.Errorf("the sections searched with limits %v, want [%d 5]", issues.gotLimit, jiraSearchLimit)
	}
}

// o and Y on a dashboard row reach the pull request's own URL, which the row
// carries -- a sectionPR is not a forge.PullRequest, and a switch that only
// knew the latter would say "nothing to open here".
func TestOAndYOnADashboardRowUseThePullRequestsURL(t *testing.T) {
	opts := dashOptions(t, mineSection)
	var opened, copied string
	opts.openFn = func(u string) error { opened = u; return nil }
	opts.copyFn = func(text string) (string, error) { copied = text; return "pbcopy", nil }
	s := newSession(t, opts, 80, 24)
	s.press("o", "Y")
	const want = "https://code.invalid/PROJ/repo-one/pull-requests/823"
	if opened != want || copied != want {
		t.Errorf("o opened %q and Y copied %q, want both %q", opened, copied, want)
	}
}

// A write key on a dashboard row hands over the command for THAT row's
// repository, not the configured one.
func TestAWriteHintOnADashboardRowNamesTheRowsRepository(t *testing.T) {
	named := config.Section{Title: "Other", Role: config.RoleCode, Code: config.CodeSection{Repos: []string{"repo-three"}}}
	s := newSession(t, dashOptions(t, named), 80, 24)
	s.press("v")
	if want := "antler pr approve 823 --repo PROJ/repo-three"; !strings.Contains(s.m.status, want) {
		t.Errorf("v on a dashboard row said %q, want it to hand over %q", s.m.status, want)
	}
}

// A pull-request write sweeps every dashboard code section, whose lists cross
// repositories and so match no one repository's prefix -- and leaves issue
// sections alone.
func TestAPRWriteForgetsEveryCodeSectionAndNoIssueSection(t *testing.T) {
	s := newSession(t, dashOptions(t, mineSection, reviewSection, assignedSection), 80, 24)
	s.press("l", "l") // Review and Assigned are fetched when first shown
	s.m.invalidate(writeSpec{Action: "approve", Repo: forge.ParseRepoRef("PROJ/repo-one"), ID: "823"})
	for _, sec := range []config.Section{mineSection, reviewSection} {
		if _, _, ok := s.m.cache.get(sectionKey(sec)); ok {
			t.Errorf("%q is still cached after an approve; its count would be the old one", sec.Title)
		}
	}
	if _, _, ok := s.m.cache.get(sectionKey(assignedSection)); !ok {
		t.Error("an approve forgot an issues section it cannot have changed")
	}
}

// R refreshes every section, not only the one on show.
func TestRefreshAllRefetchesEverySection(t *testing.T) {
	opts := dashOptions(t, mineSection, assignedSection)
	issues := opts.Issues.(*fakeIssues)
	s := newSession(t, opts, 80, 24)
	s.press("l") // Assigned is fetched when first shown, and so refreshed by R
	before := len(issues.gotQuery)
	s.press("R")
	if len(issues.gotQuery) != before+1 {
		t.Errorf("R sent %d issue searches, want 1 more for the section behind another tab", len(issues.gotQuery)-before)
	}
	if tabs := s.screen().row(0); strings.Contains(tabs, notFetched) {
		t.Errorf("after R a tab still reads not-fetched: %q", tabs)
	}
}

// A 429 on a section behind another tab heals through its own load: reload
// only refetches the screen on show, so without sectionLoadFor it would sit at
// "…" until visited.
func TestAThrottledSectionBehindAnotherTabHealsItself(t *testing.T) {
	opts := dashOptions(t, mineSection, assignedSection)
	issues := &fakeIssues{err: &transport.StatusError{Code: 429, RetryAfter: time.Millisecond}}
	opts.Issues = issues
	// The tick is held, so the heal happens when this test says and not when
	// the harness gets round to it.
	k := sectionKey(assignedSection)
	heals := 0
	// The tab's first answer is held until the tab has been left, so the
	// 429 lands BEHIND another tab; the heal's tick is held too, so it
	// happens when this test says.
	s := newSessionHolding(t, opts, 80, 24, func(msg tea.Msg) bool {
		if _, tick := msg.(throttleRetryMsg); tick {
			heals++
			return true
		}
		return holdKey(k)(msg)
	})
	s.press("l", "h")
	if len(issues.gotQuery) != 1 {
		t.Fatalf("showing the tab sent %d issue searches, want 1", len(issues.gotQuery))
	}
	s.send(loadedMsg{key: k, err: &transport.StatusError{Code: 429, RetryAfter: time.Millisecond}})
	if heals != 1 || s.m.throttleTries[k] != 1 {
		t.Fatalf("a 429 behind another tab scheduled %d heals with tries=%d, want 1 and 1", heals, s.m.throttleTries[k])
	}
	issues.err = nil
	issues.issues = []tracker.Issue{issueFor("PROJ-9", "Healed", "Open", "", "")}
	s.hold = nil
	s.send(throttleRetryMsg{key: sectionKey(assignedSection)})
	if len(issues.gotQuery) != 2 {
		t.Errorf("the self-heal sent %d searches in all, want the section re-asked for once", len(issues.gotQuery))
	}
	if tabs := s.screen().row(0); !strings.Contains(tabs, "Assigned to me (1)") {
		t.Errorf("the healed section's tab reads %q", tabs)
	}
	if s.m.err != nil {
		t.Errorf("a throttle behind another tab reached the banner: %v", s.m.err)
	}
}

// The self-heal's re-ask is in flight like any other load: visiting the tab
// before it lands must not send a third search.
func TestASelfHealInFlightIsNotAskedForTwice(t *testing.T) {
	opts := dashOptions(t, mineSection, assignedSection)
	issues := &fakeIssues{err: &transport.StatusError{Code: 429, RetryAfter: time.Millisecond}}
	opts.Issues = issues
	k := sectionKey(assignedSection)
	s := newSessionHolding(t, opts, 80, 24, func(msg tea.Msg) bool {
		_, tick := msg.(throttleRetryMsg)
		return tick
	})
	s.press("l", "h") // first shown: the 429 comes, then back behind Mine
	// The heal goes out and its answer is held, so it is still in flight.
	s.hold = holdKey(k)
	s.send(throttleRetryMsg{key: k})
	s.press("l")
	if len(issues.gotQuery) != 2 {
		t.Errorf("sent %d searches, want 2: the first visit and the heal, and none for visiting the tab", len(issues.gotQuery))
	}
}

// The modal swallows every message while it is open, loads included. A load
// it swallowed must stay askable-for: were it left marked in flight, its tab
// would read "…" for the rest of the session, and r would do nothing.
func TestALoadTheModalSwallowedIsAskedForAgain(t *testing.T) {
	opts := dashOptions(t, mineSection, assignedSection)
	issues := opts.Issues.(*fakeIssues)
	k := sectionKey(assignedSection)
	var held []tea.Msg
	s := newSessionHolding(t, opts, 80, 24, func(msg tea.Msg) bool {
		if l, ok := msg.(loadedMsg); ok && l.key == k {
			held = append(held, msg)
			return true
		}
		return false
	})
	s.press("l", "h") // first shown: its load goes out and is held
	if len(held) != 1 {
		t.Fatalf("held %d results for the issues section, want its one first-visit load", len(held))
	}
	s.hold = nil
	s.m.modal = &modal{}
	s.send(held[0]) // lands while a write is being confirmed
	s.m.modal = nil
	before := len(issues.gotQuery)
	s.press("l")
	if len(issues.gotQuery) != before+1 {
		t.Errorf("visiting the tab sent %d searches, want 1: the load the modal swallowed is still marked in flight",
			len(issues.gotQuery)-before)
	}
	if tabs := s.screen().row(0); !strings.Contains(tabs, "[Assigned to me (2)]") {
		t.Errorf("the tab reads %q after it was asked for again", tabs)
	}
}

// The dashboard advances no seen mark. A list says a thing moved and opening
// it says you read it -- TestRenderingAListDoesNotAdvanceAnyMark holds the
// CLI's lists to that -- and a dashboard that marked what it drew would empty
// `antler log` for good each time a tab was first shown or refetched. It holds structurally: nothing in this package can reach the marks,
// because nothing in it imports the package that keeps them. That is the
// claim, so it is what is checked.
func TestTheTUICannotAdvanceASeenMark(t *testing.T) {
	files := 0
	forEachProductionFile(t, func(path string, file *ast.File) {
		files++
		for _, imp := range file.Imports {
			if strings.Trim(imp.Path.Value, `"`) == "github.com/bppdddqqqq/antler/internal/state" {
				t.Errorf("%s imports internal/state; a screen that can reach the seen marks can advance them, "+
					"and the dashboard fetches a tab the first time it is shown and again on the timer", path)
			}
		}
	})
	if files == 0 {
		t.Fatal("no production file was read, so this check asserts nothing")
	}
}

// --read-only holds on the dashboard exactly as on every other screen: a write
// key on a section's row prints the command and opens nothing.
func TestReadOnlyHoldsOnTheDashboard(t *testing.T) {
	opts := dashOptions(t, assignedSection)
	opts.ReadOnly = true
	built := 0
	opts.NewIssueWriter = func(bool) (IssueWriter, *bytes.Buffer, error) {
		built++
		return nil, nil, errTest
	}
	s := newSession(t, opts, 80, 24)
	s.press("a")
	if s.m.modal != nil || built != 0 {
		t.Fatalf("a under --read-only on the dashboard opened the modal (%v) or built %d writer(s)", s.m.modal != nil, built)
	}
	if want := "read-only:  antler issue assign PROJ-100 --me"; s.m.status != want {
		t.Errorf("the status line said %q, want %q", s.m.status, want)
	}
}

// The tab bar keeps the ACTIVE tab on screen when there is not room for all
// of them: cutting from the right would hide the one just switched to.
func TestANarrowTabBarKeepsTheActiveTabInView(t *testing.T) {
	long := []config.Section{
		{Title: "A rather long first section", Role: config.RoleCode, Code: config.CodeSection{State: "open"}},
		{Title: "Another rather long one", Role: config.RoleCode, Code: config.CodeSection{State: "merged"}},
		{Title: "The last", Role: config.RoleCode, Code: config.CodeSection{State: "all"}},
	}
	s := newSession(t, dashOptions(t, long...), 40, 12)
	s.press("l", "l")
	tabs := s.screen().row(0)
	if !strings.Contains(tabs, "[The last") || !strings.HasPrefix(tabs, "‹") {
		t.Errorf("at 40 columns on the last tab the row is %q, want the active tab in view and a ‹ for the rest", tabs)
	}
	s.assertFrame(t)
}

// G-P2: tabs past the right edge were cut mid-word with nothing to say more
// were there ("Another rath"). A tab is now shown whole or not at all, and a
// › says some are hidden on that side, as a ‹ does on the left; switching
// scrolls the row so the active one stays in view.
//
// Regenerate with: go test ./internal/tui/ -run TestTabsAreShownWholeWithAMarkerWhereSomeAreHidden -update
func TestTabsAreShownWholeWithAMarkerWhereSomeAreHidden(t *testing.T) {
	long := []config.Section{
		{Title: "A rather long first section", Role: config.RoleCode, Code: config.CodeSection{State: "open"}},
		{Title: "Another rather long one", Role: config.RoleCode, Code: config.CodeSection{State: "merged"}},
		{Title: "The last", Role: config.RoleCode, Code: config.CodeSection{State: "all"}},
	}
	s := newSession(t, dashOptions(t, long...), 40, 12)
	tabs := strings.TrimRight(s.screen().row(0), " ")
	if !strings.HasPrefix(tabs, " [A rather long first section") || !strings.HasSuffix(tabs, "›") {
		t.Fatalf("on the first tab the row is %q, want it whole and a › for the hidden ones", tabs)
	}
	if strings.Contains(tabs, "Another") {
		t.Fatalf("a tab that does not fit is drawn cut: %q", tabs)
	}
	s.press("l")
	tabs = strings.TrimRight(s.screen().row(0), " ")
	if !strings.HasPrefix(tabs, "‹") || !strings.Contains(tabs, "[Another rather long one") || !strings.HasSuffix(tabs, "›") {
		t.Fatalf("on the middle tab the row is %q, want ‹, the tab whole, and ›", tabs)
	}
	s.assertFrame(t)
	s.screen().assertMatchesGolden(t, "tabs-hidden-both-sides")
}

// A tab that has never been fetched reads "…", not "--", which read as a
// dash or a flag rather than as "not here yet" (G-P2).
func TestATabNotFetchedYetReadsAnEllipsis(t *testing.T) {
	s := newSession(t, dashOptions(t, mineSection, reviewSection), 80, 24)
	if tabs := s.screen().row(0); !strings.Contains(tabs, " Review … ") || strings.Contains(tabs, "--") {
		t.Fatalf("the tab row is %q, want the unfetched tab to read …", tabs)
	}
}

// The tab row is one more row the frame has to count, at every size and under
// every overlay: the error banner, a prompt, the help. assertFrame's second
// half is what fails when listHeight forgets it -- the frame keeps its shape
// and loses the status bar off the bottom instead.
func TestTheDashboardIsTheTerminalsShapeAtEverySize(t *testing.T) {
	failingActive := config.Section{Title: "Pages", Role: config.RoleWiki} // states nothing, so it fails
	for _, size := range []struct{ w, h int }{{80, 24}, {40, 12}, {200, 60}, {60, 15}, {120, 30}, {50, 16}} {
		for _, walk := range []struct {
			name     string
			sections []config.Section
			keys     []string
		}{
			{"the landing tab", []config.Section{mineSection, reviewSection, assignedSection}, nil},
			{"the next tab", []config.Section{mineSection, reviewSection, assignedSection}, []string{"l"}},
			{"an issues tab", []config.Section{mineSection, assignedSection}, []string{"l"}},
			{"the help", []config.Section{mineSection}, []string{"?"}},
			{"a prompt", []config.Section{mineSection}, []string{"/"}},
			{"the error banner", []config.Section{failingActive, mineSection}, nil},
			{"back from a pull request", []config.Section{mineSection}, []string{"enter", "esc"}},
		} {
			t.Run(fmt.Sprintf("%dx%d %s", size.w, size.h, walk.name), func(t *testing.T) {
				s := newSession(t, dashOptions(t, walk.sections...), size.w, size.h)
				s.press(walk.keys...)
				if !s.m.onDashboard() && walk.name != "the help" {
					t.Fatalf("the walk left the dashboard (%s); it grades nothing there", s.m.current().Name)
				}
				s.assertFrame(t)
				if lines := strings.Split(s.m.View(), "\n"); len(lines) != size.h {
					t.Errorf("View() splits into %d lines for a %d-row terminal", len(lines), size.h)
				}
			})
		}
	}
}

// ---------- the list pane's count ----------

// The list title counts what the list holds, as the tab bar does, never the
// rows drawn from it: a failed read's error row, an empty list's "no issues"
// row and the notifications' notes are rows, not things.
func TestTheListCountCountsEntitiesNotRows(t *testing.T) {
	m := newModel(Options{})
	k := scopedKey("", "jira", "mine")
	m.listKey = k
	m.list.Rows = []listRow{{Cells: []string{"x"}}}
	cases := []struct {
		name  string
		value any
		want  string
	}{
		{"a failed read", errTest, ""},
		{"an empty issue list", []tracker.Issue{}, "0"},
		{"notifications with only notes", NotificationReport{NoMarks: true, Notes: []string{"a", "b"}}, "0"},
		{"two pull requests", []forge.PullRequest{{ID: 1}, {ID: 2}}, "2"},
	}
	for _, c := range cases {
		m.cache.put(k, c.value)
		if got := m.listCount(); got != c.want {
			t.Errorf("%s: list count %q, want %q", c.name, got, c.want)
		}
	}
	m.cache.drop(k)
	if got := m.listCount(); got != "" {
		t.Errorf("a list still loading counts %q, want nothing", got)
	}
}

// mineSplitCode answers a filter naming AuthorMine with one pull request and
// any other with another, so two tabs that share a title can be told apart by
// the rows each shows.
type mineSplitCode struct{ *fakeCode }

func (c mineSplitCode) PRs(_ context.Context, _ forge.RepoRef, fil forge.PRFilter) ([]forge.PullRequest, error) {
	if fil.AuthorMine {
		return []forge.PullRequest{{ID: 901, Title: "Only mine row", State: "open"}}, nil
	}
	return []forge.PullRequest{{ID: 902, Title: "Only open row", State: "open"}}, nil
}

func TestTwoSectionsSharingATitleCacheApart(t *testing.T) {
	a := config.Section{Title: "repo-one", Role: config.RoleCode, Code: config.CodeSection{Repos: []string{"repo-one"}, State: "open"}}
	b := config.Section{Title: "repo-one", Role: config.RoleCode, Code: config.CodeSection{Mine: true}}
	c := a
	c.From = "other"
	ka, kb, kc := sectionKey(a), sectionKey(b), sectionKey(c)
	if ka.joined == kb.joined || ka.joined == kc.joined || kb.joined == kc.joined {
		t.Fatalf("keys collide: %v %v %v", ka, kb, kc)
	}
	a2 := a
	if sectionKey(a2).joined != ka.joined {
		t.Error("a copy of a section keys differently from the original")
	}
	if !strings.HasPrefix(ka.joined, key("section", string(config.RoleCode)).joined) {
		t.Errorf("key %v lost role as its second segment, so write sweeps would miss it", ka)
	}

	opts := dashOptions(t, a, b)
	opts.Code = mineSplitCode{opts.Code.(*fakeCode)}
	s := newSession(t, opts, 120, 30)
	if sc := s.screen(); !sc.contains("Only open row") || sc.contains("Only mine row") {
		t.Errorf("tab 0 shows the wrong rows:\n%s", sc)
	}
	s.press("l")
	if sc := s.screen(); !sc.contains("Only mine row") || sc.contains("Only open row") {
		t.Errorf("tab 1 shows the wrong rows:\n%s", sc)
	}
}

func TestBoardNotesAreUnderHelpAndNotOnTheTabRow(t *testing.T) {
	const note = `note: tui.hide names "Nope", which is no tab on this board.`
	opts := dashOptions(t, mineSection)
	opts.BoardNotes = []string{note}
	s := newSession(t, opts, 140, 30)
	if tabs := s.screen().row(0); strings.Contains(tabs, "Nope") {
		t.Errorf("the tab row %q carries a board note", tabs)
	}
	s.press("?")
	if sc := s.screen(); !sc.contains("Board notes:") || !sc.contains("which is no tab on this board") {
		t.Errorf("? does not carry the board note:\n%s", sc)
	}
}

func TestBoardNotesCountOnTheLandingMenuStatus(t *testing.T) {
	opts := dashOptions(t)
	opts.Dropped = []DroppedSection{{Title: "Mine", Note: "note: dropped"}}
	opts.BoardNotes = []string{"note: one", "note: two"}
	s := newSession(t, opts, 100, 30)
	if last := s.screen().row(29); !strings.Contains(last, "Mine not shown +2 notes -- ? says why") {
		t.Errorf("the status line %q does not count the notes", last)
	}
	s.press("?")
	if sc := s.screen(); !sc.contains("Board notes:") || !sc.contains("note: two") {
		t.Errorf("? on the landing menu lacks the board notes:\n%s", sc)
	}
}

// With tabs on show the board notes are counted on the tab row, as the dropped
// tabs are, so nothing under `?` goes unannounced; the notes themselves stay
// under `?`. A row with no room for the count goes without it rather than
// half of it.
func TestBoardNotesAreCountedOnTheTabRowWhenTheyFit(t *testing.T) {
	opts := dashOptions(t, mineSection)
	opts.BoardNotes = []string{"note: one", "note: two"}
	s := newSession(t, opts, 140, 30)
	if tabs := s.screen().row(0); !strings.Contains(tabs, "+2 notes (?)") || strings.Contains(tabs, "note: one") {
		t.Errorf("the tab row %q does not count the board notes", tabs)
	}
	opts.Dropped = []DroppedSection{{Title: "Review", Note: "note: dropped"}}
	s = newSession(t, opts, 140, 30)
	tabs := s.screen().row(0)
	if !strings.Contains(tabs, "not shown: Review (? says why)") || !strings.Contains(tabs, "+2 notes (?)") {
		t.Errorf("the tab row %q does not carry both the dropped tab and the notes count", tabs)
	}
	if strings.Index(tabs, "not shown") > strings.Index(tabs, "+2 notes") {
		t.Errorf("the notes count comes before the dropped tab on %q", tabs)
	}
	narrow := dashOptions(t, mineSection)
	narrow.BoardNotes = opts.BoardNotes
	s = newSession(t, narrow, 22, 30)
	if tabs := s.screen().row(0); strings.Contains(tabs, "+") || strings.Contains(tabs, "note") {
		t.Errorf("a row with no room for the count carries part of it: %q", tabs)
	}
}
