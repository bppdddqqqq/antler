package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// The Overview's loading (Plan 3, Task 1): two seams per organisation, one
// key each, asked for when the tab is shown and refetched, healed and kept out
// of the banner exactly as any shown tab's key is. Nothing here draws a
// widget; that is Task 2's.

// ovSeams counts every call of the two Overview seams, per organisation, and
// answers each with what the test set for it.
type ovSeams struct {
	needs, work map[string]int
	needsRep    map[string]NotificationReport
	workRep     map[string]OverviewWork
	// workErr is answered in turn, one per call, before workRep is.
	workErr map[string][]error
}

func (s *ovSeams) needsFor(org string) func(context.Context) (NotificationReport, error) {
	return func(context.Context) (NotificationReport, error) {
		s.needs[org]++
		return s.needsRep[org], nil
	}
}

func (s *ovSeams) workFor(org string) func(context.Context) (OverviewWork, error) {
	return func(context.Context) (OverviewWork, error) {
		s.work[org]++
		if errs := s.workErr[org]; len(errs) > 0 {
			s.workErr[org] = errs[1:]
			return OverviewWork{}, errs[0]
		}
		return s.workRep[org], nil
	}
}

// stubOverview fills both seams on the root and on a bound organisation,
// "public", with counting closures.
func stubOverview(opts *Options) *ovSeams {
	s := &ovSeams{needs: map[string]int{}, work: map[string]int{},
		needsRep: map[string]NotificationReport{}, workRep: map[string]OverviewWork{},
		workErr: map[string][]error{}}
	opts.OverviewNeeds, opts.OverviewWork = s.needsFor(""), s.workFor("")
	opts.Orgs = map[string]Options{"public": {OverviewNeeds: s.needsFor("public"), OverviewWork: s.workFor("public")}}
	return s
}

func overviewDash(t *testing.T) (Options, *ovSeams) {
	t.Helper()
	opts := dashOptions(t, OverviewSection(), mineSection)
	return opts, stubOverview(&opts)
}

func TestOnlyTheOverviewsReadsAreSentAtStart(t *testing.T) {
	opts, seams := overviewDash(t)
	code := opts.Code.(*fakeCode)
	newSession(t, opts, 80, 24)
	for _, org := range []string{"", "public"} {
		if seams.needs[org] != 1 || seams.work[org] != 1 {
			t.Errorf("organisation %q: needs called %d, work called %d at start, want 1 each", org, seams.needs[org], seams.work[org])
		}
	}
	if code.calls != 0 {
		t.Errorf("a tab never shown listed pull requests %d times at start", code.calls)
	}
}

func TestAnOverviewKeyInFlightIsNotAskedForTwice(t *testing.T) {
	opts, seams := overviewDash(t)
	s := newSessionHolding(t, opts, 80, 24, holdKey(overviewWorkKey("")))
	s.press("r")
	if seams.work[""] != 1 {
		t.Errorf("the work read still in flight was asked for %d times, want 1", seams.work[""])
	}
	if seams.needs[""] != 2 {
		t.Errorf("r asked for the landed needs key %d times in all, want 2", seams.needs[""])
	}
}

func TestRefreshOnTheOverviewDropsEveryOrganisationsKeysAndTheirBudgets(t *testing.T) {
	opts, seams := overviewDash(t)
	s := newSession(t, opts, 80, 24)
	s.m.throttleTries[overviewNeedsKey("public")] = 1
	s.press("r")
	for _, org := range []string{"", "public"} {
		if seams.needs[org] != 2 || seams.work[org] != 2 {
			t.Errorf("organisation %q after r: needs %d, work %d, want 2 each", org, seams.needs[org], seams.work[org])
		}
	}
	if _, ok := s.m.throttleTries[overviewNeedsKey("public")]; ok {
		t.Error("r left the Overview key's self-heal budget spent")
	}
}

func TestATickRefetchesTheOverviewAndDropsOnlyItsRunningBuilds(t *testing.T) {
	opts, seams := overviewDash(t)
	seams.workRep[""] = OverviewWork{Builds: []OverviewBuild{
		{CIBuild: CIBuild{Build: ciRunning, Status: "running"}, Subject: "PR #812"},
		{CIBuild: CIBuild{Build: ciFailed, Status: "failure"}, Subject: "master"},
	}}
	s := newSession(t, opts, 80, 24)
	s.m.cache.put(ciBuildKey("", ciRunning), CIBuildView{Running: true, Text: "running"})
	s.m.cache.put(ciBuildKey("", ciFailed), CIBuildView{Text: "failure"})
	s.send(refetchTickMsg{})
	if _, _, ok := s.m.cache.get(ciBuildKey("", ciRunning)); ok {
		t.Error("the tick left the running build's detail cached")
	}
	if _, _, ok := s.m.cache.get(ciBuildKey("", ciFailed)); !ok {
		t.Error("the tick dropped a finished build's detail, which cannot change")
	}
	for _, org := range []string{"", "public"} {
		if seams.needs[org] != 2 || seams.work[org] != 2 {
			t.Errorf("organisation %q after a tick: needs %d, work %d, want 2 each", org, seams.needs[org], seams.work[org])
		}
	}
}

func TestAFailingOverviewKeyRaisesNoBanner(t *testing.T) {
	opts, seams := overviewDash(t)
	// A refused credential, which is host-wide: on any other key it would
	// raise the banner whatever screen is on show.
	refused := &transport.StatusError{Code: 401, Host: "host.invalid", Body: "no"}
	seams.workErr["public"] = []error{refused, refused, refused}
	s := newSession(t, opts, 80, 24)
	if s.m.err != nil {
		t.Errorf("a failing Overview key reached the banner: %v", s.m.err)
	}
	v, _, ok := s.m.cache.get(overviewWorkKey("public"))
	if _, failed := v.(error); !ok || !failed {
		t.Errorf("the failure is not cached under the key: %v (cached %v)", v, ok)
	}
}

func TestAThrottledOverviewKeyHealsThroughSectionLoadFor(t *testing.T) {
	opts, seams := overviewDash(t)
	seams.workErr[""] = []error{throttle429(time.Millisecond)}
	var heal *throttleRetryMsg
	s := newSessionHolding(t, opts, 80, 24, func(msg tea.Msg) bool {
		if h, ok := msg.(throttleRetryMsg); ok {
			heal = &h
			return true
		}
		return false
	})
	if heal == nil || heal.key != overviewWorkKey("") {
		t.Fatalf("a 429 on the Overview's work key scheduled %v, want a self-heal for it", heal)
	}
	// Off the Overview, so reload cannot be what re-asks it: only
	// sectionLoadFor knows the key.
	s.press("l")
	s.send(*heal)
	if seams.work[""] != 2 {
		t.Errorf("a throttled Overview key was asked %d times with no keypress on it, want 2", seams.work[""])
	}
	v, _, ok := s.m.cache.get(overviewWorkKey(""))
	if _, failed := v.(error); !ok || failed {
		t.Errorf("the healed key holds %v (cached %v), want the landed report", v, ok)
	}
}

func TestTheOverviewTabCountsWhatNeedsYou(t *testing.T) {
	opts, seams := overviewDash(t)
	seams.needsRep[""] = NotificationReport{Rows: []Notification{
		{IssueKey: "PROJ-1", Needs: "assigned"}, {IssueKey: "PROJ-2", Needs: "review"}, {IssueKey: "PROJ-3"},
	}}
	seams.needsRep["public"] = NotificationReport{Rows: []Notification{{IssueKey: "PROJ-4", Needs: "reply"}}}

	held := newSessionHolding(t, opts, 80, 24, func(msg tea.Msg) bool {
		l, ok := msg.(loadedMsg)
		return ok && (l.key == overviewNeedsKey("") || l.key == overviewNeedsKey("public"))
	})
	if tabs := held.screen().row(0); !strings.Contains(tabs, "[Overview …]") {
		t.Errorf("before any needs key landed the tab row reads %q, want [Overview …]", tabs)
	}

	opts, seams2 := overviewDash(t)
	seams2.needsRep = seams.needsRep
	s := newSession(t, opts, 80, 24)
	if tabs := s.screen().row(0); !strings.Contains(tabs, "[Overview (3)]") {
		t.Errorf("the tab row reads %q, want [Overview (3)]", tabs)
	}
}

func TestALandingOverviewDropsAStalerIssueDetail(t *testing.T) {
	opts, seams := overviewDash(t)
	s := newSession(t, opts, 80, 24)
	putIssueDetail(s.m, "", "PROJ-7")
	seams.workRep[""] = OverviewWork{Issues: []tracker.Issue{{Key: "PROJ-7", Updated: jiraTime(time.Now().Add(time.Minute))}}}
	s.press("r")
	if i, c := hasIssueDetail(s.m, "", "PROJ-7"); i || c {
		t.Errorf("PROJ-7's detail kept (issue=%v comments=%v) though the Overview says it changed since", i, c)
	}
}

// The work load seeds each PR's overview as a code section's load does, so
// Enter on a My PRs row costs nothing.
func TestTheWorkLoadSeedsEachPullRequest(t *testing.T) {
	opts, seams := overviewDash(t)
	repo := forge.ParseRepoRef("PROJ/repo-one")
	seams.workRep["public"] = OverviewWork{PRs: []OverviewPR{{Repo: repo, PR: forge.PullRequest{ID: 9, Title: "t"}}}}
	s := newSession(t, opts, 80, 24)
	if _, _, ok := s.m.cache.get(prKey("public", repo, "9")); !ok {
		t.Error("the work load did not seed its pull request's overview under its organisation")
	}
}

// The status line on the Overview follows its loads, though they land as
// background keys: "loading" while one is out, and not after.
func TestTheOverviewsStatusFollowsItsLoads(t *testing.T) {
	opts, _ := overviewDash(t)
	held := newSessionHolding(t, opts, 80, 24, holdKey(overviewWorkKey("public")))
	if held.m.status != "loading" {
		t.Errorf("with a load out the status reads %q, want loading", held.m.status)
	}
	s := newSession(t, opts, 80, 24)
	if s.m.status == "loading" {
		t.Error("every Overview key landed and the status still reads loading")
	}
	s.press("l", "h")
	if s.m.status == "loading" {
		t.Error("back on the Overview after a tab switch, the status reads loading over landed keys")
	}
}
