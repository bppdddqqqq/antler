package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spf13/pflag"

	"github.com/bppdddqqqq/antler/internal/ci"
	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/internal/tui"
	pkgclient "github.com/bppdddqqqq/antler/pkg/client"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/wiki"
)

// planSections is thoroughly tested on its own. This file tests the three
// lines that CALL it, which is a different thing and was tested by nothing:
// the discriminator it is handed, the note it hands back, and whether the code
// adapter's declaration reaches it at all.
//
// Each of those was mutated by hand with the whole suite still green -- see
// each test's own comment for which mutation it exists to catch.

// tuiStubCode declares a capability set and nothing else. It embeds forge.Code
// so the compiler fills in the methods nothing here calls; the same trick
// internal/tui's fakeCode uses, and for the same reason.
type tuiStubCode struct {
	forge.Code
	caps forge.Capabilities
}

func (c tuiStubCode) Capabilities() forge.Capabilities { return c.caps }

type tuiStubIssues struct {
	tracker.Issues
	caps tracker.Capabilities
}

func (i tuiStubIssues) Capabilities() tracker.Capabilities { return i.caps }

// tuiWiring drives runTUI's real body with the adapters and the program
// stubbed, and records what reached each end of the section planning.
type tuiWiring struct {
	env    *Env
	stdout *bytes.Buffer
	stderr *bytes.Buffer
	opts   tui.Options
	ran    bool
}

// newTUIWiring builds an Env whose CONFIG is real -- assembled from a file on
// disk the way the tool assembles one -- so Config.Sections' own second return
// is what the command is handed rather than a bool a test made up. tuiBlock is
// pasted into that file, so "" is a person who wrote no sections down.
//
// Only the two ends are stubbed: the adapters, because no shipped one declares
// a reviewer filter and only one that does can tell a wired declaration from
// an unwired one, and tui.Run, because a test has no terminal.
func newTUIWiring(t *testing.T, tuiBlock string, codeFeatures ...string) *tuiWiring {
	t.Helper()
	w := &tuiWiring{stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}}
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(fmt.Sprintf(`{
	  "bitbucket": {"project": "PROJ", "repos": ["repo-one"]},
	  "targets": [{"name": "bitbucket", "host": "code.example.invalid",
	               "credentialKey": "svc", "kind": "bitbucket"}]%s
	}`, tuiBlock)), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTLER_CONFIG", path)
	cfg, err := config.Assemble(config.ResolveInput{SkipMarker: true})
	if err != nil {
		t.Fatal(err)
	}
	// FeatureAuthorMine always, because the configuration above names a
	// Bitbucket source and bitbucketv1 declares it since #131. codeFeatures
	// are the ones a test adds on top.
	code := tuiStubCode{caps: forge.Capabilities{
		Verdicts: []string{"approved", "unapproved"},
		Features: append([]string{forge.FeatureAuthorMine}, codeFeatures...),
	}}
	issues := tuiStubIssues{caps: tracker.Capabilities{
		Features: []string{tracker.FeatureRawQuery, tracker.FeatureAssigneeByLogin},
		Language: tracker.LanguageJQL,
	}}
	w.env = &Env{
		Cfg: cfg, Opts: &Options{MaxChars: 6000},
		Stdout: w.stdout, Stderr: w.stderr,
		Stdin: strings.NewReader(""), Store: secret.Fake{"svc": "NOTAREALTOKEN"},
		StdinIsTTY: true,
		// A nil wiki adapter is an organisation with no wiki role, which is
		// what tuiWiki answers for this configuration anyway.
		tuiAdapters: func(string) (forge.Code, tracker.Issues, wiki.Wiki, error) {
			return code, issues, nil, nil
		},
		tuiRun: func(o tui.Options) error {
			w.ran, w.opts = true, o
			return nil
		},
	}
	return w
}

func (w *tuiWiring) run(t *testing.T) error {
	t.Helper()
	return runTUI(w.env, Spec{Name: "tui"}, flagLookup{}, nil)
}

func (w *tuiWiring) titles() []string {
	var out []string
	for _, s := range w.opts.Sections {
		out = append(out, s.Title)
	}
	return out
}

// hideDerivedBlock states no sections and hides the tabs antler derives from
// newTUIWiring's configuration, so a test sees the Overview alone.
const hideDerivedBlock = `,
	  "tui": {"hide": ["HOUSE", "repo-one"]}`

const reviewSectionBlock = `,
	  "tui": {"sections": [
	    {"title": "Review", "role": "code", "code": {"reviewerMine": true, "state": "open"}}
	  ]}`

// D4's refuse half, through the command rather than through planSections.
//
// The mutation this exists to catch: planSectionsAs(declared, originDerived, feat) --
// planning the declared list as a derived one. Every user-written
// unexpressible section would then be silently dropped rather than refused,
// which is the exact inversion D4 is about.
func TestAUserWrittenUnexpressibleSectionStopsTheProgram(t *testing.T) {
	w := newTUIWiring(t, reviewSectionBlock)
	err := w.run(t)
	if err == nil {
		t.Fatalf("antler tui started on a section the code source cannot express; sections reached "+
			"the program as %v. A section somebody wrote down is refused, not dropped", w.titles())
	}
	for _, want := range []string{"Review", "code.reviewerMine"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal %q does not name %q", err.Error(), want)
		}
	}
	if w.ran {
		t.Error("the program was started despite the refusal")
	}
	if w.stderr.Len() != 0 {
		t.Errorf("a refused section also printed a note: %q -- the note is for a dropped one", w.stderr)
	}
}

// D4's drop half through the command, turned over by #122: the note now
// reaches the SCREEN, and still nothing reaches the terminal before the alt
// screen does.
//
// It asserted silence alone while the note was held (#139). Printing it to
// stderr had been measured to cost more than it said: tui.Run takes the alt
// screen, so 320 characters landed on the user's scrollback and three walk
// checks failed -- the alt screen no longer first, a row past the right
// margin, and resize coherence. So there are two mutations this exists to
// catch, one in each direction: printing the notes here again, and dropping
// them on the floor rather than handing them to the program. The tab row
// drawing what arrives in tui.Options.Dropped is internal/tui's
// TestTheDroppedSectionNotesReachTheScreen, which renders the frame; this is
// the half that proves they arrive.
//
// What the silence check catches: a write through the Env's Stdout or Stderr
// (the buffers newTUIWiring hands runTUI), a write straight to the real
// os.Stdout/os.Stderr, and anything printed through the log package's default
// logger -- which also covers log/slog's default handler, since that handler
// writes through the very same default logger rather than opening its own file
// descriptor (verified by mutation: a slog.Info of the note was caught by the
// same stderr capture that catches log.Println).
//
// What it does NOT catch, and cannot: the builtin println, and a write to a
// raw file descriptor opened separately (os.NewFile(2, ...), say). Both write
// straight to fd 1/2 rather than through the os.Stdout/os.Stderr *os.File
// values this test retargets, so catching them needs dup2'ing fd 1 and fd 2
// themselves for the duration of the test. That is not portable to Windows,
// and this module is CGO-free and cross-platform by design -- so this test's
// coverage stops at what Go's own stdlib gives a portable seam for.
func TestADerivedTabIsDroppedAndSaysNothingBeforeTheAltScreen(t *testing.T) {
	// A configuration that fills the ci role with mapped repos, so a CI tab
	// is derived at all and its source failing to open is what drops it.
	b := deriveBoard(t, twoRepos, `{"sections":[]}`)
	b.env.tuiCI = func(string) (ci.CI, error) { return nil, errors.New("cannot open the ci source") }
	w := &tuiWiring{env: b.env, stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}}
	w.env.Stdout, w.env.Stderr = w.stdout, w.stderr
	w.env.tuiRun = func(o tui.Options) error { w.ran, w.opts = true, o; return nil }
	runSilently(t, w)
	got := w.titles()
	if len(got) == 0 || got[0] != "Overview" || slices.Contains(got, "CI") {
		t.Fatalf("sections reached the program as %v, want the Overview first and no CI tab", got)
	}
	want := derivedDroppedNote(config.Section{Title: "CI", Role: config.RoleCI}, "the ci role's source cannot be opened: cannot open the ci source")
	if len(w.opts.Dropped) != 1 || w.opts.Dropped[0].Title != "CI" || w.opts.Dropped[0].Note != want {
		t.Fatalf("the program was handed %+v as dropped, want CI with note %q", w.opts.Dropped, want)
	}
	if w.stderr.Len() != 0 {
		t.Fatalf("the note was printed: %q", w.stderr)
	}
}

// runSilently runs the command with every stream the note could escape
// through watched, and fails if anything reached one before tui.Run.
//
// This package's tests never run in parallel (no t.Parallel anywhere in it)
// and nothing else in it swaps os.Stdout or os.Stderr, which is what makes it
// safe to point both at pipes for the duration of this one call: e.Stdout and
// e.Stderr only catch a write that goes through the Env, and a note could just
// as easily reach the real process streams directly (fmt.Println,
// fmt.Fprintln(os.Stderr, ...)) without touching either buffer. A reviewer
// proved exactly that escape live against this test before this capture
// existed.
func runSilently(t *testing.T, w *tuiWiring) {
	t.Helper()
	restoreStdout := redirectStd(t, &os.Stdout)
	restoreStderr := redirectStd(t, &os.Stderr)

	// log's default writer is resolved once, to the os.Stderr *os.File value
	// at the time this runs -- which is already the pipe redirectStd just
	// installed, so binding it here (rather than trusting log to notice a
	// later reassignment of the os.Stderr variable, which it never does) is
	// what lets a bare log.Println of the note be caught at all. log/slog's
	// default handler writes through this same default logger, so it needs no
	// separate seam.
	originalLogOutput := log.Writer()
	log.SetOutput(os.Stderr)
	t.Cleanup(func() { log.SetOutput(originalLogOutput) })

	if err := w.run(t); err != nil {
		t.Fatalf("antler tui stopped before it took the screen: %v", err)
	}
	if !w.ran {
		t.Fatal("the program was never started")
	}
	if out := w.stderr.String(); out != "" {
		t.Errorf("%q reached the terminal before tui.Run took the alt screen. Anything written "+
			"here lands on the user's scrollback, and the walk fails three checks for it -- "+
			"the note belongs on the tab row, handed over in tui.Options.Dropped", out)
	}
	// The Env's own Stdout IS the stream the TUI draws to: cmd/antler passes
	// os.Stdout as Env.Stdout, and runTUI hands it to tea.WithOutput
	// (internal/tui/run.go). That is exactly why printing the note here,
	// before tui.Run takes the alt screen, would be a defect -- it is not
	// routed to some other buffer by mistake, it is the terminal.
	if out := w.stdout.String(); out != "" {
		t.Errorf("%q reached e.Stdout before tui.Run took the alt screen; the note belongs on "+
			"the tab row, handed over in tui.Options.Dropped", out)
	}
	if real := restoreStdout(); real != "" {
		t.Errorf("%q reached the real os.Stdout before tui.Run took the alt screen -- "+
			"a direct fmt.Println of the note would land here and neither buffer above "+
			"would ever see it", real)
	}
	if real := restoreStderr(); real != "" {
		t.Errorf("%q reached the real os.Stderr before tui.Run took the alt screen -- "+
			"a direct fmt.Fprintln(os.Stderr, ...) of the note would land here and "+
			"neither buffer above would ever see it", real)
	}
}

// redirectStd points *target (os.Stdout or os.Stderr) at the write end of a
// pipe for the rest of the calling test, and returns a func that restores the
// original file and answers everything written to the pipe in the meantime.
//
// A pipe rather than a temp file because a temp file would need its own
// truncate-and-seek dance to be read back mid-test.
//
// The read end is drained by a goroutine from the moment the pipe is
// created, not after the write end is closed: a pipe has a finite kernel
// buffer, and a single write larger than it blocks the writer until
// something reads -- proved with fmt.Printf("%0200000d", 0) where the note
// was once held, which hung until go test's own timeout with the old read-after-close
// approach. Nothing about this test's writer being "already returned by the
// time this is called" saves it from that, because the block happens at
// write time, before this function's caller ever runs. The returned closure
// closes the write end and waits for the drain goroutine to see EOF before
// handing back what it collected, which is what makes the read complete
// rather than racing a goroutine still copying.
func redirectStd(t *testing.T, target **os.File) func() string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("could not open a pipe to guard against a direct write to %v: %v", target, err)
	}
	original := *target
	*target = w
	var buf bytes.Buffer
	drained := make(chan struct{})
	go func() {
		io.Copy(&buf, r)
		close(drained)
	}()
	closed := false
	t.Cleanup(func() {
		if !closed {
			w.Close()
		}
		*target = original
	})
	return func() string {
		t.Helper()
		w.Close()
		closed = true
		*target = original
		<-drained
		r.Close()
		return buf.String()
	}
}

// The dashboard's two query seams reach the program, and are the ones this
// package owns. internal/tui's own suite hands its screens stubs for both, so
// nothing there would notice runTUI passing nil -- every issues tab would fail
// with "no Jira source", and a section naming its repositories would refuse.
func TestTheDashboardIsHandedItsQuerySeams(t *testing.T) {
	w := newTUIWiring(t, "")
	if err := w.run(t); err != nil {
		t.Fatal(err)
	}
	if w.opts.SectionIssues == nil || w.opts.RepoFor == nil {
		t.Fatalf("SectionIssues set=%v RepoFor set=%v; runTUI must hand both over",
			w.opts.SectionIssues != nil, w.opts.RepoFor != nil)
	}
	q, err := w.opts.SectionIssues(config.Section{Title: "Assigned to me", Role: config.RoleIssues, Issues: config.IssuesSection{Mine: true}})
	if err != nil || q.Raw != pkgclient.MineJQL(false, "", "") {
		t.Errorf("an assigned-to-me section became %+v (err %v); on a raw-query tracker it is antler mine's JQL", q, err)
	}
	ref, err := w.opts.RepoFor("repo-two")
	if err != nil || ref.String() != "PROJ/repo-two" {
		t.Errorf("RepoFor(repo-two) = %q (err %v), want it resolved against the configured project as --repo is", ref, err)
	}
}

// The planner seam reaches the program. TestTheTUIsCreateSendsWhatPrCreateWould
// calls the method directly, so it would stay green with runTUI never handing
// it over -- and internal/tui refuses every create when it is nil, so C would
// fail on every branch with nothing here noticing.
func TestTheTUIIsHandedThePRCreatePlanner(t *testing.T) {
	w := newTUIWiring(t, "")
	if err := w.run(t); err != nil {
		t.Fatal(err)
	}
	if w.opts.PlanPRCreate == nil {
		t.Fatal("runTUI handed the program no PlanPRCreate; every TUI create would be refused")
	}
}

func TestTheTUIIsHandedThePRCreateDefaults(t *testing.T) {
	w := newTUIWiring(t, "")
	if err := w.run(t); err != nil {
		t.Fatal(err)
	}
	if w.opts.PRCreateDefaults == nil {
		t.Fatal("runTUI handed the program no PRCreateDefaults; every pull-request template would open empty")
	}
}

func TestTheTUIIsHandedTheIssueCreatePlanner(t *testing.T) {
	w := newTUIWiring(t, "")
	if err := w.run(t); err != nil {
		t.Fatal(err)
	}
	if w.opts.PlanIssueCreate == nil {
		t.Fatal("runTUI handed the program no PlanIssueCreate; every TUI issue create would be refused")
	}
}

func TestTheTUIIsHandedTheIssueCreateDefaults(t *testing.T) {
	w := newTUIWiring(t, "")
	if err := w.run(t); err != nil {
		t.Fatal(err)
	}
	if w.opts.IssueCreateDefaults == nil {
		t.Fatal("runTUI handed the program no IssueCreateDefaults; every issue template would open empty")
	}
}

// The mutation this exists to catch: never populating feat.code.
//
// Written before any shipped adapter declared a reviewer feature, when
// nothing a configuration could produce told the two apart; the declaration
// is still checked against a test adapter, so the check does not depend on
// which shipped adapters declare what. Unwired, a user's reviewer section
// would be refused on a host that can answer it, with a green suite and a
// correct-looking declaration in the adapter.
func TestTheCodeAdaptersDeclarationReachesTheSectionCheck(t *testing.T) {
	// The declaration must reach a section the person wrote down.
	w := newTUIWiring(t, reviewSectionBlock, forge.FeatureReviewerMine)
	if err := w.run(t); err != nil {
		t.Fatalf("a user's reviewerMine section was refused against an adapter declaring it: %v", err)
	}
	// After the Overview and the tabs derived from the configuration, which a declared
	// list adds to rather than replaces.
	if got := w.titles(); !slices.Equal(got, []string{"Overview", "HOUSE", "repo-one", "Review"}) {
		t.Fatalf("sections reached the program as %v, want the one that was written down", got)
	}
}

// tuiAdapterSet's own error handling, which the tests above cannot reach:
// they fill Env.tuiAdapters, and that seam replaces the whole body.
//
// The mutation this exists to catch is dropping any one of the three
// errors -- `issuesAdapter, _, _ := e.issues(...)` and its two siblings. Each
// compiles, and each left the whole suite green. A role that is FILLED and
// cannot be served is a real fault: swallowed, the program would start with a
// nil adapter for a role the organisation claims, and every screen of it
// would fail on Enter with nothing saying why. It used to stop the program;
// now the rest opens and the error is that role's reason, which its menu
// shows -- so a swallowed one is a reason missing, and the case fails.
//
// Each case fails exactly one role and leaves the ones constructed before it
// working, so the reason can only have come from the line under test -- a
// case that broke everything would pass with two of the three swallowing.
func TestTuiAdapterSetReportsEveryAdapterFailure(t *testing.T) {
	jiraSource := config.Source{Name: "a-jira", Kind: "jira",
		Host: "jira.example.invalid", CredentialKey: "k"}
	bitbucketSource := config.Source{Name: "a-bitbucket", Kind: "bitbucket",
		Host: "code.example.invalid", CredentialKey: "k"}
	envFor := func(roles map[config.Role]config.Source) *Env {
		return &Env{
			Opts:  &Options{},
			Store: secret.Fake{"k": "NOTAREALTOKEN"},
			Cfg: &config.Config{Resolution: &config.Resolution{
				Org: "an-org", Roles: roles,
			}},
		}
	}

	for _, tc := range []struct {
		name  string
		roles map[config.Role]config.Source
		role  config.Role
		// wants is what the reason must name, the failing role among it, so
		// a message from another line cannot satisfy the case.
		wants []string
	}{
		// Each role is FILLED, by a source whose kind has no adapter for
		// it. An unfilled one is not an error at all (below), so it would
		// grade nothing.
		{"the code role is filled by a source that cannot serve it", map[config.Role]config.Source{
			config.RoleCode: jiraSource, config.RoleIssues: jiraSource,
		}, config.RoleCode, []string{"a-jira", "code"}},
		{"the issues role is filled by a source that cannot serve it", map[config.Role]config.Source{
			config.RoleCode: bitbucketSource, config.RoleIssues: bitbucketSource,
		}, config.RoleIssues, []string{"a-bitbucket", "issues"}},
		{"the wiki role is filled by a source that cannot serve it", map[config.Role]config.Source{
			config.RoleCode: bitbucketSource, config.RoleIssues: jiraSource,
			config.RoleWiki: bitbucketSource,
		}, config.RoleWiki, []string{"a-bitbucket", "wiki"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, issuesAdapter, wikiAdapter, unopened, err := envFor(tc.roles).tuiAdapterSet()
			if err != nil {
				t.Fatalf("a role that cannot open stopped the rest: %v", err)
			}
			why := unopened[tc.role]
			if why == "" {
				t.Fatalf("tuiAdapterSet gave no reason for the %s role (code=%v issues=%v wiki=%v). "+
					"A swallowed construction error hands the program a nil adapter for a "+
					"role the organisation claims, with nothing to say why", tc.role,
					code != nil, issuesAdapter != nil, wikiAdapter != nil)
			}
			for _, want := range tc.wants {
				if !strings.Contains(why, want) {
					t.Errorf("the reason %q does not name %q, so it came from another line", why, want)
				}
			}
			if len(unopened) != 1 {
				t.Errorf("reasons for %d roles, want the one that failed: %v", len(unopened), unopened)
			}
		})
	}
	// With nothing opened at all there is no rest to open: that is refused,
	// as an organisation filling nothing is.
	t.Run("every role fails", func(t *testing.T) {
		_, _, _, _, err := envFor(map[config.Role]config.Source{config.RoleCode: jiraSource}).tuiAdapterSet()
		if err == nil || !strings.Contains(err.Error(), "a-jira") {
			t.Fatalf("an organisation none of whose roles opens started with nothing to show: %v", err)
		}
	})

	// E4: a role the organisation does not fill is a nil adapter and NOT an
	// error, for the acting organisation as for any other -- a Jira-only
	// organisation is an ordinary one. Whether a section needed the role is
	// planSections' question, and runTUI refuses one filling none.
	for _, tc := range []struct {
		name                 string
		roles                map[config.Role]config.Source
		wantCode, wantIssues bool
	}{
		{"only the issues role", map[config.Role]config.Source{config.RoleIssues: jiraSource}, false, true},
		{"only the code role", map[config.Role]config.Source{config.RoleCode: bitbucketSource}, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, issuesAdapter, wikiAdapter, unopened, err := envFor(tc.roles).tuiAdapterSet()
			if err != nil || len(unopened) != 0 {
				t.Fatalf("tuiAdapterSet refused an organisation for a role it does not fill: %v %v", err, unopened)
			}
			if (code != nil) != tc.wantCode || (issuesAdapter != nil) != tc.wantIssues || wikiAdapter != nil {
				t.Fatalf("code=%v issues=%v wiki=%v", code != nil, issuesAdapter != nil, wikiAdapter != nil)
			}
		})
	}

	// The control: an organisation the set CAN be built for, so the three
	// cases above fail for the reason each claims rather than because
	// nothing here ever succeeds.
	t.Run("a fillable organisation", func(t *testing.T) {
		code, issuesAdapter, wikiAdapter, unopened, err := envFor(map[config.Role]config.Source{
			config.RoleCode: bitbucketSource, config.RoleIssues: jiraSource,
		}).tuiAdapterSet()
		if err != nil || len(unopened) != 0 {
			t.Fatalf("tuiAdapterSet refused an organisation it can serve: %v %v", err, unopened)
		}
		if code == nil || issuesAdapter == nil {
			t.Fatalf("code=%v issues=%v; both roles are filled", code != nil, issuesAdapter != nil)
		}
		// An unfilled wiki role is nil and NOT an error, which is tuiWiki's
		// own design and what lets the menu leave that row out.
		if wikiAdapter != nil {
			t.Errorf("an unfilled wiki role produced an adapter (%T)", wikiAdapter)
		}
	})
}

// The History and Activity rows draw each entry with the commands' own
// formatters, so the pane and `antler issue history` / `antler pr activity`
// cannot come to disagree about what changed. Nil would leave both rows
// unoffered with every TUI test green, since those hand in stand-ins.
func TestTheTUIDrawsHistoryAndActivityWithTheCommandsFormatters(t *testing.T) {
	w := newTUIWiring(t, "")
	if err := w.run(t); err != nil {
		t.Fatal(err)
	}
	if w.opts.HistoryLines == nil || w.opts.ActivityLine == nil {
		t.Fatal("the TUI was handed no history or activity formatter")
	}
	ch := tracker.Change{When: "2026-10-14T09:12:00.000+0200", Author: tracker.User{DisplayName: "Sample, Pat"},
		Items: []tracker.ChangeItem{{Field: "status", From: "Open", To: "Done"}}}
	if got, want := w.opts.HistoryLines(ch), historyLines(ch); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("history: the TUI draws %q, the command prints %q", got, want)
	}
	// Activity is the one place the two differ, and only in the stamp: the
	// command prints the --since cursor, which a pane cannot hand to a flag,
	// so the pane prints the minute a person reads.
	ev := forge.Activity{When: time.Date(2026, 10, 14, 7, 12, 0, 0, time.UTC), Actor: forge.User{DisplayName: "Pat"}, Kind: "approved"}
	if got, want := w.opts.ActivityLine(ev), activityLineAt(ev, displayStamp(ev.When)); got != want {
		t.Errorf("activity: the TUI draws %q, want the command's line with a display stamp, %q", got, want)
	}
	if got := w.opts.ActivityLine(ev); strings.Contains(got, ev.When.UTC().Format(cursorLayout)) {
		t.Errorf("activity: the TUI draws the cursor: %q", got)
	}
}

// Mouse capture is off unless asked for (G-P1): it bought the wheel and cost
// every plain drag its text selection, so it is now something a person turns
// on -- tui.mouse: true in the configuration, or --mouse for one run.
func TestTheMouseIsOffUnlessAskedFor(t *testing.T) {
	mouseFlag := func(on bool) flagLookup {
		fs := pflag.NewFlagSet("tui", pflag.ContinueOnError)
		fs.Bool("mouse", false, "")
		if on {
			if err := fs.Set("mouse", "true"); err != nil {
				t.Fatal(err)
			}
		}
		return flagLookup{fs}
	}
	for _, c := range []struct {
		name  string
		block string
		flag  bool
		want  bool
	}{
		{"nothing said", hideDerivedBlock, false, false},
		{"tui.mouse: true", `,
	  "tui": {"hide": ["HOUSE", "repo-one"], "mouse": true}`, false, true},
		{"tui.mouse: false", `,
	  "tui": {"hide": ["HOUSE", "repo-one"], "mouse": false}`, false, false},
		{"--mouse", hideDerivedBlock, true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newTUIWiring(t, c.block)
			if err := runTUI(w.env, Spec{Name: "tui"}, mouseFlag(c.flag), nil); err != nil {
				t.Fatal(err)
			}
			if w.opts.Mouse != c.want {
				t.Fatalf("mouse capture is %v, want %v", w.opts.Mouse, c.want)
			}
		})
	}
}

// G-S1: text typed for a write that did not go out is kept under the state
// directory -- antler/drafts, beside the seen file -- and filed under the
// acting organisation's name, so another clone of it offers the same draft.
// internal/tui cannot ask internal/state where that is
// (TestTheTUICannotAdvanceASeenMark), so runTUI says.
func TestRunTUIKeepsDraftsUnderTheStateDirectory(t *testing.T) {
	w := newTUIWiring(t, hideDerivedBlock)
	seen := filepath.Join(t.TempDir(), "seen.json")
	t.Setenv("ANTLER_STATE", seen)
	if err := w.run(t); err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(filepath.Dir(seen), "drafts"); w.opts.Drafts.Dir != want {
		t.Fatalf("drafts are kept in %q, want %q", w.opts.Drafts.Dir, want)
	}
	if r := w.env.Cfg.Resolution; r == nil || w.opts.Drafts.Org != r.Org {
		t.Fatalf("drafts are filed under %q, want the acting organisation (resolution %+v)", w.opts.Drafts.Org, r)
	}
}

// A role filled by a source that cannot be opened no longer stops antler tui
// (parked from P3-B): code on a Bitbucket Cloud source, which no adapter
// serves, used to refuse the whole program at start. The rest opens; the role
// is handed over with its reason -- the command line's own words for that
// source -- which its menu shows; and a section reading it, written or
// derived, is dropped with that reason rather than refusing the board.
func TestARoleThatCannotOpenDoesNotStopTheTUI(t *testing.T) {
	w := newTUIWiring(t, reviewSectionBlock)
	w.env.tuiAdapters = nil
	roles := w.env.Cfg.Resolution.Roles
	code := roles[config.RoleCode]
	code.Contract = "bitbucket-cloud"
	roles[config.RoleCode] = code
	roles[config.RoleIssues] = config.Source{Name: "a-jira", Kind: "jira", Host: "jira.example.invalid", CredentialKey: "svc"}
	if err := w.run(t); err != nil {
		t.Fatalf("a code role that cannot open stopped antler tui: %v", err)
	}
	if w.opts.Code != nil || w.opts.Issues == nil {
		t.Fatalf("code=%v issues=%v: want the code role unopened and the rest open", w.opts.Code != nil, w.opts.Issues != nil)
	}
	why := w.opts.Unopened[config.RoleCode]
	if !strings.Contains(why, `under contract "bitbucket-cloud", which cannot fill the code role in this build`) {
		t.Fatalf("the code role's reason is %q, want the command line's words for its source", why)
	}
	var review string
	for _, d := range w.opts.Dropped {
		if d.Title == "Review" {
			review = d.Note
		}
	}
	if !strings.Contains(review, "bitbucket-cloud") {
		t.Fatalf("the Review section was not dropped with the reason; dropped %+v, sections %v", w.opts.Dropped, w.titles())
	}
}

// --pr asks for the code role by name, so a code role that cannot be opened
// refuses it -- with why, not as a role this organisation does not fill.
func TestPROnARoleThatCannotOpenSaysWhy(t *testing.T) {
	w := newTUIWiring(t, hideDerivedBlock)
	w.env.tuiAdapters = nil
	roles := w.env.Cfg.Resolution.Roles
	code := roles[config.RoleCode]
	code.Contract = "bitbucket-cloud"
	roles[config.RoleCode] = code
	roles[config.RoleIssues] = config.Source{Name: "a-jira", Kind: "jira", Host: "jira.example.invalid", CredentialKey: "svc"}
	fs := pflag.NewFlagSet("tui", pflag.ContinueOnError)
	fs.String("pr", "", "")
	fs.String("issue", "", "")
	fs.String("repo", "", "")
	if err := fs.Set("pr", "823"); err != nil {
		t.Fatal(err)
	}
	err := runTUI(w.env, Spec{Name: "tui"}, flagLookup{fs}, nil)
	if err == nil || !strings.Contains(err.Error(), "--pr: the code role's source cannot be opened") ||
		!strings.Contains(err.Error(), "bitbucket-cloud") {
		t.Fatalf("--pr on an unopened code role: %v", err)
	}
}
