package cli

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/internal/tui"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/wiki"
)

// notifSectionState is a ledger the report has something to say about in every
// part: PROJ-455 is unmarked, so NEW; the rest are marked in the far future,
// so the pull requests among them are judged for waiting; 932 carries a ping
// older than its own stamp, which is exactly what runNotif prunes -- and SAVES
// -- on a plain run; and a watched issue the replay cannot serve, so the
// report has a note to hand over instead of printing it.
const notifSectionState = `{"version":2,"seen":{` +
	`"example-issues:OTHER-1783":9999999999999,` +
	`"example-code:OTHER/repo-one#932":9999999999999,` +
	`"example-code:OTHER/repo-two#112":9999999999999,` +
	`"example-issues:PROJ-432":9999999999999,` +
	`"example-code:OTHER/repo-one#936":9999999999999,` +
	`"example-issues:OTHER-1788":9999999999999,` +
	`"example-issues:PROJ-448":9999999999999},` +
	`"watch":["example-issues:GONE-1"],"ping":{"example-code:OTHER/repo-one#932":1}}`

// notifSectionEnv is antler tui's own command body run against the log fixture
// profile and its recorded responses, with the program replaced by a capture.
// Nothing is stubbed between the configuration and tui.Options: the adapters
// are the real ones, so what reaches Options.Notifications is exactly what
// the program would call.
func notifSectionEnv(t *testing.T, tuiBlock, ledger string) (*Env, string, *tui.Options) {
	t.Helper()
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfg, []byte(`{`+tuiBlock+`}`), 0o600); err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(dir, "seen.json")
	if err := os.WriteFile(statePath, []byte(ledger), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTLER_CONFIG", cfg)
	t.Setenv("ANTLER_STATE", statePath)
	// The cache too: a warm field cache or rate file on the workstation must
	// neither serve nor receive anything here.
	t.Setenv("ANTLER_CACHE", filepath.Join(dir, "cache"))
	t.Setenv("ANTLER_PROFILE_PATH", filepath.Join("..", "..", "tests", "fixtures", "profiles", "log"))
	t.Setenv("ANTLER_PROJECT", "log-example")
	t.Setenv("ANTLER_HTTP_REPLAY", filepath.Join("..", "..", "tests", "fixtures", "replay", "notif-wait"))
	c, err := config.Assemble(config.ResolveInput{SkipMarker: true})
	if err != nil {
		t.Fatal(err)
	}
	got := &tui.Options{}
	env := &Env{
		Cfg: c, Opts: &Options{MaxChars: 6000},
		Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{},
		Stdin: strings.NewReader(""), Store: secret.Fake{},
		// Both TRUE: a stray markSeen is a no-op without a terminal, so a
		// no-write assertion made with IsTTY false would pass whatever the
		// section did -- listRun's reasoning, for the same rail.
		IsTTY: true, StdinIsTTY: true,
		tuiRun: func(o tui.Options) error { *got = o; return nil },
	}
	return env, statePath, got
}

// inboxBlock hides the tabs antler derives from this configuration, so the
// board is the one notifications section these tests are about.
const inboxBlock = `"tui": {"sections": [{"title": "Inbox", "role": "notifications", "limit": 5}],` +
	` "hide": ["OTHER", "repo-one", "repo-two"]}`

// The rail #127 had to keep: a list view must not advance a seen mark, and a
// notifications section is the one list whose whole content IS the marks. If
// loading it marked what it showed, or pruned a ping the way a plain `antler log`
// run does, one visit would change what the next `antler log` says.
//
// Asserted on the state file's BYTES, not on the absence of a call -- the
// `antler status` precedent -- because the absence of a call is exactly what a
// later edit puts back. The report is loaded three times, which is what a
// launch, a tab revisited after an `r` and a second `r` cost; scrolling and
// opening a row call it no further (internal/tui's
// TestScrollingAndOpeningANotificationsSectionAsksForNothingMore), and
// nothing else in the TUI can reach the file (TestTheTUICannotAdvanceASeenMark).
func TestANotificationsSectionLeavesTheStateFileAlone(t *testing.T) {
	env, statePath, opts := notifSectionEnv(t, inboxBlock, notifSectionState)
	if err := runTUI(env, Spec{Name: "tui"}, flagLookup{}, nil); err != nil {
		t.Fatalf("antler tui refused a notifications section on a Bitbucket and Jira organisation: %v", err)
	}
	// The Overview is first, and the Inbox the only other tab (no derived
	// tab: the fixture binds no repository and no project).
	if len(opts.Sections) != 2 || opts.Sections[1].Role != config.RoleNotifications {
		t.Fatalf("the program was handed sections %+v, want the Overview then the one notifications section", opts.Sections)
	}
	if opts.Notifications == nil {
		t.Fatal("the program was handed no notifications reader, so the section could only say so")
	}
	for i := 0; i < 3; i++ {
		rep, err := opts.Notifications(context.Background(), opts.Sections[1].Limit)
		if err != nil {
			t.Fatalf("load %d: %v", i+1, err)
		}
		// The report has to have said something in every part, or the
		// assertion below passes because nothing happened.
		reasons := map[string]int{}
		for _, n := range rep.Rows {
			reasons[n.Reason]++
		}
		if reasons["NEW"] == 0 || reasons["WAIT"] == 0 || reasons["YOU"] == 0 {
			t.Fatalf("load %d reported %v; the fixture should give NEW, WAIT and YOU rows, or this proves nothing", i+1, reasons)
		}
		if len(rep.Notes) == 0 || !strings.Contains(rep.Notes[0], "GONE-1") {
			t.Errorf("load %d handed over notes %q; the unreadable watched issue should be one", i+1, rep.Notes)
		}
		after, err := os.ReadFile(statePath)
		if err != nil {
			t.Fatal(err)
		}
		if string(after) != notifSectionState {
			t.Fatalf("load %d of a notifications section changed the state file:\n before %s\n after  %s",
				i+1, notifSectionState, after)
		}
	}
	// And nothing reached the terminal behind the alt screen.
	if s := env.Stderr.(*bytes.Buffer).String(); s != "" {
		t.Errorf("a notifications load wrote to stderr, which the program's alt screen hides: %q", s)
	}
}

// The section is `antler log`'s report and not a second one: the same entities,
// in the same order, under the same badges, with each row's second line in the
// command's own words. Graded against the command's own output on the same
// recording and the same ledger.
func TestANotificationsSectionIsTheLogReport(t *testing.T) {
	env, _, opts := notifSectionEnv(t, inboxBlock, notifSectionState)
	if err := runTUI(env, Spec{Name: "tui"}, flagLookup{}, nil); err != nil {
		t.Fatal(err)
	}
	rep, err := opts.Notifications(context.Background(), 5)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, n := range rep.Rows {
		got = append(got, n.Reason+" "+n.Label)
	}
	// What `antler log -n 5` prints for this ledger, badge and label per row.
	want := []string{"NEW PROJ-455", "WAIT PR #932", "YOU PR #112", "YOU PR #936"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("the section's rows are %q, want %q -- the order antler log prints them in", got, want)
	}
	for _, n := range rep.Rows {
		switch {
		case strings.HasPrefix(n.Label, "PR #"):
			if n.PR == nil || n.Repo == (forge.RepoRef{}) || n.IssueKey != "" {
				t.Errorf("%s names PR %v in %v and issue %q; a pull request row carries its model and repository",
					n.Label, n.PR, n.Repo, n.IssueKey)
			}
		default:
			if n.IssueKey != n.Label || n.PR != nil {
				t.Errorf("%s names issue %q and PR %v; an issue row carries its key", n.Label, n.IssueKey, n.PR)
			}
		}
		if len(n.Why) != 1 || n.Why[0] == "" {
			t.Errorf("%s has why %q, want the command's own second line", n.Label, n.Why)
		}
	}
	if rep.NoMarks {
		t.Error("a ledger holding marks was reported as holding none")
	}
}

// An empty ledger is not an error and not a silently different list: every
// row is NEW, which is the true answer, and the report says why so the tab
// does not read as a very busy day.
func TestANotificationsSectionOnAnEmptyLedgerSaysSo(t *testing.T) {
	env, _, opts := notifSectionEnv(t, inboxBlock, `{"version":2,"seen":{},"watch":[],"ping":{}}`)
	if err := runTUI(env, Spec{Name: "tui"}, flagLookup{}, nil); err != nil {
		t.Fatal(err)
	}
	rep, err := opts.Notifications(context.Background(), 5)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.NoMarks {
		t.Error("an empty ledger was not reported as one")
	}
	for _, n := range rep.Rows {
		if n.Reason != "NEW" {
			t.Errorf("%s is %s on a ledger with no marks, want NEW", n.Label, n.Reason)
		}
	}
}

// The load-time check, both halves (#127). A notifications section needs a
// code host with an activity feed and an issues role, and
// asks for neither at fetch: a stub adapter set that lacks one or the other
// must be refused by the section's own title when a person wrote it, and
// dropped with a note when this repository shipped it.
func TestANotificationsSectionTheOrganisationCannotAnswerIsRefusedByTitle(t *testing.T) {
	inbox := config.Section{Title: "Inbox", Role: config.RoleNotifications}
	jql := tuiStubIssues{caps: tracker.Capabilities{Features: []string{tracker.FeatureRawQuery}, Language: tracker.LanguageJQL}}
	noLang := tuiStubIssues{caps: tracker.Capabilities{}}
	feed := activityStubCode{}
	for _, tc := range []struct {
		name   string
		code   forge.Code
		issues tracker.Issues
		want   string
	}{
		{"no activity feed", tuiStubCode{}, jql, "activity feed"},
		{"no issues role", feed, nil, "issues role"},
		{"no code role", nil, jql, "code role"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := sectionFeatures{notifications: notificationsNeed(tc.code, tc.issues)}
			if f.notifications == nil {
				t.Fatal("notificationsNeed answered nil for an organisation that cannot answer")
			}
			_, _, err := planSections([]config.Section{inbox}, f)
			if err == nil {
				t.Fatal("a notifications section somebody wrote down was accepted")
			}
			for _, w := range []string{"Inbox", "notifications", tc.want} {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("the refusal %q does not name %q", err.Error(), w)
				}
			}
			keep, notes, err := planSectionsAs([]config.Section{inbox}, originDerived, f)
			if err != nil || len(keep) != 0 || len(notes) != 1 || notes[0].Title != "Inbox" ||
				!strings.Contains(notes[0].Note, tc.want) {
				t.Errorf("as a derived tab it gave keep=%v notes=%+v err=%v, want it dropped with a note naming %q",
					keep, notes, err, tc.want)
			}
		})
	}
	for name, issues := range map[string]tracker.Issues{"a JQL tracker": jql, "a tracker with no query language": noLang} {
		if err := notificationsNeed(feed, issues); err != nil {
			t.Errorf("a code host with a feed beside %s was refused: %v", name, err)
		}
	}
	keep, _, err := planSections([]config.Section{inbox}, sectionFeatures{})
	if err != nil || len(keep) != 1 {
		t.Errorf("an answerable notifications section gave keep=%v err=%v", keep, err)
	}
}

// activityStubCode is a code host that reads an activity feed and nothing else.
// The assertion below keeps it one: a signature that drifted from the
// interface would compile and quietly make every "has a feed" case a "has
// none" one.
type activityStubCode struct{ tuiStubCode }

var _ forge.ActivityReader = activityStubCode{}

func (activityStubCode) Activities(context.Context, forge.RepoRef, string, int) ([]forge.Activity, error) {
	return nil, nil
}

// orgEnv is an Env whose resolution names org, which is all notifTUIReport
// reads of a row's organisation.
func orgEnv(org string) *Env {
	return &Env{Cfg: &config.Config{Resolution: &config.Resolution{Org: org}}}
}

func foreignScan() *notifScan {
	acting := &notifRow{key: "house-code:HOUSE/app#1", label: "PR #1", title: "ours", ball: "them",
		doc: newOrdered().set("detail", "d").set("who", "w"),
		pr:  &forge.PullRequest{ID: 1}, repo: forge.ParseRepoRef("HOUSE/app")}
	foreignPR := &notifRow{key: "public-github:public/antler#1", label: "PR #1", title: "theirs", ball: "them",
		doc: newOrdered().set("detail", "d").set("who", "w"),
		pr:  &forge.PullRequest{ID: 1}, repo: forge.ParseRepoRef("public/antler"), org: orgEnv("public")}
	foreignIssue := &notifRow{key: "beta-jira:BETA-7", label: "BETA-7", title: "theirs too", change: "NEW",
		doc: newOrdered().set("detail", "d"), org: orgEnv("beta")}
	return &notifScan{seen: map[string]int64{"x": 1},
		changed: []*notifRow{foreignIssue}, waiting: []*notifRow{acting, foreignPR}}
}

// Carry 1: a row from an organisation antler tui holds options for is shown,
// carrying that organisation and its ref as its label; one it holds none for
// is still dropped with Phase 5's note.
func TestANotificationsSectionShowsRowsFromAnOrganisationItCanOpen(t *testing.T) {
	rep := notifTUIReport(foreignScan(), "", map[string]bool{"public": true}, nil)
	var pub *tui.Notification
	for i := range rep.Rows {
		if rep.Rows[i].Org == "public" {
			pub = &rep.Rows[i]
		}
	}
	if pub == nil || pub.Label != "public-github:public/antler#1" || pub.PR == nil || pub.Repo.String() != "public/antler" {
		t.Fatalf("public's row: %+v", pub)
	}
	if len(rep.Rows) != 2 {
		t.Fatalf("rows %+v: want the acting organisation's and public's", rep.Rows)
	}
	want := "1 watched item(s) on other organisations — open with antler show <ref>: beta-jira:BETA-7"
	if len(rep.Notes) == 0 || rep.Notes[0] != want {
		t.Fatalf("notes = %q", rep.Notes)
	}
	for _, r := range rep.Rows {
		if r.Org == "" && r.Label != "PR #1" {
			t.Fatalf("an acting row's label changed: %q", r.Label)
		}
		if r.IssueKey == "BETA-7" {
			t.Fatal("beta's row reached the section with nothing to open it through")
		}
	}
}

func TestAnOrganisationTheTUICouldNotOpenIsSaidInTheSectionsNotes(t *testing.T) {
	note := `antler tui cannot open organisation public's rows: refused by the test`
	rep := notifTUIReport(&notifScan{seen: map[string]int64{"x": 1}}, "", nil, []string{note})
	if len(rep.Notes) != 1 || rep.Notes[0] != note {
		t.Fatalf("notes = %q", rep.Notes)
	}
}

// notifyCapture is a tuiNotify that records what runTUI handed the
// notifications reader, and builds no reader of its own.
type notifyCapture struct {
	called bool
	notes  []string
	orgs   map[string]tui.Options
}

func (c *notifyCapture) seam(notes []string, orgs map[string]tui.Options) func(context.Context, int) (tui.NotificationReport, error) {
	c.called, c.notes, c.orgs = true, notes, orgs
	return func(context.Context, int) (tui.NotificationReport, error) { return tui.NotificationReport{}, nil }
}

// Ruling 12, the hand-off: the reader antler tui gives a notifications
// section is built with the organisations it opened, so their rows are
// shown, and the sentences for those it could not, so their absence is said.
// A reader built with neither still loads, dropping every other
// organisation's row, which is why the hand-off is graded through the seam.
func TestRunTUIHandsTheNotificationsReaderTheOrganisationsItOpened(t *testing.T) {
	inbox := `{"title":"Inbox","role":"notifications"}`
	t.Run("answerable", func(t *testing.T) {
		b := boardWiring(t, boardProjectDoc(`"public"`, inbox), "")
		var got notifyCapture
		b.env.tuiNotify = got.seam
		if err := b.run(); err != nil {
			t.Fatal(err)
		}
		if !got.called {
			t.Fatal("runTUI built no notifications reader through the seam")
		}
		handed, held := slices.Sorted(maps.Keys(got.orgs)), slices.Sorted(maps.Keys(b.opts.Orgs))
		if !slices.Contains(handed, "public") || !slices.Equal(handed, held) {
			t.Fatalf("the reader was handed organisations %q, the program holds %q", handed, held)
		}
		if len(got.notes) != 0 {
			t.Fatalf("notes = %q, want none", got.notes)
		}
	})
	t.Run("unopenable", func(t *testing.T) {
		b := boardWiring(t, boardProjectDoc(`"public"`, inbox), "")
		var got notifyCapture
		b.env.tuiNotify = got.seam
		seam := b.env.tuiAdapters
		b.env.tuiAdapters = func(org string) (forge.Code, tracker.Issues, wiki.Wiki, error) {
			if org == "public" {
				return nil, nil, nil, errors.New("refused by the test")
			}
			return seam(org)
		}
		if err := b.run(); err != nil {
			t.Fatalf("one organisation's rows stopped the board: %v", err)
		}
		if !got.called {
			t.Fatal("runTUI built no notifications reader through the seam")
		}
		if _, ok := got.orgs["public"]; ok {
			t.Fatalf("the reader was handed public's options, which could not be built: %q", slices.Sorted(maps.Keys(got.orgs)))
		}
		want := []string{"antler tui cannot open organisation public's rows: refused by the test"}
		if !slices.Equal(got.notes, want) {
			t.Fatalf("notes = %q, want %q", got.notes, want)
		}
	})
}

// The section's notes come in one order: the rows it could not open, then
// the organisations antler tui could not open, then what notifRead said on
// stderr -- so the count of what is missing is always the first line.
func TestTheNotificationsSectionsNotesComeInOneOrder(t *testing.T) {
	cannot := `antler tui cannot open organisation beta's rows: refused by the test`
	rep := notifTUIReport(foreignScan(), "antler: skipping watched gone-jira:X-1 (source gone-jira is not bound here)\n",
		map[string]bool{"public": true}, []string{cannot})
	want := []string{
		"1 watched item(s) on other organisations — open with antler show <ref>: beta-jira:BETA-7",
		cannot,
		"skipping watched gone-jira:X-1 (source gone-jira is not bound here)",
	}
	if !slices.Equal(rep.Notes, want) {
		t.Fatalf("notes = %q\nwant    %q", rep.Notes, want)
	}
}

// The section's refusal follows the capability, not the host's name (#229):
// a GitLab code role, resolved the way antler tui resolves it, now reads an
// activity feed and may carry a notifications section, while a GitHub one,
// whose adapter still reads none, is refused as before.
func TestANotificationsSectionFollowsTheCodeHostsActivityFeed(t *testing.T) {
	jql := tuiStubIssues{caps: tracker.Capabilities{Features: []string{tracker.FeatureRawQuery}, Language: tracker.LanguageJQL}}
	for kind, answers := range map[string]bool{"gitlab": true, "github": false} {
		t.Run(kind, func(t *testing.T) {
			h := newCodeListHarness(t, kind, []string{"acme/widgets"})
			code, _, err := h.env.code(config.RoleCode)
			if err != nil {
				t.Fatal(err)
			}
			err = notificationsNeed(code, jql)
			if answers && err != nil {
				t.Fatalf("a %s code host was refused: %v", kind, err)
			}
			if !answers && (err == nil || !strings.Contains(err.Error(), "activity feed")) {
				t.Fatalf("err = %v, want a %s code host refused for its missing feed", err, kind)
			}
			if len(h.asked) != 0 {
				t.Fatalf("asked %v, want the check to cost no request", h.asked)
			}
		})
	}
}
