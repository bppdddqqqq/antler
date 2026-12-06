package tui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

// G-S3: an error has to be readable. A write failure was one line cut at the
// edge with no ellipsis and its newlines flattened, `y` copied the status
// text rather than the error, and a panel's error was one truncated line
// ("could not be read: ANTLER_HTTP_").

// err409 three lines long, the first too long for an 80-column modal: what a
// merge check refusing looks like.
var mergeCheck409 = errors.New("HTTP 409 from code.invalid: the pull request cannot be merged until its merge checks pass:\n" +
	"  - it needs 2 approvals and has 1\n" +
	"  - the build on feature/x has not passed")

// longErr is an error that wraps over many lines at any width a test uses,
// its last words the ones a cut would lose.
func longErr(lines int) error {
	var b strings.Builder
	for i := 1; i <= lines; i++ {
		fmt.Fprintf(&b, "line %d of a long refusal that goes on past the edge of an eighty column terminal\n", i)
	}
	b.WriteString("THE LAST WORDS")
	return errors.New(b.String())
}

func failedModal(t *testing.T, err error) model {
	t.Helper()
	opts, _ := writerOptsFailing(t, nil, err)
	m := onPRsLanded(t, opts, &fakeCode{prs: []forge.PullRequest{{ID: 823, Title: "x", State: "OPEN"}}})
	m.width, m.height = 80, 24
	m = drive(t, m, rune1('v'))
	m = drive(t, m, rune1('y'))
	if m.modal == nil || m.modal.state != modalFailed {
		t.Fatalf("modal = %+v, want the failure", m.modal)
	}
	return m
}

// The modal wraps an error to its width over as many lines as it needs, its
// own line breaks kept, nothing cut.
func TestTheModalWrapsAFailureToItsWidth(t *testing.T) {
	m := failedModal(t, mergeCheck409)
	rows := m.modalRows(80)
	text := ansi.ReplaceAllString(strings.Join(rows, "\n"), "")
	for _, want := range []string{"merge checks pass:", "- it needs 2 approvals and has 1", "- the build on feature/x has not passed"} {
		if !strings.Contains(text, want) {
			t.Errorf("the modal lost %q:\n%s", want, text)
		}
	}
	for i, r := range rows {
		if w := len([]rune(ansi.ReplaceAllString(r, ""))); w != 80 {
			t.Errorf("row %d is %d cells, want 80: %q", i, w, r)
		}
	}
}

// Taller than the modal, it scrolls, and the line where it is cut says so.
func TestATallFailureScrollsAndSaysWhereItIsCut(t *testing.T) {
	m := failedModal(t, longErr(40))
	s := &session{t: t, m: m, width: 80, height: 24}
	s.assertFrame(t)
	sc := s.screen()
	if sc.contains("THE LAST WORDS") {
		t.Fatalf("forty lines fit an 80x24 modal?\n%s", sc)
	}
	if !sc.contains("…") {
		t.Fatalf("the cut is not marked:\n%s", sc)
	}
	for i := 0; i < 80 && !s.screen().contains("THE LAST WORDS"); i++ {
		s.press("down")
	}
	if !s.screen().contains("THE LAST WORDS") {
		t.Fatalf("scrolling never reached the end:\n%s", s.screen())
	}
	if s.m.modal == nil {
		t.Fatal("scrolling closed the modal")
	}
	s.assertFrame(t)
}

// The frame on record: a three-line 409 from a merge, in the modal, at 80
// columns -- driven to the failure the way a person gets there.
//
// Regenerate with: go test ./internal/tui/ -run TestTheMergeFailureModalLooksLikeThis -update
func TestTheMergeFailureModalLooksLikeThis(t *testing.T) {
	writer, _ := writerOptsFailing(t, nil, mergeCheck409)
	opts := demoOptions(t)
	opts.NewWriter = writer.NewWriter
	s := newSession(t, opts, 80, 24)
	s.press("2", "j", "enter", "m")
	s.typeIn("yes")
	s.press("enter")
	if s.m.modal == nil || s.m.modal.state != modalFailed {
		t.Fatalf("modal = %+v, want the merge refused", s.m.modal)
	}
	sc := s.screen()
	s.assertFrame(t)
	sc.assertMatchesGolden(t, "merge-failed-modal")
}

// y in the failed modal copies the whole error -- every line of it -- and
// leaves the modal open.
func TestYInAFailedModalCopiesTheWholeError(t *testing.T) {
	m := failedModal(t, mergeCheck409)
	var copied string
	m.opts.copyFn = func(text string) (string, error) { copied = text; return "pbcopy", nil }
	m = drive(t, m, rune1('y'))
	if copied != mergeCheck409.Error() {
		t.Fatalf("copied %q, want the whole error", copied)
	}
	if m.modal == nil {
		t.Fatal("y closed the modal")
	}
}

// failedRead is a session on a pull-request list whose read failed with err.
func failedRead(t *testing.T, err error, width, height int) *session {
	t.Helper()
	opts := demoOptions(t)
	opts.Code = &fakeCode{err: err}
	s := newSession(t, opts, width, height)
	s.press("2", "j", "enter")
	return s
}

// ! opens the last error in full in a detail pane, from wherever it was
// raised, and Esc comes back.
func TestBangOpensTheLastErrorInFull(t *testing.T) {
	s := failedRead(t, longErr(6), 80, 24)
	if s.m.err == nil {
		t.Fatal("the read failure raised no banner")
	}
	s.press("!")
	if c := s.m.current(); c == nil || c.Name != "error" {
		t.Fatalf("! opened %+v, want the error", c)
	}
	sc := s.screen()
	s.assertFrame(t)
	if !sc.contains("THE LAST WORDS") || !sc.contains("line 6 of a long refusal") {
		t.Fatalf("the error is not shown in full:\n%s", sc)
	}
	s.press("esc")
	if c := s.m.current(); c == nil || c.Name != "prs" {
		t.Fatalf("Esc left %+v on top, want the list the error was raised on", c)
	}
}

// With nothing failed, ! says so rather than opening an empty pane.
func TestBangWithNoErrorSaysSo(t *testing.T) {
	s := newSession(t, demoOptions(t), 80, 24)
	s.press("!")
	if c := s.m.current(); c != nil && c.Name == "error" {
		t.Fatal("! opened an error screen with no error")
	}
	if !strings.Contains(s.m.status, "no error") {
		t.Fatalf("status = %q", s.m.status)
	}
}

// The status line names the key while an error is on show, and stops once
// it is not.
func TestTheStatusLineMentionsBangWhileAnErrorIsShown(t *testing.T) {
	s := failedRead(t, errTest, 80, 24)
	if row := ansi.ReplaceAllString(s.m.statusRow(80), ""); !strings.Contains(row, "! error") {
		t.Fatalf("status row = %q, want it to name !", row)
	}
	ok := newSession(t, demoOptions(t), 80, 24)
	ok.press("2", "j", "enter")
	if row := ansi.ReplaceAllString(ok.m.statusRow(80), ""); strings.Contains(row, "! error") {
		t.Fatalf("status row = %q with no error on show", row)
	}
}

// y copies the full error when an error is what is shown -- not "read
// failed", which is what it copied -- and the command when a hint is.
func TestYCopiesTheFullErrorWhenOneIsShown(t *testing.T) {
	err := longErr(3)
	opts := demoOptions(t)
	opts.Code = &fakeCode{err: err}
	var copied string
	opts.copyFn = func(text string) (string, error) { copied = text; return "pbcopy", nil }
	s := newSession(t, opts, 80, 24)
	s.press("2", "j", "enter", "y")
	if copied != err.Error() {
		t.Fatalf("y copied %q, want the whole error", copied)
	}
	s.press("!")
	copied = ""
	s.press("y")
	if copied != err.Error() {
		t.Fatalf("y on the error view copied %q, want the whole error", copied)
	}
}

// The banner is still one line, but a cut says so.
func TestTheBannerSaysWhereItIsCut(t *testing.T) {
	s := failedRead(t, longErr(2), 80, 24)
	sc := s.screen()
	// The banner is the row under the panes, not the list's own error row
	// inside its frame.
	banner := ""
	for _, r := range sc {
		if strings.HasPrefix(r, "  line 1 of a long refusal") {
			banner = r
		}
	}
	if !strings.Contains(banner, "…") {
		t.Fatalf("the cut banner has no ellipsis: %q\n%s", banner, sc)
	}
	s.assertFrame(t)
}

// A list's own error row wraps over the room its pane has, rather than one
// line cut at the edge.
func TestAListsErrorWrapsInItsPane(t *testing.T) {
	s := failedRead(t, longErr(3), 80, 24)
	sc := s.screen()
	s.assertFrame(t)
	if !sc.contains("THE LAST WORDS") {
		t.Fatalf("the list's error was cut short:\n%s", sc)
	}
}

// The Overview's panel errors wrap to the panel's height, at both of its
// layouts, and a panel too short for the whole of one says where it is cut.
//
// Regenerate with: go test ./internal/tui/ -run TestAnOverviewPanelWrapsItsError -update
func TestAnOverviewPanelWrapsItsError(t *testing.T) {
	for _, tc := range []struct {
		golden string
		w, h   int
		// whole is whether the panel has the room for all of it; one that
		// has not must say where it is cut.
		whole bool
	}{
		{"overview-error-60x16", 60, 16, false},
		{"overview-error-110x30", 110, 30, true},
	} {
		t.Run(tc.golden, func(t *testing.T) {
			opts := overviewOptions(t)
			opts.OverviewWork = func(context.Context) (OverviewWork, error) {
				return OverviewWork{}, errors.New("ANTLER_HTTP_REPLAY: no recording for GET " +
					"/rest/api/2/search?jql=assignee%3DcurrentUser(); record one with ANTLER_HTTP_RECORD, " +
					"or run without --fixtures")
			}
			s := ovSession(t, opts, tc.w, tc.h)
			sc := s.screen()
			sc.assertWellFormed(t, tc.w, tc.h)
			s.assertFrame(t)
			if !sc.contains("could not be read:") || !sc.contains("ANTLER_HTTP_REPLAY:") {
				t.Errorf("the panel's error is not on screen:\n%s", sc)
			}
			if tc.whole && !sc.contains("--fixtures") {
				t.Errorf("a panel with the room cut its error short:\n%s", sc)
			}
			if !tc.whole && !sc.contains("…") {
				t.Errorf("a panel too short for its error does not say it is cut:\n%s", sc)
			}
			sc.assertMatchesGolden(t, tc.golden)
		})
	}
}

var _ = bytes.Buffer{}

// The Overview's reads never raise the banner -- one organisation's refused
// credential must not cover another's rows -- so a panel's error is the one
// error on show there, and ! opens it in full, from the focused widget.
func TestBangOnTheOverviewOpensAPanelsError(t *testing.T) {
	opts := overviewOptions(t)
	refusal := longErr(4)
	opts.OverviewWork = func(context.Context) (OverviewWork, error) { return OverviewWork{}, refusal }
	s := ovSession(t, opts, 60, 16)
	if row := ansi.ReplaceAllString(s.m.statusRow(60), ""); !strings.Contains(row, "! error") {
		t.Fatalf("status row = %q, want it to name ! with a panel's error on show", row)
	}
	s.press("tab") // My PRs, whose only row is the error
	s.press("!")
	if c := s.m.current(); c == nil || c.Name != "error" {
		t.Fatalf("! opened %+v, want the panel's error", c)
	}
	if sc := s.screen(); !sc.contains("THE LAST WORDS") {
		t.Fatalf("the panel's error is not shown in full:\n%s", sc)
	}
}

// An error that is the row under the cursor is already on show, whole, in its
// pane -- a widget's full screen shows it in the detail pane too -- so the
// status line does not spend its room naming ! for it: at 60 columns that
// cost the breadcrumb (found by the pty walk on the replay corpus). ! and y
// still act on the row.
func TestAnErrorRowUnderTheCursorDoesNotCrowdTheStatusLine(t *testing.T) {
	opts := overviewOptions(t)
	opts.OverviewNeeds = func(context.Context) (NotificationReport, error) { return NotificationReport{}, longErr(2) }
	s := ovSession(t, opts, 60, 16)
	s.press("enter")
	if c := s.m.current(); c == nil || c.Name != "widget" {
		t.Fatalf("Enter opened %+v, want the widget full screen", c)
	}
	row := ansi.ReplaceAllString(s.m.statusRow(60), "")
	if !strings.Contains(row, "› Needs you") || strings.Contains(row, "! error") {
		t.Fatalf("status row = %q, want the breadcrumb and no ! hint", row)
	}
	if !s.screen().contains("THE LAST WORDS") {
		t.Fatalf("the error row's detail does not show it whole:\n%s", s.screen())
	}
	s.assertFrame(t)
	s.press("!")
	if c := s.m.current(); c == nil || c.Name != "error" {
		t.Fatalf("! on the error row opened %+v", c)
	}
}

// The hint is a key, so it goes with the keys -- the part of the row that is
// cut first -- and never costs the breadcrumb or the status their room. In
// the status text it did: on a widget's full screen at 60 columns under the
// replay marker, a banner's "read failed — ! shows it" cut "› Needs you"
// (found by the pty walk).
func TestTheBangHintIsAKeyAndCostsTheBreadcrumbNothing(t *testing.T) {
	opts := overviewOptions(t)
	opts.Replaying = "fixtures"
	s := ovSession(t, opts, 60, 30)
	s.press("enter")
	s.m.err, s.m.status = errTest, "read failed"
	// The breadcrumb's last screen, the status and `? help`, which is kept
	// before anything (G-S5): the crumb gives up "Overview" for it, and the
	// `! error` key goes before the crumb's last screen does.
	row := ansi.ReplaceAllString(s.m.statusRow(60), "")
	if !strings.Contains(row, "› Needs you") || !strings.Contains(row, "read failed") || !strings.Contains(row, "? help") {
		t.Fatalf("status row = %q, want the breadcrumb's last screen, the status and ? help", row)
	}
	// Where the keys have room, it is the first of them.
	if row := ansi.ReplaceAllString(s.m.statusRow(100), ""); !strings.Contains(row, "read failed   ! error  ") {
		t.Fatalf("status row = %q, want ! named first among the keys", row)
	}
}

// On the Overview `y` was refused with every other acting key, so a late
// failure -- "… failed: … — press ! to see it" -- or a panel's error could be
// copied only by `!` first. `y` copies the error on show there as it does
// everywhere else (P4-A's rule); with none on show the Overview is still for
// looking.
func TestYOnTheOverviewCopiesTheErrorOnShow(t *testing.T) {
	var copied string
	opts := overviewOptions(t)
	opts.copyFn = func(text string) (string, error) { copied = text; return "pbcopy", nil }
	s := ovSession(t, opts, 100, 30)
	s.press("y")
	if copied != "" || s.m.status != overviewForLooking {
		t.Fatalf("with no error y copied %q, status %q; the Overview is for looking", copied, s.m.status)
	}
	// A late failure, as lateOutcome leaves it.
	late := longErr(2)
	s.m.outcome, s.m.outcomeErr, s.m.status = "approve #823 failed: line 1 — press ! to see it", late, "approve #823 failed"
	s.press("y")
	if copied != late.Error() {
		t.Fatalf("y on the Overview after a late failure copied %q, want the whole error", copied)
	}
	// A panel's error.
	copied = ""
	opts = overviewOptions(t)
	opts.copyFn = func(text string) (string, error) { copied = text; return "pbcopy", nil }
	refusal := longErr(3)
	opts.OverviewWork = func(context.Context) (OverviewWork, error) { return OverviewWork{}, refusal }
	s = ovSession(t, opts, 100, 30)
	s.press("y")
	if copied != refusal.Error() {
		t.Fatalf("y on the Overview with a panel's error on show copied %q", copied)
	}
}
