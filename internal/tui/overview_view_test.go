package tui

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bppdddqqqq/antler/internal/ci"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// The Overview's drawing (Plan 3, Task 2): four framed widgets, pure functions
// of the cache, laid out 2x2 from overviewGridMinWidth columns and stacked
// below it, every frame exactly the terminal's shape.

// ovNow is the Overview tests' clock: the cache's "now", and what every
// fixture's age is measured from.
var ovNow = time.Date(2026, 11, 12, 12, 0, 0, 0, time.UTC)

func ovNeedsReport() NotificationReport {
	repo := forge.ParseRepoRef("PROJ/repo-one")
	return NotificationReport{Rows: []Notification{
		{Reason: "YOU", Label: "repo-one#823", Title: "Add the overview", Repo: repo,
			PR: &forge.PullRequest{ID: 823, Title: "Add the overview"}, Needs: "review", Since: ovNow.Add(-2 * time.Hour)},
		{Reason: "UPD", Label: "repo-one#812", Title: "Fix the frame", Repo: repo,
			PR: &forge.PullRequest{ID: 812, Title: "Fix the frame"}, Needs: "reply", Since: ovNow.Add(-5 * time.Minute)},
		{Reason: "NEW", Label: "PROJ-7", Title: "Login times out", IssueKey: "PROJ-7", Needs: "assigned",
			Since: ovNow.Add(-30 * time.Minute)},
		// Listed by the scan, but it needs nothing: never a widget row.
		{Reason: "WAIT", Label: "PROJ-8", Title: "Waiting on someone", IssueKey: "PROJ-8"},
	}}
}

func ovWorkReport() OverviewWork {
	repo := forge.ParseRepoRef("PROJ/repo-one")
	return OverviewWork{
		PRs: []OverviewPR{
			{Repo: repo, PR: forge.PullRequest{ID: 823, Title: "Add the overview"}, Approvals: "1/2 ✓", CI: "failed"},
			{Repo: repo, PR: forge.PullRequest{ID: 812, Title: "Fix the frame"}, CI: "running"},
		},
		Issues: []tracker.Issue{
			{Key: "PROJ-1", Summary: "Write the spec", Status: "To Do"},
			{Key: "PROJ-2", Summary: "Draw the grid", Status: "To Do"},
			{Key: "PROJ-3", Summary: "Load the seams", Status: "In Progress"},
			{Key: "PROJ-4", Summary: "Count the rows", Status: "In Progress"},
			{Key: "PROJ-5", Summary: "Colour the counts", Status: "In Progress"},
		},
		Builds: []OverviewBuild{
			{CIBuild: CIBuild{Build: ci.Build{Job: ci.JobPath{"app", "PR-823"}, Number: 7, Result: "failure",
				Started: ovNow.Add(-time.Hour)}, Status: "failure"}, Subject: "PR #823"},
			{CIBuild: CIBuild{Build: ci.Build{Job: ci.JobPath{"app", "main"}, Number: 41, Result: "success",
				Started: ovNow.Add(-3 * time.Hour)}, Status: "success"}, Subject: "main"},
		},
	}
}

// overviewOptions is dashOptions with the Overview as tab 0, both seams
// answering the fixed reports above, and a CI role filled.
func overviewOptions(t *testing.T) Options {
	t.Helper()
	opts := dashOptions(t, OverviewSection(), mineSection)
	opts.ProjectName = "PROJ"
	opts.OverviewNeeds = func(context.Context) (NotificationReport, error) { return ovNeedsReport(), nil }
	opts.OverviewWork = func(context.Context) (OverviewWork, error) { return ovWorkReport(), nil }
	opts.CIBuilds = func(context.Context, int) ([]CIBuild, error) { return nil, nil }
	return opts
}

// ovSession is a session on the Overview with the cache's clock held at
// ovNow from the start, so every key lands "just now" and every age in the
// fixtures is measured from the same instant (ciClockSession's pattern).
func ovSession(t *testing.T, opts Options, width, height int) *session {
	t.Helper()
	s, _ := ovClockSession(t, opts, width, height)
	return s
}

func ovClockSession(t *testing.T, opts Options, width, height int) (*session, *time.Time) {
	t.Helper()
	t.Setenv("NO_COLOR", "1")
	if opts.selectDebounce == 0 {
		opts.selectDebounce = time.Nanosecond
	}
	opts.ciRedrawEvery = time.Nanosecond
	now := ovNow
	m := newModel(opts)
	m.cache.clock = func() time.Time { return now }
	s := &session{t: t, m: m, width: width, height: height}
	s.run(s.m.initCmd)
	s.send(tea.WindowSizeMsg{Width: width, Height: height})
	return s, &now
}

// withPublic binds a second organisation, "public", with its own reports.
func withPublic(opts *Options, needs NotificationReport, work OverviewWork, workErr error) {
	opts.Orgs = map[string]Options{"public": {
		Code:          &fakeCode{},
		Issues:        &fakeIssues{},
		CIBuilds:      opts.CIBuilds,
		OverviewNeeds: func(context.Context) (NotificationReport, error) { return needs, nil },
		OverviewWork: func(context.Context) (OverviewWork, error) {
			if workErr != nil {
				return OverviewWork{}, workErr
			}
			return work, nil
		},
	}}
}

// rowIndex is the first row of sc holding text, or -1.
func rowIndex(sc screenshot, text string) int {
	for i, r := range sc {
		if strings.Contains(r, text) {
			return i
		}
	}
	return -1
}

func TestTheOverviewLooksLikeThis(t *testing.T) {
	for _, tc := range []struct {
		golden string
		w, h   int
	}{
		{"overview-60x16", 60, 16},
		{"overview-110x30", 110, 30},
		{"overview-160x45", 160, 45},
		{"overview-stack-100x30", 100, 30},
	} {
		t.Run(tc.golden, func(t *testing.T) {
			s := ovSession(t, overviewOptions(t), tc.w, tc.h)
			sc := s.screen()
			sc.assertWellFormed(t, tc.w, tc.h)
			s.assertFrame(t)
			sc.assertMatchesGolden(t, tc.golden)
		})
	}

	sc := ovSession(t, overviewOptions(t), 110, 30).screen()
	if a, b := rowIndex(sc, "Needs you"), rowIndex(sc, "My PRs"); a < 0 || a != b {
		t.Errorf("at 110 columns Needs you is on row %d and My PRs on row %d, want one grid row\n%s", a, b, sc)
	}
	sc = ovSession(t, overviewOptions(t), 100, 30).screen()
	if a, b := rowIndex(sc, "Needs you"), rowIndex(sc, "My PRs"); a < 0 || b < 0 || a == b {
		t.Errorf("at 100 columns Needs you is on row %d and My PRs on row %d, want them stacked\n%s", a, b, sc)
	}
}

func TestAWidgetsTitleEdgeCarriesItsCount(t *testing.T) {
	sc := ovSession(t, overviewOptions(t), 110, 30).screen()
	for _, want := range []string{"Needs you 3 ", "My PRs 2 ", "My issues 5 ", "CI 2 "} {
		if !sc.contains(want) {
			t.Errorf("no title edge reads %q\n%s", want, sc)
		}
	}
}

func TestARoleNotFilledGivesNoWidgetAndTheGridClosesUp(t *testing.T) {
	opts := overviewOptions(t)
	opts.CIBuilds = nil
	if k := overviewKinds(opts); len(k) != 3 {
		t.Fatalf("overviewKinds with no CI role is %v, want three kinds", k)
	}
	s := ovSession(t, opts, 110, 30)
	sc := s.screen()
	sc.assertWellFormed(t, 110, 30)
	if sc.contains("─ CI ") || sc.contains("━ CI ") {
		t.Errorf("a CI widget is drawn with no CI role\n%s", sc)
	}
	if r := rowWith(sc, "#823"); strings.Contains(r, "failed") {
		t.Errorf("My PRs' row carries a CI cell with no CI role: %q", r)
	}
	if r := rowWith(sc, "#812"); strings.Contains(r, "running") {
		t.Errorf("My PRs' row carries a CI cell with no CI role: %q", r)
	}
	// Three widgets at 110: the third spans the width, alone on its grid row.
	issues := rowIndex(sc, "My issues")
	if issues < 0 {
		t.Fatalf("no My issues widget\n%s", sc)
	}
	row := sc.row(issues)
	if !strings.HasPrefix(row, "╭─ My issues") || !strings.HasSuffix(row, "╮") || strings.Count(row, "╮") != 1 {
		t.Errorf("My issues' title edge is %q, want one frame spanning the width", row)
	}
}

func TestARowThatDoesNotFitBecomesPlusNMore(t *testing.T) {
	s := ovSession(t, overviewOptions(t), 60, 16)
	sc := s.screen()
	at := rowIndex(sc, "My issues")
	if at < 0 {
		t.Fatalf("no My issues widget\n%s", sc)
	}
	// Seven rows (two headings and five issues); the body below the title
	// edge runs to the next widget's title edge.
	end := rowIndex(sc, "─ CI ")
	body := sc[at+1 : end]
	shown := len(body) - 1
	want := fmt.Sprintf("+%d more", 7-shown)
	if !strings.Contains(body[len(body)-1], want) {
		t.Errorf("My issues' last body row is %q, want %q\n%s", body[len(body)-1], want, sc)
	}
}

func TestIssuesAreGroupedUnderTheirStatusInTheOrderGiven(t *testing.T) {
	sc := ovSession(t, overviewOptions(t), 160, 45).screen()
	order := []string{"To Do (2)", "PROJ-1", "PROJ-2", "In Progress (3)", "PROJ-3", "PROJ-4", "PROJ-5"}
	last := -1
	for _, text := range order {
		at := rowIndex(sc, text)
		if at <= last {
			t.Fatalf("%q is on row %d, want it below row %d\n%s", text, at, last, sc)
		}
		last = at
	}
	s := ovSession(t, overviewOptions(t), 160, 45)
	w := overviewWidget(s.m.cache, s.m.opts, widgetIssues, true)
	if w.count != 5 {
		t.Errorf("My issues counts %d, want 5: a heading is not an issue", w.count)
	}
	for _, r := range w.rows {
		if strings.HasSuffix(r.Cells[0], ")") && (r.Style != "heading" || r.Payload != nil) {
			t.Errorf("heading row %v: style %q payload %v, want heading and nil", r.Cells, r.Style, r.Payload)
		}
	}
}

func TestAnotherOrganisationsRowsComeAfterAndSayWhose(t *testing.T) {
	opts := overviewOptions(t)
	withPublic(&opts, NotificationReport{}, OverviewWork{Issues: []tracker.Issue{{Key: "PROJ-9", Summary: "Theirs", Status: "To Do"}}}, nil)
	s := ovSession(t, opts, 160, 45)
	w := overviewWidget(s.m.cache, s.m.opts, widgetIssues, true)
	var keys []string
	for _, r := range w.rows {
		if p, ok := r.Payload.(issuePick); ok {
			keys = append(keys, p.Key+"/"+p.Org+"/"+r.Cells[0])
		}
	}
	want := "PROJ-1//PROJ-1 PROJ-2//PROJ-2 PROJ-3//PROJ-3 PROJ-4//PROJ-4 PROJ-5//PROJ-5 PROJ-9/public/PROJ-9 @public"
	if got := strings.Join(keys, " "); got != want {
		t.Errorf("My issues' rows are\n  %s\nwant\n  %s", got, want)
	}
	if !s.screen().contains("PROJ-9 @public") {
		t.Errorf("the frame does not say whose PROJ-9 is\n%s", s.screen())
	}

	// Each widget's payload carries the organisation, so Enter, `o` and `y`
	// reach the other organisation's entity and never the acting one's. The
	// needs row leaves its Org empty, as a bound organisation's own report
	// may: the key it was read under says whose it is.
	opts = overviewOptions(t)
	withPublic(&opts, NotificationReport{Rows: []Notification{{Label: "PROJ-9", IssueKey: "PROJ-9", Needs: "assigned"}}},
		OverviewWork{
			PRs:    []OverviewPR{{Repo: forge.ParseRepoRef("PROJ/repo-one"), PR: forge.PullRequest{ID: 9}}},
			Builds: []OverviewBuild{{CIBuild: CIBuild{Build: ci.Build{Job: ci.JobPath{"app"}, Number: 3, Running: true}}, Subject: "main"}},
		}, nil)
	s = ovSession(t, opts, 160, 45)
	for _, k := range []widgetKind{widgetNeeds, widgetPRs, widgetCI} {
		w := overviewWidget(s.m.cache, s.m.opts, k, true)
		last := w.rows[len(w.rows)-1]
		if org := orgOfPayload(last.Payload); org != "public" || !strings.Contains(strings.Join(last.Cells, " "), "@public") {
			t.Errorf("%s's last row %v names organisation %q, want public's, labelled", w.title, last.Cells, org)
		}
		if org := orgOfPayload(w.rows[0].Payload); org != "" {
			t.Errorf("%s's first row is organisation %q's, want the acting one's", w.title, org)
		}
	}
}

func TestOneOrganisationFailingCostsOnlyItsRows(t *testing.T) {
	opts := overviewOptions(t)
	withPublic(&opts, NotificationReport{}, OverviewWork{}, errors.New("401 the credential was refused"))
	s := ovSession(t, opts, 160, 45)
	if s.m.err != nil {
		t.Errorf("another organisation's failing Overview read raised the banner: %v", s.m.err)
	}
	for _, k := range []widgetKind{widgetPRs, widgetIssues, widgetCI} {
		w := overviewWidget(s.m.cache, s.m.opts, k, true)
		last := w.rows[len(w.rows)-1]
		if last.Cells[0] != "@public: could not be read: 401 the credential was refused" || last.Style != "error" {
			t.Errorf("%s's last row is %v (%q), want public's error after the acting rows", w.title, last.Cells, last.Style)
		}
		if first := w.rows[0]; first.Style == "error" && first.Payload == nil {
			t.Errorf("%s starts with an error row: the acting rows were lost: %v", w.title, w.rows)
		}
	}
	if w := overviewWidget(s.m.cache, s.m.opts, widgetPRs, true); w.count != 2 {
		t.Errorf("My PRs counts %d with one organisation failed, want 2: the error row is not a pull request", w.count)
	}
	if sc := s.screen(); !sc.contains("@public: could not be read") {
		t.Errorf("the frame does not say which organisation failed\n%s", sc)
	}

	// A failing field of the acting organisation's own report is named as
	// this organisation's.
	opts = overviewOptions(t)
	opts.OverviewWork = func(context.Context) (OverviewWork, error) {
		w := ovWorkReport()
		w.Builds, w.BuildsErr = nil, "jenkins is down"
		return w, nil
	}
	s = ovSession(t, opts, 160, 45)
	w := overviewWidget(s.m.cache, s.m.opts, widgetCI, true)
	if len(w.rows) != 1 || w.rows[0].Cells[0] != "@this organisation: could not be read: jenkins is down" || w.count != 0 {
		t.Errorf("CI with its read failed is %v (count %d)", w.rows, w.count)
	}
	if p := overviewWidget(s.m.cache, s.m.opts, widgetPRs, true); p.count != 2 {
		t.Errorf("CI failing cost My PRs too: count %d", p.count)
	}
}

func TestAnEmptyDayReadsAsNothingWithMutedCounts(t *testing.T) {
	opts := overviewOptions(t)
	opts.OverviewNeeds = func(context.Context) (NotificationReport, error) { return NotificationReport{}, nil }
	opts.OverviewWork = func(context.Context) (OverviewWork, error) { return OverviewWork{}, nil }
	s := ovSession(t, opts, 110, 30)
	sc := s.screen()
	for _, want := range []string{"nothing needs you", "no open pull requests", "no open issues", "no failing or running builds",
		"Needs you 0 ", "My PRs 0 ", "My issues 0 ", "CI 0 "} {
		if !sc.contains(want) {
			t.Errorf("an empty day's frame has no %q\n%s", want, sc)
		}
	}
	if sc.contains("more") {
		t.Errorf("an empty day says there is more\n%s", sc)
	}
	for _, k := range overviewKinds(s.m.opts) {
		if w := overviewWidget(s.m.cache, s.m.opts, k, true); w.countStyle != "dim" {
			t.Errorf("%s's count style on an empty day is %q, want dim", w.title, w.countStyle)
		}
	}
	colourOn(s)
	raw := rawRow(s, rowIndex(sc, "Needs you"))
	if p := countSGR(raw, "Needs you"); !contains(p, "2") || contains(p, "1") {
		t.Errorf("Needs you's 0 is drawn with %v, want the dim slot's faint (2) and not bold\n%q", p, raw)
	}
}

// countSGR is the parameters of the escapes directly in front of the count
// that follows title on a raw row.
func countSGR(raw, title string) []string {
	m := regexp.MustCompile(regexp.QuoteMeta(title) + " (?:\x1b\\[0m)?((?:\x1b\\[[0-9;]*m)+)[0-9]+").FindStringSubmatch(raw)
	if m == nil {
		return nil
	}
	return sgrParams(m[1])
}

func TestAFailedBuildPaintsTheCountRed(t *testing.T) {
	s := ovSession(t, overviewOptions(t), 110, 30)
	w := overviewWidget(s.m.cache, s.m.opts, widgetCI, true)
	if w.countStyle != "error" {
		t.Errorf("CI's count style with a failed build is %q, want error", w.countStyle)
	}
	if p := overviewWidget(s.m.cache, s.m.opts, widgetPRs, true); p.countStyle != "error" {
		t.Errorf("My PRs' count style with a failed PR is %q, want error", p.countStyle)
	}
	if i := overviewWidget(s.m.cache, s.m.opts, widgetIssues, true); i.countStyle != "" {
		t.Errorf("My issues' count style is %q, want none", i.countStyle)
	}
	mono := s.screen()
	at := rowIndex(mono, "CI 2")
	if at < 0 {
		t.Fatalf("no CI 2 in mono\n%s", mono)
	}
	if raw := rawRow(s, at); strings.Contains(raw, "\x1b[") {
		t.Errorf("the mono frame carries escapes: %q", raw)
	}
	colourOn(s)
	raw := rawRow(s, at)
	if p := countSGR(raw, "CI"); !contains(p, "31") {
		t.Errorf("CI's 2 is drawn with %v, want the error slot's red (31)\n%q", p, raw)
	}
	if got := ansi.ReplaceAllString(raw, ""); got != mono.row(at) {
		t.Errorf("colour changed the cells of the title row:\n  %q\nwant\n  %q", got, mono.row(at))
	}
}

func TestTheNoFeedAndNoMarksLinesAreSaid(t *testing.T) {
	opts := overviewOptions(t)
	opts.OverviewNeeds = func(context.Context) (NotificationReport, error) {
		r := ovNeedsReport()
		r.NoFeed = true
		return r, nil
	}
	s := ovSession(t, opts, 160, 45)
	if w := overviewWidget(s.m.cache, s.m.opts, widgetNeeds, true); w.footer != "no activity feed here: replies are not shown" {
		t.Errorf("Needs you's footer with no feed is %q", w.footer)
	}
	if sc := s.screen(); !sc.contains("no activity feed here: replies are not shown") {
		t.Errorf("the frame does not say there is no feed\n%s", sc)
	}

	opts = overviewOptions(t)
	withPublic(&opts, NotificationReport{NoFeed: true}, OverviewWork{}, nil)
	s = ovSession(t, opts, 160, 45)
	if w := overviewWidget(s.m.cache, s.m.opts, widgetNeeds, true); w.footer != "no activity feed here: replies are not shown (@public)" {
		t.Errorf("Needs you's footer with another organisation's feed missing is %q", w.footer)
	}

	opts = overviewOptions(t)
	opts.OverviewNeeds = func(context.Context) (NotificationReport, error) {
		r := ovNeedsReport()
		r.NoMarks = true
		return r, nil
	}
	s = ovSession(t, opts, 160, 45)
	if w := overviewWidget(s.m.cache, s.m.opts, widgetNeeds, true); w.footer != "no seen marks yet: every issue counts as new" {
		t.Errorf("Needs you's footer with no seen marks is %q", w.footer)
	}
	if sc := s.screen(); !sc.contains("no seen marks yet: every issue counts as new") {
		t.Errorf("the frame does not say there are no seen marks\n%s", sc)
	}
}

func TestTheHeaderNamesTheProjectTheTimeAndTheOldestRefresh(t *testing.T) {
	s, now := ovClockSession(t, overviewOptions(t), 110, 30)
	*now = ovNow.Add(-2 * time.Minute)
	s.m.cache.put(overviewNeedsKey(""), ovNeedsReport())
	*now = ovNow.Add(-time.Minute)
	s.m.cache.put(overviewWorkKey(""), ovWorkReport())
	*now = ovNow
	if got, want := s.m.overviewHeader(110), " PROJ · 12:00 · refreshed 2m ago"; strings.TrimRight(got, " ") != want {
		t.Errorf("the header is %q, want %q", got, want)
	}
	if sc := s.screen(); !sc.contains(" PROJ · 12:00 · refreshed 2m ago") {
		t.Errorf("the frame has no header\n%s", sc)
	}

	held := newSessionHolding(t, overviewOptions(t), 110, 30, func(msg tea.Msg) bool {
		l, ok := msg.(loadedMsg)
		return ok && (l.key == overviewNeedsKey("") || l.key == overviewWorkKey(""))
	})
	if got := held.m.overviewHeader(110); !strings.HasPrefix(got, " PROJ · ") || !strings.Contains(got, " · loading") {
		t.Errorf("with nothing landed the header is %q, want it to say loading", got)
	}
	opts := overviewOptions(t)
	opts.ProjectName = ""
	s = ovSession(t, opts, 110, 30)
	if got := s.m.overviewHeader(110); !strings.HasPrefix(got, " 12:00 · ") {
		t.Errorf("with no project name the header is %q, want it to start with the time", got)
	}
}

func TestTheOverviewsFrameIsTerminalSizedWithABannerOrAPrompt(t *testing.T) {
	// / is refused on the Overview, so the prompt is opened by hand: the
	// frame's shape with one open is what is pinned, not how it opened.
	s := ovSession(t, overviewOptions(t), 60, 16)
	s.m.prompt = &promptState{label: "/"}
	s.assertFrame(t)

	s = ovSession(t, overviewOptions(t), 60, 16)
	s.m.err = errors.New("the VPN is down")
	s.assertFrame(t)
	if !s.screen().contains("the VPN is down") {
		t.Errorf("the banner is not on the frame\n%s", s.screen())
	}
}

func TestTheOverviewsStatusRowOffersItsOwnKeys(t *testing.T) {
	s := ovSession(t, overviewOptions(t), 160, 45)
	if row := s.m.statusRow(160); !strings.Contains(row, "q quit  Tab widget  j/k move  Enter open  h/l tab  r refresh") {
		t.Errorf("the Overview's status row is %q", row)
	}
}

// A widget says it is waiting rather than drawing nothing: the Overview's
// keys never reach the banner and its status line reads "" once landed, so
// the widget is the only place a slow or failed read can show.
func TestAWidgetSaysItIsLoadingUntilItsReadLands(t *testing.T) {
	held := newSessionHolding(t, overviewOptions(t), 110, 30, func(msg tea.Msg) bool {
		l, ok := msg.(loadedMsg)
		return ok && l.key == overviewWorkKey("")
	})
	sc := held.screen()
	sc.assertWellFormed(t, 110, 30)
	for _, k := range []widgetKind{widgetPRs, widgetIssues, widgetCI} {
		w := overviewWidget(held.m.cache, held.m.opts, k, true)
		if len(w.rows) != 1 || w.rows[0].Cells[0] != "loading..." || w.rows[0].Style != "dim" || w.count != 0 {
			t.Errorf("%s with its read in flight is %v (count %d), want one dim loading... row", w.title, w.rows, w.count)
		}
	}
	if w := overviewWidget(held.m.cache, held.m.opts, widgetNeeds, true); w.count != 3 {
		t.Errorf("Needs you, landed, counts %d beside a work read in flight, want 3", w.count)
	}
	if !sc.contains("loading...") {
		t.Errorf("the frame does not say the work read is on its way\n%s", sc)
	}

	// Another organisation still loading does not let an empty acting
	// answer claim there is nothing.
	opts := overviewOptions(t)
	opts.OverviewWork = func(context.Context) (OverviewWork, error) { return OverviewWork{}, nil }
	withPublic(&opts, NotificationReport{}, OverviewWork{}, nil)
	held = newSessionHolding(t, opts, 110, 30, func(msg tea.Msg) bool {
		l, ok := msg.(loadedMsg)
		return ok && l.key == overviewWorkKey("public")
	})
	if w := overviewWidget(held.m.cache, held.m.opts, widgetIssues, true); w.rows[0].Cells[0] != "loading..." {
		t.Errorf("My issues, empty here and in flight elsewhere, reads %v, want loading...", w.rows)
	}
}

// A count's colour is the state of the items it counts, and only theirs: a
// failed read is said by its own red row, so another organisation's failure
// does not redden a count of builds that all passed. While a widget is still
// loading, or holds nothing but failed reads, its title edge carries no count
// at all -- a 0 there would claim an empty day.
func TestACountIsTheItemsStateAndIsNotDrawnWithoutItems(t *testing.T) {
	opts := overviewOptions(t)
	opts.OverviewWork = func(context.Context) (OverviewWork, error) {
		w := ovWorkReport()
		for i := range w.PRs {
			w.PRs[i].CI = "passed"
		}
		w.Builds = w.Builds[1:] // main's success alone
		return w, nil
	}
	withPublic(&opts, NotificationReport{}, OverviewWork{}, errors.New("401 the credential was refused"))
	s := ovSession(t, opts, 160, 45)
	for _, k := range []widgetKind{widgetPRs, widgetCI} {
		if w := overviewWidget(s.m.cache, s.m.opts, k, true); w.countStyle != "" {
			t.Errorf("%s's count style is %q with every item fine and another organisation failed, want none", w.title, w.countStyle)
		}
	}

	noCount := func(sc screenshot, title string) {
		t.Helper()
		row := rowWith(sc, title)
		if row == "" {
			t.Fatalf("no %s widget\n%s", title, sc)
		}
		if regexp.MustCompile(regexp.QuoteMeta(title) + ` [0-9]`).MatchString(row) {
			t.Errorf("%s's title edge carries a count: %q", title, row)
		}
	}
	held := newSessionHolding(t, overviewOptions(t), 160, 45, holdKey(overviewWorkKey("")))
	noCount(held.screen(), "My PRs")
	noCount(held.screen(), "My issues")

	opts = overviewOptions(t)
	opts.OverviewWork = func(context.Context) (OverviewWork, error) {
		w := ovWorkReport()
		w.Builds, w.BuildsErr = nil, "jenkins is down"
		return w, nil
	}
	s = ovSession(t, opts, 160, 45)
	noCount(s.screen(), "─ CI")
	if sc := s.screen(); !sc.contains("My PRs 2 ") {
		t.Errorf("a failed CI read cost My PRs its count\n%s", sc)
	}
}

// An Overview no organisation fills has no reads at all: it is not loading,
// its status is not a row count of a list it does not have, and its tab does
// not read "…" -- "not fetched yet" -- for the rest of the session.
func TestAnOverviewWithNoReadsSaysNothingIsComing(t *testing.T) {
	opts := dashOptions(t, OverviewSection(), mineSection)
	if len(overviewLoads(opts)) != 0 || len(overviewKinds(opts)) != 0 {
		t.Fatalf("setup: the Overview has loads %d, kinds %v", len(overviewLoads(opts)), overviewKinds(opts))
	}
	s := newSession(t, opts, 100, 20)
	if !s.m.onOverview() {
		t.Fatalf("setup: the board opened on %v", stackNames(s.m.stack))
	}
	if h := s.m.overviewHeader(100); strings.Contains(h, "loading") {
		t.Errorf("with no reads the header says %q", strings.TrimRight(h, " "))
	}
	if s.m.status != "" {
		t.Errorf("with no reads the status reads %q, want nothing", s.m.status)
	}
	if tabs := s.screen().row(0); strings.Contains(tabs, "Overview --") || !strings.Contains(tabs, "[Overview]") {
		t.Errorf("with no reads the tab row reads %q, want [Overview] with no count", tabs)
	}
}

// A repository slug is server text like the rest of the row: one line, so it
// cannot print a row of its own inside the widget.
func TestARepositorySlugCannotDriveTheTerminal(t *testing.T) {
	opts := overviewOptions(t)
	opts.OverviewWork = func(context.Context) (OverviewWork, error) {
		w := ovWorkReport()
		w.PRs[1].Repo = forge.ParseRepoRef("PROJ/repo\ntwo")
		return w, nil
	}
	s := ovSession(t, opts, 160, 45)
	w := overviewWidget(s.m.cache, s.m.opts, widgetPRs, true)
	for _, r := range w.rows {
		if strings.ContainsRune(r.Cells[1], '\n') {
			t.Errorf("a repo cell carries a line break: %q", r.Cells[1])
		}
	}
}

// A widget is drawn only where its rows can mean something: the CI widget
// lists builds of the person's pull requests and their repositories' main
// branches, both of which need a code host.
func TestNoCodeHostMeansNoCIWidget(t *testing.T) {
	opts := overviewOptions(t)
	opts.Code = nil
	for _, k := range overviewKinds(opts) {
		if k == widgetCI {
			t.Errorf("overviewKinds with no code host is %v, want no CI", overviewKinds(opts))
		}
	}
}

// A heading says how many rows run under it, so one cut off from all of them
// by `+N more` says nothing: it goes below the fold with them.
func TestAHeadingIsNotLeftAloneAboveMore(t *testing.T) {
	m := newModel(overviewOptions(t))
	wd := widget{kind: widgetIssues, cols: []column{{Name: "key"}, {Name: "summary"}}, rows: []listRow{
		{Cells: []string{"To Do (2)"}, Style: "heading"},
		{Cells: []string{"PROJ-1", "a"}, Payload: issuePick{Key: "PROJ-1"}},
		{Cells: []string{"PROJ-2", "b"}, Payload: issuePick{Key: "PROJ-2"}},
		{Cells: []string{"In Progress (3)"}, Style: "heading"},
		{Cells: []string{"PROJ-3", "c"}, Payload: issuePick{Key: "PROJ-3"}},
		{Cells: []string{"PROJ-4", "d"}, Payload: issuePick{Key: "PROJ-4"}},
		{Cells: []string{"PROJ-5", "e"}, Payload: issuePick{Key: "PROJ-5"}},
	}}
	// Five rows: four of the widget's and `+N more` -- the fourth the
	// In Progress heading.
	body := m.widgetBody(wd, 0, -1, true, 5, 40)
	var text []string
	for _, b := range body {
		text = append(text, strings.TrimSpace(ansi.ReplaceAllString(b, "")))
	}
	for i, l := range text {
		if strings.HasPrefix(l, "+") && i > 0 && strings.HasPrefix(text[i-1], "In Progress") {
			t.Errorf("a heading is left alone above %q: %q", l, text)
		}
	}
	if !contains(text, "+4 more") {
		t.Errorf("the body is %q, want the heading counted in +4 more", text)
	}
	// The cursor on that heading keeps it in the window: it is a row the
	// person moved to.
	body = m.widgetBody(wd, 0, 3, true, 5, 40)
	if !strings.Contains(strings.Join(body, "\n"), "In Progress") {
		t.Errorf("with the cursor on the heading it is not drawn: %q", body)
	}
}

// A confirm preview taller than the Overview's widgets can share the frame
// with leaves the frame the terminal's shape, status row last.
func TestTheOverviewKeepsItsShapeUnderATallModal(t *testing.T) {
	s := ovSession(t, overviewOptions(t), 60, 16)
	s.m.modal = &modal{gen: s.m.gen, spec: writeSpec{Action: "approve"}, state: modalConfirm,
		preview: strings.Repeat("POST /a/request/line\n", 7)}
	s.assertFrame(t)
	sc := s.screen()
	if !sc.contains("press y to send") {
		t.Errorf("the modal is not on the frame\n%s", sc)
	}
	// Squeezed to a row each, every widget keeps its title edge and count.
	for _, want := range []string{"Needs you 3 ", "My PRs 2 ", "My issues 5 ", "CI 2 "} {
		if !sc.contains(want) {
			t.Errorf("under a tall modal no title edge reads %q\n%s", want, sc)
		}
	}
}

// M9: a frame on the Overview built each widget twice -- once to draw it, and
// again for the status row, whose `! error` asks whether any widget shows an
// error (overviewErrorOnShow). The frame's own widgets answer that now.
func TestAnOverviewFrameBuildsEachWidgetOnce(t *testing.T) {
	opts := overviewOptions(t)
	// A failed read in a widget, so the status row has an error to find.
	opts.OverviewWork = func(context.Context) (OverviewWork, error) { return OverviewWork{}, errTest }
	s := ovSession(t, opts, 110, 30)
	built := map[widgetKind]int{}
	s.m.widgetBuilt = func(k widgetKind) { built[k]++ }
	frame := s.m.View()
	kinds := overviewKinds(s.m.opts)
	if len(kinds) < 2 {
		t.Fatalf("the Overview draws %d widgets; the check needs several", len(kinds))
	}
	for _, k := range kinds {
		if built[k] != 1 {
			t.Errorf("one frame built %s %d times, want once", widgetTitles[k], built[k])
		}
	}
	// And the status row still read the frame's widgets: the error is named.
	if !strings.Contains(frame, "! error") {
		t.Errorf("the status row no longer finds the widget's error:\n%s", frame)
	}
	if s.m.ovFrame != nil {
		t.Error("the frame's widgets outlived the frame on the model")
	}
}

// P4-C left the Overview silent about a role that did not open (its ruling
// 22): the widgets that need it were simply not drawn, and nothing said why,
// so a broken code host read as a day with no pull requests. One line under
// the header names each role that could not open, and `!` has every reason.
func TestTheOverviewSaysWhichRoleCouldNotOpen(t *testing.T) {
	opts := overviewOptions(t)
	opts.Code = nil
	opts.Unopened = map[config.Role]string{config.RoleCode: unopenedCode}
	withPublic(&opts, NotificationReport{}, OverviewWork{}, nil)
	pub := opts.Orgs["public"]
	pub.Issues = nil
	pub.Unopened = map[config.Role]string{config.RoleIssues: "no credential is stored for source \"pub-jira\""}
	opts.Orgs["public"] = pub
	s := ovSession(t, opts, 110, 30)
	sc := s.screen()
	s.assertFrame(t)
	if row := rowIndex(sc, "cannot open: the code host, issues @public"); row != 2 {
		t.Fatalf("no line under the header names the roles that could not open (row %d):\n%s", row, sc)
	}
	if last := sc.row(len(sc) - 1); !strings.Contains(last, "! error") {
		t.Errorf("the status row offers no ! for the reasons: %q", last)
	}
	sc.assertMatchesGolden(t, "overview-unopened")
	s.press("!")
	text := strings.Join(s.m.text.Lines, " ")
	for _, want := range []string{"cannot fill the code role in this build", "no credential is stored"} {
		if !strings.Contains(text, want) {
			t.Errorf("! does not open %q: %q", want, text)
		}
	}

	// Every role open, no line: the layout is the one every other golden
	// pins.
	s = ovSession(t, overviewOptions(t), 110, 30)
	if s.screen().contains("cannot open") {
		t.Errorf("an Overview whose roles all opened says one did not:\n%s", s.screen())
	}
}
