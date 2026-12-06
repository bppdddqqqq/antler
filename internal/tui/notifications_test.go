package tui

import (
	"bytes"
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// A notifications section (#127). What the report SAYS is internal/cli's and
// is graded there against `antler log` itself; what this package owes is drawing
// it, opening a row the way every other list opens it, and asking for the
// report no more often than a load needs.

var inboxSection = config.Section{Title: "Inbox", Role: config.RoleNotifications}

// notifReport is a report of every shape: a changed issue, a changed pull
// request, one waiting on others and one on you. The pull requests are the
// demo fake's own, so a row's overview renders from the seed.
func notifReport(t *testing.T, opts Options) NotificationReport {
	t.Helper()
	prs := opts.Code.(*fakeCode).prs
	repo := forge.ParseRepoRef("PROJ/repo-one")
	pr823, pr812 := prs[0], prs[1]
	return NotificationReport{Rows: []Notification{
		{Reason: "NEW", Label: "PROJ-100", Title: "The first ticket", Why: []string{"In Progress · 2h ago"}, IssueKey: "PROJ-100"},
		{Reason: "UPD", Label: "PR #823", Title: pr823.Title, Why: []string{"repo-one · 0/1 approved · 1d ago"}, Repo: repo, PR: &pr823},
		{Reason: "WAIT", Label: "PR #812", Title: pr812.Title, Why: []string{"reviewers · quiet 3d · never pinged"}, Repo: repo, PR: &pr812},
		{Reason: "YOU", Label: "PROJ-101", Title: "The second ticket", Why: []string{"quiet 2d"}, IssueKey: "PROJ-101"},
	}}
}

// notifOptions is a dashboard with a notifications section, whose reader
// counts its calls and returns rep.
func notifOptions(t *testing.T, rep func(Options) NotificationReport, sections ...config.Section) (Options, *int) {
	t.Helper()
	opts := dashOptions(t, sections...)
	calls := 0
	built := rep(opts)
	opts.Notifications = func(_ context.Context, limit int) (NotificationReport, error) {
		calls++
		return built, nil
	}
	return opts, &calls
}

// The goldens: the section on show with a pull request's overview beside it,
// a ledger with no marks yet, and a report with nothing in it -- the three
// things a person reading this tab has to be able to tell apart.
func TestTheNotificationsSectionLooksLikeThis(t *testing.T) {
	for _, tc := range []struct {
		golden string
		rep    func(*testing.T, Options) NotificationReport
		keys   []string
	}{
		{"notifications", notifReport, []string{"j"}},
		{"notifications-no-marks", func(t *testing.T, o Options) NotificationReport {
			r := notifReport(t, o)
			r.NoMarks = true
			for i := range r.Rows {
				r.Rows[i].Reason = "NEW"
			}
			r.Notes = []string{"skipping watched example-issues:GONE-1 (cannot read it)"}
			return r
		}, nil},
		{"notifications-empty", func(*testing.T, Options) NotificationReport { return NotificationReport{} }, nil},
	} {
		t.Run(tc.golden, func(t *testing.T) {
			opts, _ := notifOptions(t, func(o Options) NotificationReport { return tc.rep(t, o) }, inboxSection, mineSection)
			s := newSession(t, opts, 80, 24)
			s.press(tc.keys...)
			s.assertFrame(t)
			s.screen().assertMatchesGolden(t, tc.golden)
		})
	}
}

// The count is the entities, not the rows: the no-marks line and a note are
// rows too, and counting them would say something is waiting when nothing is.
func TestANotificationsTabCountsEntitiesNotRows(t *testing.T) {
	opts, _ := notifOptions(t, func(Options) NotificationReport {
		return NotificationReport{NoMarks: true, Notes: []string{"a note"}}
	}, inboxSection)
	s := newSession(t, opts, 80, 24)
	if tabs := s.screen().row(0); !strings.Contains(tabs, "[Inbox (0)]") {
		t.Errorf("the tab row reads %q, want Inbox (0)", tabs)
	}
}

// The TUI half of the no-mark rail. internal/cli's
// TestANotificationsSectionLeavesTheStateFileAlone shows one load writes
// nothing; this shows that drawing, scrolling, resting on a row and opening
// one ask for no further load -- so there is nothing else a visit could write
// with, and nothing in this package can reach the marks at all
// (TestTheTUICannotAdvanceASeenMark). A scroll that reloaded would at least
// double what the section costs a host on a three-requests-a-second budget.
//
// It also pins what "opening it behaves exactly as it does today" means: Enter
// lands on the same pull-request and issue screens every other list reaches,
// and a pull request's overview comes from the seed rather than a request.
func TestScrollingAndOpeningANotificationsSectionAsksForNothingMore(t *testing.T) {
	opts, calls := notifOptions(t, func(o Options) NotificationReport { return notifReport(t, o) }, inboxSection)
	code := opts.Code.(*fakeCode)
	s := newSession(t, opts, 80, 24)
	if *calls != 1 {
		t.Fatalf("the launch loaded the report %d times, want once", *calls)
	}
	// On PROJ-100: the issue's own detail, headed by why it is on this tab --
	// the Rows shape renderIssue produces, as the pull request below is too.
	if sc := s.screen(); !sc.contains("NEW · In Progress · 2h ago") || !sc.contains("What happened") {
		t.Errorf("resting on an issue row did not show its why above its description:\n%s", sc)
	}
	s.press("j", "j", "j", "k", "k")
	if got := s.m.current().Name; got != "dashboard" {
		t.Fatalf("scrolling left the dashboard for %q", got)
	}
	// On PR #823: its overview is on screen, from the seed.
	if sc := s.screen(); !sc.contains("feature/x → master") {
		t.Errorf("resting on a pull-request row did not show its overview:\n%s", sc)
	}
	if code.prCalls != 0 {
		t.Errorf("resting on a pull-request row asked for it %d times; the report's listing seeds it", code.prCalls)
	}
	s.press("enter")
	if got := s.m.current().Name; got != "pr" {
		t.Errorf("Enter on a pull-request row opened %q, want the pull-request screen", got)
	}
	s.press("esc", "k", "enter")
	if got := s.m.current().Name; got != "issue" {
		t.Errorf("Enter on an issue row opened %q, want the issue screen", got)
	}
	s.press("esc")
	if *calls != 1 {
		t.Errorf("scrolling and opening rows loaded the report %d times, want the launch's one", *calls)
	}
	// `r` is the one key that asks again, which is what it is for.
	s.press("r")
	if *calls != 2 {
		t.Errorf("r loaded the report %d times in all, want 2", *calls)
	}
}

// A row's payload is the one the same entity carries on every other list, so
// `o` opens its own URL with no arm of its own anywhere -- a pull request's
// from its model, an issue's through URLForIssue.
func TestANotificationRowOpensWhatItNames(t *testing.T) {
	opts, _ := notifOptions(t, func(o Options) NotificationReport { return notifReport(t, o) }, inboxSection)
	var opened []string
	opts.openFn = func(url string) error { opened = append(opened, url); return nil }
	opts.URLForIssue = func(key string) string { return "https://issues.invalid/" + key }
	s := newSession(t, opts, 80, 24)
	s.press("o", "j", "o")
	want := []string{"https://issues.invalid/PROJ-100", "https://code.invalid/PROJ/repo-one/pull-requests/823"}
	if strings.Join(opened, " ") != strings.Join(want, " ") {
		t.Errorf("o opened %q, want %q", opened, want)
	}
}

// A dashboard handed no reader says so on the tab rather than panicking or
// showing an empty list that reads as "nothing changed".
func TestANotificationsSectionWithNoReaderSaysSo(t *testing.T) {
	opts := dashOptions(t, inboxSection)
	s := newSession(t, opts, 80, 24)
	sc := s.screen()
	if !sc.contains("no notifications reader") {
		t.Errorf("a section with no reader does not say so:\n%s", sc)
	}
	if tabs := sc.row(0); !strings.Contains(tabs, "[Inbox (!)]") {
		t.Errorf("the tab row reads %q, want the failed count", tabs)
	}
}

// foreignReport is notifReport's rows, plus a pull request and an issue read
// from organisation "public". Its #823 shares the acting one's repository and
// id, with another title.
func foreignReport(t *testing.T, opts Options) NotificationReport {
	t.Helper()
	rep := notifReport(t, opts)
	theirs := forge.PullRequest{ID: 823, Title: "Theirs", State: "open", URL: "https://public.invalid/PROJ/repo-one/pull/823"}
	repo := forge.ParseRepoRef("PROJ/repo-one")
	rep.Rows = append(rep.Rows,
		Notification{Reason: "WAIT", Label: "public-github:PROJ/repo-one#823", Title: "Theirs",
			Why: []string{"public · quiet 3d"}, Org: "public", Repo: repo, PR: &theirs},
		Notification{Reason: "NEW", Label: "public-github:#7", Title: "Their issue",
			Why: []string{"public · 1h ago"}, Org: "public", IssueKey: "#7"})
	return rep
}

type foreignNotifs struct {
	opts           Options
	pubCode        *fakeCode
	pubIssues      *fakeIssues
	pubWriters     *[]*fakeIssueWriter
	rootIssueBuilt *int
}

// foreignNotifOptions is an Inbox dashboard over foreignReport. Public's
// options are set AFTER notifOptions returns, because its report builder is
// handed a copy of the options (pre-flight F9).
func foreignNotifOptions(t *testing.T) foreignNotifs {
	t.Helper()
	opts, _ := notifOptions(t, func(o Options) NotificationReport { return foreignReport(t, o) }, inboxSection)
	issue := tracker.Issue{Key: "#7", Summary: "Their issue", Status: "open"}
	f := foreignNotifs{pubCode: &fakeCode{me: "pubbot"}, pubIssues: &fakeIssues{issue: &issue},
		pubWriters: &[]*fakeIssueWriter{}, rootIssueBuilt: new(int)}
	opts.NewIssueWriter = func(dryRun bool) (IssueWriter, *bytes.Buffer, error) {
		*f.rootIssueBuilt++
		var b bytes.Buffer
		return &fakeIssueWriter{buf: &b, dryRun: dryRun}, &b, nil
	}
	repo := forge.ParseRepoRef("PROJ/repo-one")
	opts.Orgs = map[string]Options{"public": {Org: "public", Code: f.pubCode, Issues: f.pubIssues,
		Repo: repo, Repos: []forge.RepoRef{repo},
		NewIssueWriter: func(dryRun bool) (IssueWriter, *bytes.Buffer, error) {
			var b bytes.Buffer
			w := &fakeIssueWriter{buf: &b, dryRun: dryRun}
			*f.pubWriters = append(*f.pubWriters, w)
			return w, &b, nil
		}}}
	f.opts = opts
	return f
}

func isForeignPR(p any) bool    { v, ok := p.(sectionPR); return ok && v.Org == "public" }
func isActingPR(p any) bool     { v, ok := p.(sectionPR); return ok && v.Org == "" && v.PR.ID == 823 }
func isForeignIssue(p any) bool { v, ok := p.(issuePick); return ok && v.Org == "public" }

// Carry 3 (Phase 5), and review focus 3, the row half.
func TestAForeignNotificationRowIsSeededUnderItsOwnOrganisation(t *testing.T) {
	f := foreignNotifOptions(t)
	s := newSession(t, f.opts, 100, 30)
	repo := forge.ParseRepoRef("PROJ/repo-one")
	ours, _, ok1 := s.m.cache.get(prKey("", repo, "823"))
	theirs, _, ok2 := s.m.cache.get(prKey("public", repo, "823"))
	if !ok1 || !ok2 {
		t.Fatalf("seeds: ours %v, theirs %v", ok1, ok2)
	}
	if ours.(*forge.PullRequest).Title == theirs.(*forge.PullRequest).Title {
		t.Fatal("the two #823s were seeded as one")
	}
	s.cursorTo(isForeignPR)
	if f.pubCode.prCalls != 0 || !s.screen().contains("Theirs") {
		t.Fatalf("resting on the foreign row asked public %d times, or showed the wrong overview:\n%s",
			f.pubCode.prCalls, s.screen())
	}
}

func TestEnterOnAForeignNotificationRowOpensItThroughItsOrganisation(t *testing.T) {
	f := foreignNotifOptions(t)
	rootIssues := f.opts.Issues.(*fakeIssues)
	s := newSession(t, f.opts, 100, 30)
	s.cursorTo(isForeignIssue)
	before := len(rootIssues.gotPaths)
	s.press("enter")
	if cur := s.m.current(); cur == nil || cur.org != "public" {
		t.Fatalf("Enter opened %+v, want a screen of public's", cur)
	}
	if !slices.Contains(f.pubIssues.gotPaths, "#7") {
		t.Fatalf("public's tracker was not asked for #7: %v", f.pubIssues.gotPaths)
	}
	if slices.Contains(rootIssues.gotPaths[before:], "#7") {
		t.Fatal("the acting tracker was asked for public's #7")
	}
}

func TestAssigningAForeignNotificationIssueUsesItsOrganisationsWriter(t *testing.T) {
	f := foreignNotifOptions(t)
	s := newSession(t, f.opts, 100, 30)
	s.cursorTo(isForeignIssue)
	s.press("a", "y")
	if *f.rootIssueBuilt != 0 {
		t.Fatalf("the acting issue writer was built %d times for public's #7", *f.rootIssueBuilt)
	}
	var assigned []string
	for _, w := range *f.pubWriters {
		assigned = append(assigned, w.assigned...)
	}
	if !reflect.DeepEqual(assigned, []string{"#7"}) {
		t.Fatalf("public's writer assigned %v, want [#7]", assigned)
	}
}

func TestTheWhyOfAForeignRowIsItsOwn(t *testing.T) {
	f := foreignNotifOptions(t)
	s := newSession(t, f.opts, 100, 30)
	s.cursorTo(isActingPR)
	if sc := s.screen(); !sc.contains("repo-one · 0/1 approved · 1d ago") || sc.contains("public · quiet 3d") {
		t.Fatalf("the acting #823 shows another row's why:\n%s", sc)
	}
	s.cursorTo(isForeignPR)
	if sc := s.screen(); !sc.contains("public · quiet 3d") || sc.contains("repo-one · 0/1 approved") {
		t.Fatalf("public's #823 shows another row's why:\n%s", sc)
	}
}

// Carried from Task 4's review: the notifications section's own onAction
// stamps the ROW's organisation on the spec, so an assign on public's #7 is
// never a spec of the acting organisation's (which would assign the acting
// tracker's #7, if it had one).
func TestAssignOnAForeignNotificationRowStampsItsOrganisation(t *testing.T) {
	f := foreignNotifOptions(t)
	s := newSession(t, f.opts, 100, 30)
	s.cursorTo(isForeignIssue)
	cmd := s.m.current().onAction("assign", actionContext{Row: s.m.list.current()})
	if cmd == nil {
		t.Fatal("assign on public's #7 offered no write")
	}
	msg, ok := cmd().(beginWriteMsg)
	if !ok {
		t.Fatalf("assign on public's #7 answered %T, want a beginWriteMsg", cmd())
	}
	if msg.spec.Org != "public" || msg.spec.Key != "#7" {
		t.Fatalf("assign on public's #7 built %+v, want Org public, Key #7", msg.spec)
	}
}

// A notifications row of an organisation this TUI holds no Options for is
// refused on every path -- the detail, Enter and its writes -- and never
// answered through the acting organisation.
func TestANotificationRowOfAnOrganisationWithNoOptionsIsRefused(t *testing.T) {
	f := foreignNotifOptions(t)
	f.opts.Orgs = nil
	rootIssues := f.opts.Issues.(*fakeIssues)
	s := newSession(t, f.opts, 100, 30)
	before := len(rootIssues.gotPaths)
	s.cursorTo(isForeignIssue)
	if sc := s.screen(); !sc.contains("holds no adapters") {
		t.Fatalf("the detail of a row with no options does not say so:\n%s", sc)
	}
	if slices.Contains(rootIssues.gotPaths[before:], "#7") {
		t.Fatal("the acting tracker was asked for public's #7")
	}
	cur := s.m.current()
	row := s.m.list.current()
	for name, cmd := range map[string]func() any{
		"enter":  func() any { return cur.onEnter(row)() },
		"assign": func() any { return cur.onAction("assign", actionContext{Row: row})() },
	} {
		got := cmd()
		st, ok := got.(statusMsg)
		if !ok || !strings.Contains(st.text, "holds no adapters") {
			t.Errorf("%s on a row with no options answered %#v, want the noOrgOptions refusal", name, got)
		}
	}
	if *f.rootIssueBuilt != 0 {
		t.Fatalf("the acting issue writer was built %d times", *f.rootIssueBuilt)
	}
}

// Resting on a foreign issue row fills its detail from that organisation's
// tracker: the acting one is never asked for public's #7.
func TestRestingOnAForeignNotificationIssueAsksItsOrganisation(t *testing.T) {
	f := foreignNotifOptions(t)
	rootIssues := f.opts.Issues.(*fakeIssues)
	s := newSession(t, f.opts, 100, 30)
	s.cursorTo(isForeignIssue)
	if !slices.Contains(f.pubIssues.gotPaths, "#7") {
		t.Fatalf("public's tracker was not asked for #7: %v", f.pubIssues.gotPaths)
	}
	if slices.Contains(rootIssues.gotPaths, "#7") {
		t.Fatalf("the acting tracker was asked for public's #7: %v", rootIssues.gotPaths)
	}
	if sc := s.screen(); !sc.contains("NEW · public · 1h ago") {
		t.Fatalf("public's #7 does not show its own why:\n%s", sc)
	}
}

// Resting on public's #823 shows public's overview, from public's seed. The
// list column carries the row's own title whatever the detail does, so the
// check reads the detail's heading and the acting #823's branches.
func TestRestingOnAForeignNotificationPRShowsItsOwnOverview(t *testing.T) {
	f := foreignNotifOptions(t)
	s := newSession(t, f.opts, 100, 30)
	s.cursorTo(isForeignPR)
	if sc := s.screen(); !sc.contains("#823  Theirs") || sc.contains("feature/x -> master") {
		t.Fatalf("public's #823 shows another pull request's overview:\n%s", sc)
	}
}

// I on a notifications tab names nothing on the row, so it is the acting
// organisation's create, as I is on every other tab -- the primary takes
// every write no ref or --for names (D3). A on the same row is about the
// row, and stays the row's organisation's.
func TestCreateOnAForeignNotificationRowIsTheActingOrganisations(t *testing.T) {
	f := foreignNotifOptions(t)
	s := newSession(t, f.opts, 100, 30)
	s.cursorTo(isForeignIssue)
	cur, row := s.m.current(), s.m.list.current()

	var spec *writeSpec
	var run func(tea.Cmd)
	run = func(cmd tea.Cmd) {
		if cmd == nil {
			return
		}
		switch msg := cmd().(type) {
		case tea.BatchMsg:
			for _, c := range msg {
				run(c)
			}
		case needsTextMsg:
			got, err := msg.parse("Project: PROJ\n\nIt broke\n" + scissors + "\n")
			if err != nil || got == nil {
				t.Fatalf("the create template did not parse: %v", err)
			}
			spec = got
		}
	}
	run(cur.onAction("create-issue", actionContext{Row: row}))
	if spec == nil {
		t.Fatal("I on public's row offered no create")
	}
	if spec.Action != "create-issue" || spec.Org != "" {
		t.Fatalf("I on public's row built a create for Org %q, want the acting organisation's (\"\")", spec.Org)
	}

	msg, ok := cur.onAction("assign", actionContext{Row: row})().(beginWriteMsg)
	if !ok || msg.spec.Org != "public" {
		t.Fatalf("A on public's row built %+v, want Org public", msg.spec)
	}
}

// I is not about the row, so on public's row it is the acting organisation's
// in handleAction too, before any screen's onAction: the read-only hint names
// no --for, and a row whose organisation has no options does not refuse it.
// A on the same row is about the row and still names --for public.
func TestCreateIssueThroughTheKeyIgnoresTheRowsOrganisation(t *testing.T) {
	t.Run("read-only", func(t *testing.T) {
		f := foreignNotifOptions(t)
		f.opts.ReadOnly = true
		s := newSession(t, f.opts, 100, 30)
		s.cursorTo(isForeignIssue)
		s.press("I")
		if want := fmt.Sprintf(readOnlyHint, `antler issue create -s "..."`); s.m.status != want {
			t.Fatalf("I under --read-only said %q, want %q", s.m.status, want)
		}
		s.press("a")
		if want := fmt.Sprintf(readOnlyHint, "antler issue assign #7 --me --for public"); s.m.status != want {
			t.Fatalf("a under --read-only said %q, want %q", s.m.status, want)
		}
	})
	t.Run("no options for the row", func(t *testing.T) {
		f := foreignNotifOptions(t)
		f.opts.Orgs = nil
		s := newSession(t, f.opts, 100, 30)
		s.cursorTo(isForeignIssue)
		s.press("I")
		if refusal := fmt.Sprintf(noOrgOptions, "public", "public"); s.m.status == refusal {
			t.Fatalf("I was refused for the row's organisation: %q", s.m.status)
		}
		s.press("a")
		if refusal := fmt.Sprintf(noOrgOptions, "public", "public"); s.m.status != refusal {
			t.Fatalf("a on a row with no options said %q, want the refusal", s.m.status)
		}
	})
}

// y and o on public's notification pull request hand over public's: the
// command narrowed with --for public, and public's own URL.
func TestYankAndOpenOnAForeignNotificationPRAreItsOrganisations(t *testing.T) {
	f := foreignNotifOptions(t)
	var opened, copied []string
	f.opts.openFn = func(u string) error { opened = append(opened, u); return nil }
	f.opts.copyFn = func(c string) (string, error) { copied = append(copied, c); return "pbcopy", nil }
	s := newSession(t, f.opts, 100, 30)
	s.cursorTo(isForeignPR)
	s.press("v", "y", "o")
	cmd := "antler pr approve 823 --repo PROJ/repo-one --for public"
	if !slices.Equal(copied, []string{cmd}) {
		t.Fatalf("y copied %q, want %q", copied, cmd)
	}
	if want := "https://public.invalid/PROJ/repo-one/pull/823"; !slices.Equal(opened, []string{want}) {
		t.Fatalf("o opened %q, want %q", opened, want)
	}
}
