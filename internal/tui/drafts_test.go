package tui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// G-S1: what a person typed survives a write that did not go out. The send
// failing (a 409, a timeout) or the preview refusing (an anchor the server
// will not take) used to end in a modal whose "any key to close" threw the
// text away, with the editor's temp file already deleted.

// commentOnFailingPR is a model on repo-one's open pull requests, #823 and
// #824, whose execute half fails with sendErr, its drafts kept in dir.
func commentOnFailingPR(t *testing.T, sendErr error, dir string, steps ...func(string) string) (model, *[]string) {
	t.Helper()
	opts, _ := writerOptsFailing(t, nil, sendErr)
	opts.Drafts = DraftStore{Dir: dir, Org: "acme"}
	edit, seen := scriptedEditor(t, steps...)
	opts.editorFn = edit
	code := &fakeCode{prs: []forge.PullRequest{
		{ID: 823, Title: "x", State: "OPEN"},
		{ID: 824, Title: "y", State: "OPEN"},
	}}
	opts.Code = code
	m, _ := onPRs(t, opts, "open")
	next, _ := m.Update(loadedMsg{key: m.listKey, value: code.prs})
	return next.(model), seen
}

func typed(text string) func(string) string {
	return func(tpl string) string { return text + "\n" + tpl }
}

func unchangedEdit(tpl string) string { return tpl }

var err409 = errors.New("HTTP 409 from code.invalid: the pull request was updated since it was read")

// A send failure keeps the body, the failed modal says so, and e reopens the
// editor on it with the reason under the scissors -- create_template's
// mechanism, so deleting the "# error:" lines sends it again.
func TestASendFailureKeepsTheTextAndEReopensIt(t *testing.T) {
	m, seen := commentOnFailingPR(t, err409, t.TempDir(), typed("looks good to me"), unchangedEdit)
	m = drive(t, m, rune1('c'))
	if m.modal == nil || m.modal.state != modalConfirm {
		t.Fatalf("modal = %+v, want the confirmation", m.modal)
	}
	m = drive(t, m, rune1('y'))
	if m.modal == nil || m.modal.state != modalFailed {
		t.Fatalf("modal = %+v, want the failure", m.modal)
	}
	if rows := strings.Join(m.modalRows(80), "\n"); !strings.Contains(rows, "e: reopen in editor") {
		t.Fatalf("the failed modal does not offer the editor:\n%s", rows)
	}
	m = drive(t, m, rune1('e'))
	if len(*seen) != 2 {
		t.Fatalf("the editor opened %d times, want 2", len(*seen))
	}
	again := (*seen)[1]
	if !strings.Contains(aboveScissors(again), "looks good to me") {
		t.Fatalf("the reopened editor lost the text:\n%s", again)
	}
	if !strings.Contains(again, errorPrefix+"HTTP 409") || !strings.Contains(again, retryHint) {
		t.Fatalf("the reopened editor does not say why or how to retry:\n%s", again)
	}
	if m.modal != nil {
		t.Fatal("e left the failed modal open")
	}
}

// I1: e closes the failed modal and opens the editor, so that editor is now
// the only place the text is. It is kept as a draft before the editor opens:
// quitting the editor unchanged -- vim's :q -- read as a cancel, and with no
// draft the text was gone.
func TestEThenQuittingTheEditorUnchangedKeepsTheText(t *testing.T) {
	dir := t.TempDir()
	m, seen := commentOnFailingPR(t, err409, dir, typed("looks good to me"), unchangedEdit)
	m = drive(t, m, rune1('c'))
	m = drive(t, m, rune1('y'))
	if m.modal == nil || m.modal.state != modalFailed {
		t.Fatalf("modal = %+v, want the failure", m.modal)
	}
	m = drive(t, m, rune1('e'))
	if len(*seen) != 2 {
		t.Fatalf("editor opened %d times", len(*seen))
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*"))
	if len(files) != 1 {
		t.Fatalf("drafts = %v after e then quitting the editor unchanged; status %q", files, m.status)
	}
	if raw, _ := os.ReadFile(files[0]); string(raw) != "looks good to me\n" {
		t.Fatalf("the draft holds %q", raw)
	}
	if !strings.Contains(m.status, "draft is kept") {
		t.Fatalf("status = %q, want it to say the draft is kept", m.status)
	}
}

// An editor that cannot start on that reopen is another way out of it.
func TestEWithAnEditorThatWillNotStartKeepsTheText(t *testing.T) {
	dir := t.TempDir()
	m, _ := commentOnFailingPR(t, err409, dir, typed("looks good to me"))
	opened := 0
	m.opts.editorFn = func(tpl string) (string, error) {
		opened++
		if opened == 1 {
			return typed("looks good to me")(tpl), nil
		}
		return "", &editorStartError{editor: "code --wait", why: "not found"}
	}
	m = drive(t, m, rune1('c'))
	m = drive(t, m, rune1('y'))
	m = drive(t, m, rune1('e'))
	if opened != 2 {
		t.Fatalf("editor opened %d times", opened)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*"))
	if len(files) != 1 {
		t.Fatalf("drafts = %v after the reopened editor would not start; status %q", files, m.status)
	}
	if raw, _ := os.ReadFile(files[0]); string(raw) != "looks good to me\n" {
		t.Fatalf("the draft holds %q", raw)
	}
}

// Text that was opened from a draft and then changed is kept as changed: the
// draft said "kept" while the file still held the older text.
func TestEKeepsWhatWasSentNotTheDraftItStartedFrom(t *testing.T) {
	dir := t.TempDir()
	if _, err := saveDraft(DraftStore{Dir: dir, Org: "acme"},
		draftRef{action: "comment", target: "PROJ/repo-one#823"}, "first words\n", false); err != nil {
		t.Fatal(err)
	}
	m, _ := commentOnFailingPR(t, err409, dir,
		func(tpl string) string { return strings.Replace(tpl, "first words", "first words, and more", 1) },
		unchangedEdit)
	m = drive(t, m, rune1('c'))
	m = drive(t, m, rune1('y'))
	m = drive(t, m, rune1('e'))
	files, _ := filepath.Glob(filepath.Join(dir, "*"))
	if len(files) != 1 {
		t.Fatalf("drafts = %v", files)
	}
	if raw, _ := os.ReadFile(files[0]); string(raw) != "first words, and more\n" {
		t.Fatalf("the draft holds %q, not what was sent", raw)
	}
}

// The text kept before e reopens the editor is a draft like any other:
// emptying it above the scissors line is how it is discarded.
func TestEmptyingTheReopenedEditorDiscardsTheDraft(t *testing.T) {
	dir := t.TempDir()
	m, _ := commentOnFailingPR(t, err409, dir, typed("looks good to me"), func(tpl string) string {
		return tpl[strings.Index(tpl, scissors):]
	})
	m = drive(t, m, rune1('c'))
	m = drive(t, m, rune1('y'))
	m = drive(t, m, rune1('e'))
	if files, _ := filepath.Glob(filepath.Join(dir, "*")); len(files) != 0 {
		t.Fatalf("drafts = %v after the reopened text was emptied", files)
	}
	if !strings.Contains(m.status, "discarded") {
		t.Fatalf("status = %q", m.status)
	}
}

// The create's planning refusal reopens the editor unasked: the same hole,
// and the same fix.
func TestAPlannerRefusalThenQuittingUnchangedKeepsTheText(t *testing.T) {
	dir := t.TempDir()
	opts := createOpts(t)
	opts.Drafts = DraftStore{Dir: dir, Org: "acme"}
	opts.PlanPRCreate = stubPlanPRCreate(nil, errors.New("branch 'feature/x' is not on the server"))
	edit, seen := scriptedEditor(t,
		func(tpl string) string { return fill(t, tpl, "Add it", "why it matters") },
		unchangedEdit,
	)
	opts.editorFn = edit
	got := drive(t, onBranches(t, opts), rune1('C'))
	if len(*seen) != 2 {
		t.Fatalf("the editor opened %d times, want 2", len(*seen))
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*"))
	if len(files) != 1 {
		t.Fatalf("drafts = %v after the refused create's editor was quit unchanged; status %q", files, got.status)
	}
	raw, _ := os.ReadFile(files[0])
	if !strings.Contains(string(raw), "Add it") || !strings.Contains(string(raw), "why it matters") {
		t.Fatalf("the draft holds %q", raw)
	}
	if !strings.Contains(got.status, "draft is kept") {
		t.Fatalf("status = %q", got.status)
	}
}

// The template's own refusal of a create's header reopens the editor unasked
// as well -- the planner refusal's sibling, before any request is planned --
// and an unchanged quit there was the end of the text in the same way.
func TestAHeaderRefusalThenQuittingUnchangedKeepsTheText(t *testing.T) {
	dir := t.TempDir()
	opts := createOpts(t)
	opts.Drafts = DraftStore{Dir: dir, Org: "acme"}
	edit, seen := scriptedEditor(t,
		func(tpl string) string {
			return strings.Replace(fill(t, tpl, "Add it", "why it matters"), "Reviewers:", "Reviewer:", 1)
		},
		unchangedEdit,
	)
	opts.editorFn = edit
	got := drive(t, onBranches(t, opts), rune1('C'))
	if len(*seen) != 2 || !strings.Contains((*seen)[1], `# error: unknown header "Reviewer:"`) {
		t.Fatalf("templates = %q", *seen)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*"))
	if len(files) != 1 {
		t.Fatalf("drafts = %v after the refused header's editor was quit unchanged; status %q", files, got.status)
	}
	raw, _ := os.ReadFile(files[0])
	if !strings.Contains(string(raw), "Add it") || !strings.Contains(string(raw), "why it matters") {
		t.Fatalf("the draft holds %q", raw)
	}
	if !strings.Contains(got.status, "draft is kept") {
		t.Fatalf("status = %q", got.status)
	}
}

// The failed comment modal as a person reads it, offering e, and the status
// row once it is closed and its text kept (M5).
//
// Regenerate with: go test ./internal/tui/ -run TestAFailedCommentAndItsDraftLookLikeThis -update
func TestAFailedCommentAndItsDraftLookLikeThis(t *testing.T) {
	writer, _ := writerOptsFailing(t, nil, err409)
	opts := demoOptions(t)
	opts.NewWriter = writer.NewWriter
	opts.Drafts = DraftStore{Dir: t.TempDir(), Org: "acme"}
	opts.editorFn = func(tpl string) (string, error) { return typed("looks good to me")(tpl), nil }
	s := newSession(t, opts, 80, 24)
	s.press("2", "j", "enter", "c", "y")
	if s.m.modal == nil || s.m.modal.state != modalFailed {
		t.Fatalf("modal = %+v, want the failure", s.m.modal)
	}
	s.assertFrame(t)
	sc := s.screen()
	if !sc.contains("e: reopen in editor") {
		t.Errorf("the failed modal does not offer the editor:\n%s", sc)
	}
	sc.assertMatchesGolden(t, "comment-failed-modal")

	s.press("esc")
	s.assertFrame(t)
	if !strings.Contains(s.m.status, "draft saved (drafts/") {
		t.Errorf("status = %q", s.m.status)
	}
	s.screen().assertMatchesGolden(t, "draft-saved-status")
}

// A preview refusal is a failure after text was typed too: the anchor the
// server would not take, say. The modal offers e there as well.
func TestAPreviewRefusalOfACommentOffersTheEditor(t *testing.T) {
	opts, _ := writerOpts(t, errors.New("line 40 is not in the diff"))
	edit, seen := scriptedEditor(t, typed("a remark"), unchangedEdit)
	opts.editorFn = edit
	code := &fakeCode{prs: []forge.PullRequest{{ID: 823, Title: "x", State: "OPEN"}}}
	opts.Code = code
	m, _ := onPRs(t, opts, "open")
	next, _ := m.Update(loadedMsg{key: m.listKey, value: code.prs})
	got := drive(t, next.(model), rune1('c'))
	if got.modal == nil || got.modal.state != modalFailed {
		t.Fatalf("modal = %+v, want the refusal", got.modal)
	}
	got = drive(t, got, rune1('e'))
	if len(*seen) != 2 || !strings.Contains(aboveScissors((*seen)[1]), "a remark") ||
		!strings.Contains((*seen)[1], errorPrefix+"line 40 is not in the diff") {
		t.Fatalf("templates = %q", *seen)
	}
}

// Closing the failed modal anyway keeps the text as a draft under the state
// directory, 0600, and the status line says where. Only what was typed is
// kept: the template's quoted context is server content, and the editor's
// temp file is the one narrow exception to keeping that off disk.
func TestClosingAFailedWriteKeepsTheTextAsADraft(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "drafts")
	m, _ := commentOnFailingPR(t, err409, dir, typed("looks good to me"))
	m = drive(t, m, rune1('c'))
	m = drive(t, m, rune1('y'))
	m = drive(t, m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.modal != nil {
		t.Fatal("Esc left the failed modal open")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*"))
	if len(files) != 1 {
		t.Fatalf("drafts = %v, want one", files)
	}
	raw, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "looks good to me\n" {
		t.Fatalf("the draft holds %q, want only what was typed", raw)
	}
	if fi, _ := os.Stat(files[0]); fi.Mode().Perm() != 0o600 {
		t.Fatalf("the draft is %v, want 0600", fi.Mode().Perm())
	}
	// Named from the drafts directory (M7): the state directory's whole path
	// took half an 80-column row, and the status was cut short of the name.
	if want := "comment on #823 failed -- draft saved (drafts/" + filepath.Base(files[0]) + ")"; m.status != want {
		t.Fatalf("status = %q, want %q", m.status, want)
	}
}

// Reopening the same action on the same target offers the draft: the editor
// opens with it above the scissors line. Another pull request does not get
// it, and a write that goes out deletes it.
func TestTheSameActionOnTheSameTargetOffersTheDraft(t *testing.T) {
	dir := t.TempDir()
	m, seen := commentOnFailingPR(t, err409, dir,
		typed("looks good to me"),
		unchangedEdit,  // the draft offered on #823, quit unchanged: kept
		typed("other"), // #824: no draft offered
	)
	m = drive(t, m, rune1('c'))
	m = drive(t, m, rune1('y'))
	m = drive(t, m, tea.KeyMsg{Type: tea.KeyEsc})

	m = drive(t, m, rune1('c'))
	if len(*seen) != 2 || !strings.Contains(aboveScissors((*seen)[1]), "looks good to me") {
		t.Fatalf("the draft was not offered: %q", *seen)
	}
	if !strings.Contains(m.status, "cancelled") {
		t.Fatalf("status = %q after quitting the offered draft unchanged", m.status)
	}
	if files, _ := filepath.Glob(filepath.Join(dir, "*")); len(files) != 1 {
		t.Fatalf("quitting unchanged dropped the draft: %v", files)
	}

	m = drive(t, m, rune1('j'))
	m = drive(t, m, rune1('c'))
	if len(*seen) != 3 || strings.Contains((*seen)[2], "looks good to me") {
		t.Fatalf("#824 was offered #823's draft: %q", (*seen)[2])
	}
}

// A draft is deleted when its write succeeds, and emptying it in the editor
// discards it: otherwise a draft nobody wants is offered for ever.
func TestADraftGoesWhenItsWriteSucceedsOrIsEmptied(t *testing.T) {
	dir := t.TempDir()
	if _, err := saveDraft(DraftStore{Dir: dir, Org: "acme"},
		draftRef{action: "comment", target: "PROJ/repo-one#823"}, "looks good to me\n", false); err != nil {
		t.Fatal(err)
	}
	// Sent: the draft goes.
	m2, seen2 := commentOnFailingPR(t, nil, dir, func(tpl string) string {
		// Keep the offered draft and send it.
		return strings.Replace(tpl, scissors, "and more\n"+scissors, 1)
	})
	m2 = drive(t, m2, rune1('c'))
	if len(*seen2) != 1 || !strings.Contains(aboveScissors((*seen2)[0]), "looks good to me") {
		t.Fatalf("the draft was not offered: %q", *seen2)
	}
	m2 = drive(t, m2, rune1('y'))
	if m2.modal == nil || m2.modal.state != modalDone {
		t.Fatalf("modal = %+v, want the write done", m2.modal)
	}
	if files, _ := filepath.Glob(filepath.Join(dir, "*")); len(files) != 0 {
		t.Fatalf("a write that went out left its draft: %v", files)
	}

	// Emptied: the draft goes, and nothing is sent.
	if _, err := saveDraft(DraftStore{Dir: dir, Org: "acme"},
		draftRef{action: "comment", target: "PROJ/repo-one#823"}, "stale\n", false); err != nil {
		t.Fatal(err)
	}
	m3, _ := commentOnFailingPR(t, nil, dir, func(tpl string) string {
		return tpl[strings.Index(tpl, scissors):]
	})
	m3 = drive(t, m3, rune1('c'))
	if m3.modal != nil {
		t.Fatal("an emptied draft opened the modal")
	}
	if files, _ := filepath.Glob(filepath.Join(dir, "*")); len(files) != 0 {
		t.Fatalf("an emptied draft is still kept: %v", files)
	}
	if !strings.Contains(m3.status, "discarded") {
		t.Fatalf("status = %q, want it to say the draft was discarded", m3.status)
	}
}

// Esc at the confirmation is closing the modal with unsent text too.
func TestCancellingAConfirmationKeepsTheTextAsADraft(t *testing.T) {
	dir := t.TempDir()
	m, _ := commentOnFailingPR(t, nil, dir, typed("on second thoughts"))
	m = drive(t, m, rune1('c'))
	m = drive(t, m, tea.KeyMsg{Type: tea.KeyEsc})
	if !strings.Contains(m.status, "nothing was sent") || !strings.Contains(m.status, "draft saved") {
		t.Fatalf("status = %q", m.status)
	}
	if files, _ := filepath.Glob(filepath.Join(dir, "*")); len(files) != 1 {
		t.Fatalf("drafts = %v, want one", files)
	}
}

// A write with no text keeps no draft: there is nothing to lose.
func TestAWriteWithNoTextKeepsNoDraft(t *testing.T) {
	dir := t.TempDir()
	m, _ := commentOnFailingPR(t, err409, dir)
	m = drive(t, m, rune1('v'))
	m = drive(t, m, rune1('y'))
	if m.modal == nil || m.modal.state != modalFailed {
		t.Fatalf("modal = %+v", m.modal)
	}
	if rows := strings.Join(m.modalRows(80), "\n"); strings.Contains(rows, "reopen in editor") {
		t.Fatalf("an approve offers an editor it never had:\n%s", rows)
	}
	m = drive(t, m, tea.KeyMsg{Type: tea.KeyEsc})
	if files, _ := filepath.Glob(filepath.Join(dir, "*")); len(files) != 0 {
		t.Fatalf("drafts = %v, want none", files)
	}
}

// The key is the organisation, the action and the target -- never the clone
// -- so two clones of one organisation share a draft. The acting
// organisation's rows say "" for it, which the store names.
func TestADraftIsTheOrganisationsNotTheClones(t *testing.T) {
	dir := t.TempDir()
	here := DraftStore{Dir: dir, Org: "acme"}
	there := DraftStore{Dir: dir, Org: "other"}
	acting := draftRef{action: "comment", target: "PROJ/repo-one#823"}
	foreign := draftRef{org: "acme", action: "comment", target: "PROJ/repo-one#823"}
	if a, b := here.path(acting), there.path(foreign); a == "" || a != b {
		t.Fatalf("one organisation's draft is two files: %q and %q", a, b)
	}
	if a, b := here.path(acting), there.path(acting); a == b {
		t.Fatalf("two organisations' #823 share a draft: %q", a)
	}
	inline := draftRef{action: "comment", target: "PROJ/repo-one#823 src/app.go:40"}
	if here.path(acting) == here.path(inline) {
		t.Fatal("a comment and an inline comment on one pull request share a draft")
	}
	if (DraftStore{}).path(acting) != "" {
		t.Fatal("a store with no directory names a file")
	}
}

// No state directory, no draft -- and the status line says the text is not
// kept rather than claiming a draft.
func TestWithNoStateDirectoryTheStatusSaysNothingWasKept(t *testing.T) {
	m, _ := commentOnFailingPR(t, nil, "", typed("words"))
	m = drive(t, m, rune1('c'))
	m = drive(t, m, tea.KeyMsg{Type: tea.KeyEsc})
	if strings.Contains(m.status, "draft saved") {
		t.Fatalf("status = %q with no state directory", m.status)
	}
}

// C1: an edit replaces the server's text rather than adding to it, so a
// draft of one is a revert of whatever changed on the server since. A
// teammate rewrote the description after this draft was kept; e on the same
// pull request opens on the server's text, not the draft, and a title-only
// change sends the teammate's description. The draft stays where it was, and
// the status line and the template say where.
func TestAnEditDraftFromBeforeTheDescriptionChangedIsNotItsBase(t *testing.T) {
	dir := t.TempDir()
	path, err := saveDraft(DraftStore{Dir: dir, Org: "acme"},
		draftRef{action: "edit", target: testRepo().String() + "#823"},
		"Fix the thing\n\nold description, as I left it\n", false)
	if err != nil {
		t.Fatal(err)
	}
	var offered string
	m, _ := commentOnFailingPR(t, nil, dir, func(tpl string) string {
		offered = tpl
		return strings.Replace(tpl, "Fix the thing", "Fix the thing properly", 1)
	})
	m.cache.put(prKey("", testRepo(), "823"), &forge.PullRequest{
		ID: 823, Title: "Fix the thing", State: "OPEN",
		Description: "NEW description a teammate wrote on the server"})
	m = drive(t, m, rune1('e'))
	if m.modal == nil {
		t.Fatalf("no modal; status %q; offered:\n%s", m.status, offered)
	}
	if got := m.modal.spec.Body; got != "NEW description a teammate wrote on the server" {
		t.Errorf("the edit would send body %q, not the server's newer description", got)
	}
	if strings.Contains(aboveScissors(offered), "old description") {
		t.Errorf("the older draft was offered as the edit's text:\n%s", offered)
	}
	if !strings.Contains(fromScissors(offered), filepath.Base(path)) {
		t.Errorf("the template does not say where the older draft is:\n%s", offered)
	}
	want := "a draft from before the description changed is in drafts/" + filepath.Base(path)
	if !strings.Contains(m.status, want) {
		t.Errorf("status = %q, want it to say %q", m.status, want)
	}
	m = drive(t, m, rune1('y'))
	if m.modal == nil || m.modal.state != modalDone {
		t.Fatalf("modal = %+v, want the edit done", m.modal)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("sending a different edit deleted the older draft it never offered: %v", err)
	}
}

// The other half of C1: while the server's text is what the draft was edited
// from, the draft is still the edit's text -- kept by Esc at the
// confirmation, offered on the next e, and gone once it is sent.
func TestAnEditDraftIsOfferedWhileTheServersTextIsUnchanged(t *testing.T) {
	dir := t.TempDir()
	m, seen := commentOnFailingPR(t, nil, dir,
		func(tpl string) string { return strings.Replace(tpl, "as it stands", "as I rewrote it", 1) },
		func(tpl string) string { return tpl }, // offered, quit unchanged
		func(tpl string) string { return strings.Replace(tpl, "Fix the thing", "Fix the thing properly", 1) },
	)
	m.cache.put(prKey("", testRepo(), "823"), &forge.PullRequest{
		ID: 823, Title: "Fix the thing", State: "OPEN", Description: "the description as it stands"})
	m = drive(t, m, rune1('e'))
	m = drive(t, m, tea.KeyMsg{Type: tea.KeyEsc})
	files, _ := filepath.Glob(filepath.Join(dir, "*"))
	if len(files) != 1 {
		t.Fatalf("drafts = %v, want the edit's", files)
	}
	if !strings.Contains(m.status, "draft saved") {
		t.Fatalf("status = %q", m.status)
	}

	m = drive(t, m, rune1('e'))
	if len(*seen) != 2 || !strings.Contains(aboveScissors((*seen)[1]), "as I rewrote it") {
		t.Fatalf("the draft was not offered with the server's text unchanged: %q", *seen)
	}
	if strings.Contains((*seen)[1], "before the description changed") {
		t.Fatalf("an unchanged description was called changed:\n%s", (*seen)[1])
	}

	m = drive(t, m, rune1('e'))
	if m.modal == nil || m.modal.spec.Body != "the description as I rewrote it" {
		t.Fatalf("modal = %+v, want the draft's description sent", m.modal)
	}
	m = drive(t, m, rune1('y'))
	if files, _ := filepath.Glob(filepath.Join(dir, "*")); len(files) != 0 {
		t.Fatalf("the edit went out and left its draft: %v", files)
	}
}

// failedEdit is a model whose edit of #823 -- its description rewritten to
// "the description as I rewrote it" -- the server refused, the failed modal
// on show, its drafts kept in dir (none when dir is ""). after are the editor's
// steps once e has been pressed on that modal.
func failedEdit(t *testing.T, dir string, after ...func(string) string) (model, *fakeCode, *[]string) {
	t.Helper()
	steps := append([]func(string) string{
		func(tpl string) string { return strings.Replace(tpl, "as it stands", "as I rewrote it", 1) },
	}, after...)
	m, seen := commentOnFailingPR(t, err409, dir, steps...)
	if dir == "" {
		m.opts.Drafts = DraftStore{}
	}
	code := m.opts.Code.(*fakeCode)
	m.cache.put(prKey("", testRepo(), "823"), &forge.PullRequest{
		ID: 823, Title: "Fix the thing", State: "OPEN", Description: "the description as it stands"})
	m = drive(t, m, rune1('e'))
	m = drive(t, m, rune1('y'))
	if m.modal == nil || m.modal.state != modalFailed {
		t.Fatalf("modal = %+v, want the failed edit", m.modal)
	}
	return m, code, seen
}

// `e` straight after a failed edit reopened the person's text whatever the
// server's said by then: a teammate's rewrite landing while the send failed
// was undone by sending it again. The C1 check holds here too: the pull
// request is read again, and the edit opens on the server's text, with the
// person's kept as the older draft and named under the scissors.
func TestEOnAFailedEditOpensTheServersTextWhenItMoved(t *testing.T) {
	dir := t.TempDir()
	m, code, seen := failedEdit(t, dir,
		func(tpl string) string { return strings.Replace(tpl, "Fix the thing", "Fix the thing properly", 1) })
	code.pr = &forge.PullRequest{ID: 823, Title: "Fix the thing", State: "OPEN",
		Description: "NEW description a teammate wrote"}
	before := code.prCalls
	m = drive(t, m, rune1('e'))
	if code.prCalls == before {
		t.Error("e did not read the pull request again")
	}
	if len(*seen) != 2 {
		t.Fatalf("the editor opened %d times; status %q", len(*seen), m.status)
	}
	again := (*seen)[1]
	if strings.Contains(aboveScissors(again), "as I rewrote it") || !strings.Contains(aboveScissors(again), "NEW description") {
		t.Errorf("the reopened edit is not the server's text:\n%s", again)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*"))
	if len(files) != 1 {
		t.Fatalf("drafts = %v, want the failed edit's", files)
	}
	if raw, _ := os.ReadFile(files[0]); !strings.Contains(string(raw), "as I rewrote it") {
		t.Errorf("the draft holds %q", raw)
	}
	if !strings.Contains(fromScissors(again), filepath.Base(files[0])) {
		t.Errorf("the kept text is not named under the scissors:\n%s", again)
	}
	if m.modal == nil || m.modal.spec.Body != "NEW description a teammate wrote" {
		t.Fatalf("modal = %+v; a title-only change must send the server's description", m.modal)
	}
}

// While the server's text is still what the edit was made from, e reopens the
// person's text with the failure under the scissors, as for any write.
func TestEOnAFailedEditReopensTheTextWhileTheServersIsUnchanged(t *testing.T) {
	m, code, seen := failedEdit(t, t.TempDir(), unchangedEdit)
	code.pr = &forge.PullRequest{ID: 823, Title: "Fix the thing", State: "OPEN",
		Description: "the description as it stands"}
	m = drive(t, m, rune1('e'))
	if len(*seen) != 2 {
		t.Fatalf("the editor opened %d times; status %q", len(*seen), m.status)
	}
	again := (*seen)[1]
	if !strings.Contains(aboveScissors(again), "as I rewrote it") || !strings.Contains(again, errorPrefix+"HTTP 409") {
		t.Fatalf("the reopened editor is not the text and its failure:\n%s", again)
	}
	if !strings.Contains(m.status, "draft is kept") {
		t.Errorf("status = %q", m.status)
	}
}

// A pull request that cannot be read again is no proof the text is still
// the edit's base: nothing is reopened, and the status says where the text is.
func TestEOnAFailedEditThatCannotBeReadAgainReopensNothing(t *testing.T) {
	dir := t.TempDir()
	m, code, seen := failedEdit(t, dir)
	code.err = errBlip
	m = drive(t, m, rune1('e'))
	if len(*seen) != 1 {
		t.Fatalf("the editor opened again without the description checked: %q", *seen)
	}
	if !strings.Contains(m.status, "could not read #823 again") || !strings.Contains(m.status, "draft saved") {
		t.Errorf("status = %q", m.status)
	}
	if files, _ := filepath.Glob(filepath.Join(dir, "*")); len(files) != 1 {
		t.Errorf("drafts = %v, want the failed edit's", files)
	}
}

// M-1: with no draft to hold it, a pull request that cannot be read again
// does not drop the text either. The editor is the only place left for it,
// so it reopens there -- with the failure, and with the description's state
// unchecked said under the scissors -- rather than the text being lost to a
// network blip.
func TestEOnAFailedEditThatCannotBeReadAgainAndKeptNothingReopensTheText(t *testing.T) {
	m, code, seen := failedEdit(t, "", func(tpl string) string {
		var keep []string
		for _, l := range strings.Split(tpl, "\n") {
			if !strings.HasPrefix(l, errorPrefix) {
				keep = append(keep, l)
			}
		}
		return strings.Join(keep, "\n")
	})
	code.err = errBlip
	m = drive(t, m, rune1('e'))
	if len(*seen) != 2 {
		t.Fatalf("the editor opened %d times; the text was dropped; status %q", len(*seen), m.status)
	}
	again := (*seen)[1]
	if !strings.Contains(aboveScissors(again), "as I rewrote it") {
		t.Errorf("the reopened editor does not hold the text:\n%s", again)
	}
	below := fromScissors(again)
	if !strings.Contains(below, errorPrefix+"HTTP 409") || !strings.Contains(below, "could not be read again") {
		t.Errorf("the failure and the unchecked description are not said under the scissors:\n%s", again)
	}
	// Sent again as it is, it is the person's text that goes to the modal.
	if m.modal == nil || m.modal.state != modalConfirm || m.modal.spec.Body != "the description as I rewrote it" {
		t.Fatalf("modal = %+v, want the person's text to confirm", m.modal)
	}
}

// The two other ways the check cannot be made reopen the text the same way:
// no code host to read the pull request from, and a description that moved
// to one the editor cannot open (it holds git's scissors line).
func TestEOnAFailedEditThatCannotBeCheckedAndKeptNothingReopensTheText(t *testing.T) {
	for name, setup := range map[string]func(*model, *fakeCode){
		"no code host": func(m *model, _ *fakeCode) { m.opts.Code = nil },
		"a description the editor refuses": func(_ *model, code *fakeCode) {
			code.pr = &forge.PullRequest{ID: 823, Title: "Fix the thing", State: "OPEN",
				Description: "a teammate's text\n" + scissors + "\nand more"}
		},
	} {
		t.Run(name, func(t *testing.T) {
			m, code, seen := failedEdit(t, "", unchangedEdit)
			setup(&m, code)
			m = drive(t, m, rune1('e'))
			if len(*seen) != 2 {
				t.Fatalf("the editor opened %d times; the text was dropped; status %q", len(*seen), m.status)
			}
			if again := (*seen)[1]; !strings.Contains(aboveScissors(again), "as I rewrote it") ||
				!strings.Contains(fromScissors(again), "is not known: sending replaces them") {
				t.Errorf("the reopened editor is not the text with its base said unchecked:\n%s", again)
			}
		})
	}
}

// What the status line says while that editor is open, read before the
// editor's answer replaces it.
func TestAnUncheckedReopenSaysSoOnTheStatusLine(t *testing.T) {
	m, _, seen := failedEdit(t, "", unchangedEdit)
	if cmd := m.reedit(reeditMsg{spec: m.modal.spec, err: err409, read: errBlip}); cmd == nil || len(*seen) != 2 {
		t.Fatalf("nothing reopened; status %q", m.status)
	}
	if !strings.Contains(m.status, "could not read #823 again") || !strings.Contains(m.status, "reopened") {
		t.Errorf("status = %q", m.status)
	}
}

// With nowhere to keep it, the person's text is not dropped on the way to the
// server's: it is quoted under the scissors, where nothing is sent from.
func TestEOnAFailedEditWithNoStateDirectoryQuotesTheText(t *testing.T) {
	m, code, seen := failedEdit(t, "", unchangedEdit)
	code.pr = &forge.PullRequest{ID: 823, Title: "Fix the thing", State: "OPEN",
		Description: "NEW description a teammate wrote"}
	m = drive(t, m, rune1('e'))
	if len(*seen) != 2 {
		t.Fatalf("the editor opened %d times; status %q", len(*seen), m.status)
	}
	again := (*seen)[1]
	if strings.Contains(aboveScissors(again), "as I rewrote it") || !strings.Contains(fromScissors(again), "# > the description as I rewrote it") {
		t.Fatalf("the text is not quoted under the scissors of the server's:\n%s", again)
	}
}

// One draft per action and target let the newer edit's unsent text replace
// the older draft it never offered: a person who neither copied from the
// older one nor sent the newer lost the older text. An edit's draft is kept
// under the text it was edited from, so both stay: the newer is offered while
// the server's text is its base, and the older is still named beside it.
func TestAnOlderEditDraftIsKeptBesideTheNewerEditsText(t *testing.T) {
	dir := t.TempDir()
	store := DraftStore{Dir: dir, Org: "acme"}
	ref := draftRef{action: "edit", target: testRepo().String() + "#823"}
	ref.base = editBase("Fix the thing", "the description as it was")
	older, err := saveDraft(store, ref, "Fix the thing\n\nold description, as I left it\n", false)
	if err != nil {
		t.Fatal(err)
	}
	m, seen := commentOnFailingPR(t, nil, dir,
		func(tpl string) string {
			return strings.Replace(tpl, "NEW description a teammate wrote", "NEW description, and my line", 1)
		},
		unchangedEdit,
	)
	m.cache.put(prKey("", testRepo(), "823"), &forge.PullRequest{
		ID: 823, Title: "Fix the thing", State: "OPEN", Description: "NEW description a teammate wrote"})
	m = drive(t, m, rune1('e'))
	m = drive(t, m, tea.KeyMsg{Type: tea.KeyEsc})
	files, _ := filepath.Glob(filepath.Join(dir, "*"))
	if len(files) != 2 {
		t.Fatalf("drafts = %v; want the older and the newer", files)
	}
	if raw, _ := os.ReadFile(older); !strings.Contains(string(raw), "old description, as I left it") {
		t.Fatalf("the older draft now holds %q", raw)
	}
	m = drive(t, m, rune1('e'))
	if len(*seen) != 2 {
		t.Fatalf("the editor opened %d times", len(*seen))
	}
	again := (*seen)[1]
	if !strings.Contains(aboveScissors(again), "NEW description, and my line") {
		t.Errorf("the newer draft, edited from the server's text as it is, was not offered:\n%s", again)
	}
	if !strings.Contains(fromScissors(again), filepath.Base(older)) {
		t.Errorf("the older draft is not named beside it:\n%s", again)
	}
	if !strings.Contains(m.status, "the draft is kept") {
		t.Errorf("status = %q", m.status)
	}
}

// Every older draft is found, a pre-base one among them, newest first, and
// the note names the newest and counts the rest; sending drops only the one
// kept against the text that went out.
func TestOlderEditDraftsAreNamedNewestFirst(t *testing.T) {
	dir := t.TempDir()
	store := DraftStore{Dir: dir, Org: "acme"}
	ref := draftRef{action: "edit", target: "PROJ/repo-one#823"}
	legacy, _ := saveDraft(store, ref, "first\n", false)
	ref.base = editBase("t", "one")
	one, _ := saveDraft(store, ref, "second\n", false)
	ref.base = editBase("t", "two")
	current, _ := saveDraft(store, ref, "third\n", false)
	old := time.Now().Add(-time.Hour)
	os.Chtimes(legacy, old, old)
	os.Chtimes(one, old.Add(time.Minute), old.Add(time.Minute))
	if d, ok := loadDraft(store, ref); !ok || d.path != current {
		t.Fatalf("loadDraft = %+v, want the one kept against the current base", d)
	}
	older := olderDrafts(store, ref)
	if len(older) != 2 || older[0].path != one || older[1].path != legacy {
		t.Fatalf("olderDrafts = %+v, want %s then %s", older, one, legacy)
	}
	if note := withOlderDraft(editTemplate("t", "two"), older); !strings.Contains(note, filepath.Base(one)+" (1 older beside it)") {
		t.Fatalf("the note does not name the newest and count the rest:\n%s", note)
	}
	dropDraft(store, ref)
	if files, _ := filepath.Glob(filepath.Join(dir, "*")); len(files) != 2 {
		t.Fatalf("drafts = %v after the current one was dropped, want the two older", files)
	}
}

// M3: a draft kept from a write that may have reached the server -- one the
// transport says may have landed, or one still in flight when the TUI quit --
// says so when it is offered: sent again unchecked, it is a second copy of a
// comment on a shared server. A refusal went nowhere, and says nothing.
func TestADraftWhoseWriteMayHaveGoneOutSaysSoWhenOffered(t *testing.T) {
	const note = "This write may have gone out; check before sending."
	mayHaveLanded := fmt.Errorf("%w: code.invalid did not answer. "+
		"It may have landed: check it before sending it again", transport.ErrMayHaveLanded)

	t.Run("a send that may have landed", func(t *testing.T) {
		dir := t.TempDir()
		m, seen := commentOnFailingPR(t, mayHaveLanded, dir, typed("looks good to me"), unchangedEdit)
		m = drive(t, m, rune1('c'))
		m = drive(t, m, rune1('y'))
		m = drive(t, m, tea.KeyMsg{Type: tea.KeyEsc})
		m = drive(t, m, rune1('c'))
		if len(*seen) != 2 || !strings.Contains((*seen)[1], note) {
			t.Fatalf("the offered draft does not say it may have gone out: %q", *seen)
		}
		if !strings.Contains(aboveScissors((*seen)[1]), "looks good to me") || strings.Contains(aboveScissors((*seen)[1]), "antler draft") {
			t.Fatalf("the offered text is not the draft's alone:\n%s", (*seen)[1])
		}
	})

	t.Run("a write still in flight at quit", func(t *testing.T) {
		dir := t.TempDir()
		m, _ := commentOnFailingPR(t, nil, dir, typed("looks good to me"))
		m, _ = sendingThenEsc(t, m, 'c')
		drive(t, m, rune1('q'))
		next, seen := commentOnFailingPR(t, nil, dir, unchangedEdit)
		drive(t, next, rune1('c'))
		if len(*seen) != 1 || !strings.Contains((*seen)[0], note) {
			t.Fatalf("the draft kept at quit does not say it may have gone out: %q", *seen)
		}
	})

	t.Run("put back unsent", func(t *testing.T) {
		// Offered, changed, and cancelled at its confirmation: the text is
		// kept again, and whether the first copy went out is no better
		// known than it was. The mark stays until it is sent or discarded.
		dir := t.TempDir()
		if _, err := saveDraft(DraftStore{Dir: dir, Org: "acme"},
			draftRef{action: "comment", target: "PROJ/repo-one#823"}, "looks good to me\n", true); err != nil {
			t.Fatal(err)
		}
		m, seen := commentOnFailingPR(t, nil, dir,
			func(tpl string) string {
				return strings.Replace(tpl, "looks good to me", "looks good to me, really", 1)
			},
			unchangedEdit)
		m = drive(t, m, rune1('c'))
		m = drive(t, m, tea.KeyMsg{Type: tea.KeyEsc})
		m = drive(t, m, rune1('c'))
		if len(*seen) != 2 || !strings.Contains((*seen)[1], note) || !strings.Contains((*seen)[1], "really") {
			t.Fatalf("the draft put back lost its mark: %q", *seen)
		}
	})

	t.Run("a refusal", func(t *testing.T) {
		dir := t.TempDir()
		m, seen := commentOnFailingPR(t, err409, dir, typed("looks good to me"), unchangedEdit)
		m = drive(t, m, rune1('c'))
		m = drive(t, m, rune1('y'))
		m = drive(t, m, tea.KeyMsg{Type: tea.KeyEsc})
		m = drive(t, m, rune1('c'))
		if len(*seen) != 2 || strings.Contains((*seen)[1], note) {
			t.Fatalf("a refused write's draft says it may have gone out: %q", *seen)
		}
	})
}

// ! on a failed write opens its error and keeps its text, and the status line
// still says where the text went once the error view is up.
func TestBangOnAFailedWriteKeepsItsTextAndSaysWhere(t *testing.T) {
	dir := t.TempDir()
	m, _ := commentOnFailingPR(t, err409, dir, typed("looks good to me"))
	m.width, m.height = 80, 24
	m = drive(t, m, rune1('c'))
	m = drive(t, m, rune1('y'))
	m = drive(t, m, rune1('!'))
	if c := m.current(); c == nil || c.Name != "error" {
		t.Fatalf("! opened %+v, want the error", c)
	}
	if files, _ := filepath.Glob(filepath.Join(dir, "*")); len(files) != 1 {
		t.Fatalf("drafts = %v, want the comment's", files)
	}
	if !strings.Contains(m.status, "draft saved") {
		t.Fatalf("status = %q, want it to say where the draft went", m.status)
	}
}
