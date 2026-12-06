package tui

import (
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

// G-S2: Esc while a write is "sending..." closes the modal, and the outcome
// that lands afterwards used to have no handler -- a 500 vanished, and a
// success skipped the cache invalidation, so the screen showed the old state
// and invited a second approve.

// sendingThenEsc opens key's write on #823, confirms it, and closes the
// modal while it is sending. It answers the model and the write still in
// flight, which a test delivers when it chooses.
func sendingThenEsc(t *testing.T, m model, key rune) (model, tea.Cmd) {
	t.Helper()
	m = drive(t, m, rune1(key))
	if m.modal == nil || m.modal.state != modalConfirm {
		t.Fatalf("modal = %+v, want the confirmation", m.modal)
	}
	next, send := m.Update(rune1('y'))
	m = next.(model)
	if m.modal == nil || m.modal.state != modalRunning || send == nil {
		t.Fatalf("modal = %+v, want it sending", m.modal)
	}
	m = drive(t, m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.modal != nil {
		t.Fatal("Esc did not close the sending modal")
	}
	return m, send
}

// land delivers what an in-flight write answers, and everything that sets off.
func land(t *testing.T, m model, send tea.Cmd) model {
	t.Helper()
	for _, msg := range runCmd(t, send) {
		m = drive(t, m, msg)
	}
	return m
}

func onPRsLanded(t *testing.T, opts Options, code *fakeCode) model {
	t.Helper()
	opts.Code = code
	m, _ := onPRs(t, opts, "open")
	next, _ := m.Update(loadedMsg{key: m.listKey, value: code.prs})
	return next.(model)
}

func TestALateFailureReachesTheStatusLine(t *testing.T) {
	opts, _ := writerOptsFailing(t, nil, err409)
	m := onPRsLanded(t, opts, &fakeCode{prs: []forge.PullRequest{{ID: 823, Title: "x", State: "OPEN"}}})
	m, send := sendingThenEsc(t, m, 'v')
	m = land(t, m, send)
	for _, want := range []string{"approve #823 failed", "HTTP 409", "press ! to see it"} {
		if !strings.Contains(m.status, want) {
			t.Fatalf("status = %q, want it to say %q", m.status, want)
		}
	}
	// Every read that lands re-describes the screen. Said once, the failure
	// would be gone with the next one; it is held until the person moves on.
	m = drive(t, m, loadedMsg{key: m.listKey, value: []forge.PullRequest{{ID: 823, Title: "x", State: "OPEN"}}})
	if !strings.Contains(m.status, "approve #823 failed") {
		t.Fatalf("a read landing replaced the failure: status = %q", m.status)
	}
	m = drive(t, m, rune1('r'))
	if strings.Contains(m.status, "approve #823 failed") {
		t.Fatalf("status = %q after a key; the screen's own description is back once the person moves on", m.status)
	}
}

// A success that lands after Esc forgets what it made stale and asks for the
// screen again, exactly as one landing in the open modal does.
func TestALateSuccessInvalidatesAndRefetches(t *testing.T) {
	opts, _ := writerOpts(t, nil)
	code := &fakeCode{prs: []forge.PullRequest{{ID: 823, Title: "x", State: "OPEN"}}}
	m := onPRsLanded(t, opts, code)
	m.cache.put(prKey("", testRepo(), "823"), &forge.PullRequest{ID: 823, Title: "stale"})
	m, send := sendingThenEsc(t, m, 'v')
	before := code.calls
	m = land(t, m, send)
	if !strings.Contains(m.status, "approve #823 sent") {
		t.Fatalf("status = %q, want it to say the write went out", m.status)
	}
	if v, _, ok := m.cache.get(prKey("", testRepo(), "823")); ok {
		if p, _ := v.(*forge.PullRequest); p != nil && p.Title == "stale" {
			t.Fatal("the late success left the pull request it changed in the cache")
		}
	}
	if code.calls <= before {
		t.Fatalf("the list was not asked for again (%d reads, %d before)", code.calls, before)
	}
}

// The outcome is the write's whatever is open when it lands: a second
// write's modal must neither swallow it nor take it for its own.
func TestALateOutcomeLandsBesideAnotherOpenModal(t *testing.T) {
	opts, _ := writerOptsFailing(t, nil, err409)
	m := onPRsLanded(t, opts, &fakeCode{prs: []forge.PullRequest{{ID: 823, Title: "x", State: "OPEN"}}})
	m, send := sendingThenEsc(t, m, 'v')
	m = drive(t, m, rune1('X'))
	if m.modal == nil || m.modal.spec.Action != "needs-work" {
		t.Fatalf("modal = %+v, want the second write's", m.modal)
	}
	m = land(t, m, send)
	if m.modal == nil || m.modal.state != modalConfirm || m.modal.spec.Action != "needs-work" {
		t.Fatalf("the first write's outcome changed the second's modal: %+v", m.modal)
	}
	if !strings.Contains(m.status, "approve #823 failed") {
		t.Fatalf("status = %q, want the first write's failure", m.status)
	}
}

// A late failure of a write with text keeps the text as a draft, as closing
// its failed modal would have.
func TestALateFailureKeepsTheTextAsADraft(t *testing.T) {
	dir := t.TempDir()
	m, _ := commentOnFailingPR(t, err409, dir, typed("looks good to me"))
	m, send := sendingThenEsc(t, m, 'c')
	if files, _ := filepath.Glob(filepath.Join(dir, "*")); len(files) != 0 {
		t.Fatalf("a draft was kept for a write still in flight: %v", files)
	}
	m = land(t, m, send)
	if files, _ := filepath.Glob(filepath.Join(dir, "*")); len(files) != 1 {
		t.Fatalf("drafts = %v, want the failed comment's", files)
	}
	if !strings.Contains(m.status, "draft saved") {
		t.Fatalf("status = %q", m.status)
	}
}

// Quitting while such a write is still out keeps its text: nothing will be
// left to say how it ended.
func TestQuittingWithAWriteStillOutKeepsItsText(t *testing.T) {
	dir := t.TempDir()
	m, _ := commentOnFailingPR(t, nil, dir, typed("looks good to me"))
	m, _ = sendingThenEsc(t, m, 'c')
	m = drive(t, m, rune1('q'))
	if files, _ := filepath.Glob(filepath.Join(dir, "*")); len(files) != 1 {
		t.Fatalf("drafts = %v, want the comment still in flight", files)
	}
}

// "press ! to see it" is true: ! opens the late failure in full.
func TestBangAfterALateFailureShowsIt(t *testing.T) {
	opts, _ := writerOptsFailing(t, nil, mergeCheck409)
	m := onPRsLanded(t, opts, &fakeCode{prs: []forge.PullRequest{{ID: 823, Title: "x", State: "OPEN"}}})
	m, send := sendingThenEsc(t, m, 'v')
	m = land(t, m, send)
	m.width, m.height = 80, 24
	m = drive(t, m, rune1('!'))
	if c := m.current(); c == nil || c.Name != "error" {
		t.Fatalf("! opened %+v, want the late failure", c)
	}
	if !strings.Contains(strings.Join(strings.Fields(strings.Join(m.text.Lines, " ")), " "), "the build on feature/x has not passed") {
		t.Fatalf("the error view lacks the failure's last line:\n%s", strings.Join(m.text.Lines, "\n"))
	}
}

// The refresh a success asks for lands while its modal is still open, which
// swallows it; closing the modal must ask again, or the list it changed reads
// "loading..." until something else happens to reload it.
func TestClosingADoneModalShowsTheRefreshedList(t *testing.T) {
	writer, _ := writerOpts(t, nil)
	opts := demoOptions(t)
	opts.NewWriter = writer.NewWriter
	s := newSession(t, opts, 80, 24)
	s.press("2", "j", "enter", "v", "y")
	if s.m.modal == nil || s.m.modal.state != modalDone {
		t.Fatalf("modal = %+v, want the approve done", s.m.modal)
	}
	s.press("esc")
	sc := s.screen()
	if sc.contains("loading...") || !sc.contains("Fix the thing") {
		t.Fatalf("the list the write changed was not read again:\n%s", sc)
	}
	s.assertFrame(t)
}

// A late failure on the status row, its text kept as a draft (M5): Esc while
// the comment was sending, and its 409 landing afterwards.
//
// Regenerate with: go test ./internal/tui/ -run TestALateFailureLooksLikeThis -update
func TestALateFailureLooksLikeThis(t *testing.T) {
	writer, _ := writerOptsFailing(t, nil, err409)
	opts := demoOptions(t)
	opts.NewWriter = writer.NewWriter
	opts.Drafts = DraftStore{Dir: t.TempDir(), Org: "acme"}
	opts.editorFn = func(tpl string) (string, error) { return typed("looks good to me")(tpl), nil }
	holding := false
	var held []tea.Msg
	s := newSessionHolding(t, opts, 80, 24, func(msg tea.Msg) bool {
		if _, done := msg.(writeDoneMsg); done && holding {
			held = append(held, msg)
			return true
		}
		return false
	})
	s.press("2", "j", "enter", "c")
	holding = true
	s.press("y", "esc")
	holding = false
	if s.m.modal != nil || len(held) != 1 {
		t.Fatalf("modal = %+v, held = %d; want the comment still out and no modal", s.m.modal, len(held))
	}
	s.send(held[0])
	s.assertFrame(t)
	if !strings.Contains(s.m.status, "comment on #823 failed: HTTP 409") || !strings.Contains(s.m.status, "draft saved") {
		t.Errorf("status = %q", s.m.status)
	}
	// At 80 columns the status was cut before "press ! to see it", and the
	// row offered no ! error because the status named ! in words the row
	// had cut (fix wave 4's follow-up). Cut words say nothing, so the key is
	// offered, and kept with ? help while the status is what is cut.
	if last := s.screen().row(23); !strings.Contains(last, "! error") || !strings.Contains(last, "? help") {
		t.Errorf("at 80 columns the late failure's row offers no ! error: %q", last)
	}
	s.screen().assertMatchesGolden(t, "late-failure-status")
}

// M8: a late success that lands behind ANOTHER modal invalidates the list and
// reloads it, and that answer is swallowed by the open modal. Every close asks
// again -- not only the done modal's -- or Esc on the confirmation left the
// list reading "loading..." until the next navigation.
func TestClosingAnyModalShowsTheListALateSuccessRefreshed(t *testing.T) {
	opts, _ := writerOpts(t, nil)
	m := onPRsLanded(t, opts, &fakeCode{prs: []forge.PullRequest{{ID: 823, Title: "Fix the thing", State: "OPEN"}}})
	m, send := sendingThenEsc(t, m, 'v')
	m = drive(t, m, rune1('X'))
	if m.modal == nil || m.modal.state != modalConfirm {
		t.Fatalf("modal = %+v, want the second write's confirmation", m.modal)
	}
	m = land(t, m, send)
	m = drive(t, m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.modal != nil {
		t.Fatal("Esc left the confirmation open")
	}
	var rows []string
	for _, r := range m.list.Rows {
		rows = append(rows, r.text())
	}
	if got := strings.Join(rows, "\n"); strings.Contains(got, "loading...") || !strings.Contains(got, "Fix the thing") {
		t.Fatalf("the list a late success refreshed reads:\n%s", got)
	}
}

// "press ! to see it" names the failure the status line just reported, even
// with an older read failure still on the banner, and y copies that failure
// whole rather than the status line's one-line account of it.
func TestBangAndYAfterALateFailureAreAboutThatFailure(t *testing.T) {
	opts, _ := writerOptsFailing(t, nil, mergeCheck409)
	var copied string
	opts.copyFn = func(text string) (string, error) { copied = text; return "pbcopy", nil }
	m := onPRsLanded(t, opts, &fakeCode{prs: []forge.PullRequest{{ID: 823, Title: "x", State: "OPEN"}}})
	m.width, m.height = 80, 24
	m, send := sendingThenEsc(t, m, 'v')
	m.err = errTest // an older read failure, still on the banner
	m = land(t, m, send)
	m = drive(t, m, rune1('y'))
	if copied != mergeCheck409.Error() {
		t.Fatalf("y copied %q, want the late failure whole", copied)
	}
	m = drive(t, m, rune1('!'))
	if got := strings.Join(m.text.Lines, " "); !strings.Contains(got, "HTTP 409") {
		t.Fatalf("! opened %q, want the late failure", got)
	}
}
