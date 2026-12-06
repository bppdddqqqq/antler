package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bppdddqqqq/antler/internal/create"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// fakeWriter records what the adapter was asked to do, and writes the gate's
// dry-run line into the buffer the way write.Call does.
type fakeWriter struct {
	forge.Code
	buf    *bytes.Buffer
	dryRun bool
	sent   []string
	err    error
	// sendErr fails the execute half only: the preview went through, and
	// the server refused what was confirmed -- a 409, a timeout.
	sendErr error
	// created is every create intent that was sent rather than previewed.
	created []forge.CreateIntent
}

// failure is what a call answers before it sends anything: err on both
// halves, sendErr on the execute half alone.
func (w *fakeWriter) failure() error {
	if w.err != nil {
		return w.err
	}
	if !w.dryRun {
		return w.sendErr
	}
	return nil
}

func (w *fakeWriter) Me(_ context.Context) (forge.User, error) {
	return forge.User{Name: "someone"}, nil
}

func (w *fakeWriter) Capabilities() forge.Capabilities {
	return forge.Capabilities{Verdicts: []string{"approved", "needs-work", "unapproved"}}
}

func (w *fakeWriter) send(method, path string) { w.sendBody(method, path, "(none)") }

// sendBody is send for a request with a body, printed as write.Call prints
// one: a golden is a specification, and a comment's request with no body is
// one that cannot happen (M6).
func (w *fakeWriter) sendBody(method, path, body string) {
	if w.dryRun {
		// The shape write.Call actually prints. The modal shows these bytes
		// verbatim, so a test that invented its own wording would not be
		// checking the thing the design cares about.
		fmt.Fprintf(w.buf, "\n  [dry-run] %s https://example.invalid%s\n", method, path)
		fmt.Fprintf(w.buf, "  [dry-run] body: %s\n", body)
		fmt.Fprintf(w.buf, "  [dry-run] nothing was sent.\n")
		return
	}
	w.sent = append(w.sent, method+" "+path)
}

// jsonText is {"text": s} as the gate prints a JSON body: json.dumps's
// separators, and no HTML escaping.
func jsonText(s string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return `{"text": ` + strings.TrimSuffix(b.String(), "\n") + `}`
}

func (w *fakeWriter) Review(_ context.Context, _ forge.RepoRef, id, status string) (*forge.Reviewer, error) {
	if err := w.failure(); err != nil {
		return nil, err
	}
	w.send("POST", "/pull-requests/"+id+"/participants")
	return &forge.Reviewer{Status: status}, nil
}

func (w *fakeWriter) Merge(_ context.Context, _ forge.RepoRef, id, _ string) error {
	if err := w.failure(); err != nil {
		return err
	}
	w.send("POST", "/pull-requests/"+id+"/merge")
	return nil
}

func (w *fakeWriter) CommentPR(_ context.Context, _ forge.RepoRef, id string, in forge.CommentIntent) (*forge.Comment, error) {
	if err := w.failure(); err != nil {
		return nil, err
	}
	w.sendBody("POST", "/pull-requests/"+id+"/comments", jsonText(in.Body))
	return &forge.Comment{ID: 1}, nil
}

func (w *fakeWriter) PrepareAnchor(_ context.Context, _ forge.RepoRef, _ string, _ forge.AnchorRequest) (*forge.PreparedAnchor, error) {
	return forge.NewPreparedAnchor("app.go:40", nil), nil
}

func (w *fakeWriter) SetState(_ context.Context, _ forge.RepoRef, id, want string) (string, error) {
	if err := w.failure(); err != nil {
		return "", err
	}
	w.send("POST", "/pull-requests/"+id+"/"+want)
	return want, nil
}

func (w *fakeWriter) EditPR(_ context.Context, _ forge.RepoRef, id string, _ forge.EditIntent) (*forge.PullRequest, error) {
	if err := w.failure(); err != nil {
		return nil, err
	}
	w.send("PUT", "/pull-requests/"+id)
	return &forge.PullRequest{}, nil
}

func (w *fakeWriter) ResolveComment(_ context.Context, _ forge.RepoRef, _ string, id int64, resolved bool) (*forge.Comment, error) {
	if err := w.failure(); err != nil {
		return nil, err
	}
	w.send("PUT", fmt.Sprintf("/comments/%d", id))
	return &forge.Comment{ID: id, Resolved: resolved}, nil
}

func (w *fakeWriter) Watch(_ context.Context, _ forge.RepoRef, id string, on bool) error {
	if err := w.failure(); err != nil {
		return err
	}
	w.send("POST", "/pull-requests/"+id+"/watch")
	return nil
}

func (w *fakeWriter) CreatePR(_ context.Context, _ forge.RepoRef, in forge.CreateIntent) (*forge.PullRequest, error) {
	if err := w.failure(); err != nil {
		return nil, err
	}
	w.send("POST", "/pull-requests")
	if !w.dryRun {
		w.created = append(w.created, in)
	}
	return &forge.PullRequest{ID: 9}, nil
}

// writerOpts wires a model with a writer factory, and hands back the live
// writers so a test can see what each half did.
func writerOpts(t *testing.T, failWith error) (Options, *[]*fakeWriter) {
	t.Helper()
	return writerOptsFailing(t, failWith, nil)
}

// writerOptsFailing is writerOpts whose execute half alone fails with
// sendErr: the preview lands and the confirmed write is refused.
func writerOptsFailing(t *testing.T, failWith, sendErr error) (Options, *[]*fakeWriter) {
	t.Helper()
	made := &[]*fakeWriter{}
	return Options{
		Repo: forge.ParseRepoRef("PROJ/repo-one"),
		Code: &fakeCode{},
		NewWriter: func(dryRun bool) (forge.CodeWriter, *bytes.Buffer, error) {
			var buf bytes.Buffer
			w := &fakeWriter{buf: &buf, dryRun: dryRun, err: failWith, sendErr: sendErr}
			*made = append(*made, w)
			return w, &buf, nil
		},
		PlanPRCreate: stubPlanPRCreate(nil, nil),
	}, made
}

func approveSpec() writeSpec {
	return writeSpec{Action: "approve", Title: "Approve #823",
		Repo: forge.ParseRepoRef("PROJ/repo-one"), ID: "823"}
}

// stubPlanPRCreate plans a create the way internal/cli would answer for a
// pushed feature/x into develop, counting calls into *calls when non-nil. A
// non-nil failWith is the planner refusing.
func stubPlanPRCreate(calls *int, failWith error) func(context.Context, create.PRRequest) (create.PRPlan, error) {
	return func(_ context.Context, r create.PRRequest) (create.PRPlan, error) {
		if calls != nil {
			*calls++
		}
		if failWith != nil {
			return create.PRPlan{}, failWith
		}
		return create.PRPlan{
			Intent: forge.CreateIntent{
				Title: r.Title, Description: r.Body,
				Source: "refs/heads/" + r.Source, Target: "refs/heads/develop",
				Reviewers: []string{"c.dev"},
			},
			Summary: "  CREATE a pull request in PROJ/repo-one?\n    " + r.Source + " -> develop",
		}, nil
	}
}

func createSpec() writeSpec {
	repo := forge.ParseRepoRef("PROJ/repo-one")
	return writeSpec{Action: "create", Title: "create from feature/x", Repo: repo,
		PRCreate: &create.PRRequest{Repo: repo, Source: "feature/x", Title: "Add it", Body: "why"}}
}

// The modal shows antler's OWN dry-run text. A paraphrase would be a second
// implementation of the most safety-critical text in the tool, so the bytes
// write.Call printed are captured and displayed rather than described.
func TestThePreviewIsTheGatesOwnDryRunText(t *testing.T) {
	opts, _ := writerOpts(t, nil)
	m := newModel(opts)
	cmd := m.beginWrite(approveSpec())
	if cmd == nil {
		t.Fatal("beginWrite issued no preview")
	}
	msg := cmd().(previewMsg)
	if msg.err != nil {
		t.Fatal(msg.err)
	}
	if !strings.Contains(msg.text, "[dry-run] POST ") || !strings.Contains(msg.text, "nothing was sent") {
		t.Fatalf("preview = %q, want write.Call's own dry-run lines", msg.text)
	}
}

// Ordering is the contract: build the request, show the dry-run, wait for an
// explicit confirmation, then execute. Nothing is sent before the user says so.
func TestNothingIsSentUntilTheModalIsConfirmed(t *testing.T) {
	opts, made := writerOpts(t, nil)
	m := newModel(opts)
	cmd := m.beginWrite(approveSpec())
	msg := cmd().(previewMsg)
	if _, handled := m.updateModal(msg); !handled {
		t.Fatal("the modal did not take its own preview")
	}
	if m.modal.state != modalConfirm {
		t.Fatalf("state = %v, want modalConfirm", m.modal.state)
	}
	for _, w := range *made {
		if len(w.sent) != 0 {
			t.Fatalf("something was sent before confirmation: %v", w.sent)
		}
	}

	runCmd, _ := m.updateModal(rune1('y'))
	if runCmd == nil {
		t.Fatal("y did not start the write")
	}
	if m.modal.state != modalRunning {
		t.Fatalf("state = %v after y, want modalRunning", m.modal.state)
	}
	done := runCmd().(writeDoneMsg)
	if done.err != nil {
		t.Fatal(done.err)
	}
	var sent []string
	for _, w := range *made {
		sent = append(sent, w.sent...)
	}
	if len(sent) != 1 || !strings.Contains(sent[0], "participants") {
		t.Fatalf("sent = %v, want exactly the approve", sent)
	}
}

// Y does not confirm, even for a reversible write (#152). Y copies the URL
// everywhere else, so accepting it here would turn a copy keystroke into a
// send -- v then Y would approve a pull request. The modal swallows it and
// stays open, and a following y still confirms.
func TestCapitalYDoesNotConfirmAWrite(t *testing.T) {
	opts, made := writerOpts(t, nil)
	m := newModel(opts)
	m.updateModal(m.beginWrite(approveSpec())())
	if m.modal.state != modalConfirm {
		t.Fatalf("state = %v, want modalConfirm", m.modal.state)
	}

	if cmd, _ := m.updateModal(rune1('Y')); cmd != nil {
		t.Fatal("Y started a write; only y may confirm")
	}
	if m.modal == nil || m.modal.state != modalConfirm {
		t.Fatal("Y closed or advanced the confirmation; it must leave it waiting")
	}
	for _, w := range *made {
		if len(w.sent) != 0 {
			t.Fatalf("Y sent %v", w.sent)
		}
	}
	if cmd, _ := m.updateModal(rune1('y')); cmd == nil {
		t.Fatal("y after an ignored Y did not start the write")
	}
}

// Esc at the confirmation sends nothing and says so. A cancel that looked like
// a completed write would be the worst possible outcome of a safety prompt.
func TestEscAtTheConfirmationSendsNothing(t *testing.T) {
	opts, made := writerOpts(t, nil)
	m := newModel(opts)
	m.updateModal(m.beginWrite(approveSpec())())
	m.updateModal(tea.KeyMsg{Type: tea.KeyEsc})
	if m.modal != nil {
		t.Fatal("Esc left the modal open")
	}
	for _, w := range *made {
		if len(w.sent) != 0 {
			t.Fatalf("Esc sent %v", w.sent)
		}
	}
	if !strings.Contains(m.status, "nothing was sent") {
		t.Fatalf("status = %q, want it to say nothing was sent", m.status)
	}
}

// A merge, decline or create needs the word typed out. One keystroke is too
// easy to hit by accident for a write that cannot be undone from in here.
func TestTheDestructiveWritesNeedTheWordTyped(t *testing.T) {
	for _, action := range []string{"merge", "decline", "create"} {
		t.Run(action, func(t *testing.T) {
			if !needsTypedYes(action) {
				t.Fatalf("%s must need a typed yes", action)
			}
			opts, made := writerOpts(t, nil)
			m := newModel(opts)
			spec := approveSpec()
			spec.Action = action
			if action == "create" {
				spec = createSpec()
			}
			m.updateModal(m.beginWrite(spec)())

			// Y alone must not be enough either. It confirms nothing
			// anywhere (#152), and here it is just a rune in the typed
			// buffer.
			if cmd, _ := m.updateModal(rune1('Y')); cmd != nil {
				t.Fatal("a single Y started a write that needs the word typed")
			}
			if m.modal.state != modalConfirm {
				t.Fatalf("state = %v after Y", m.modal.state)
			}
			// Y landed in the typed buffer like any other rune; clear it so
			// the "yes" typed below is not "Yyes".
			m.updateModal(tea.KeyMsg{Type: tea.KeyBackspace})

			// y alone must not be enough.
			if cmd, _ := m.updateModal(rune1('y')); cmd != nil {
				t.Fatal("a single y started a write that needs the word typed")
			}
			if m.modal.state != modalConfirm {
				t.Fatalf("state = %v after y", m.modal.state)
			}
			for _, r := range "es" {
				m.updateModal(rune1(r))
			}
			cmd, _ := m.updateModal(tea.KeyMsg{Type: tea.KeyEnter})
			if cmd == nil {
				t.Fatal("typing yes and pressing Enter did not start the write")
			}
			cmd()
			_ = made
		})
	}
	if needsTypedYes("approve") {
		t.Error("approve must not need a typed yes; it is one keystroke to undo")
	}
}

// An abandoned write's result must not land in the next modal. Without the
// generation counter it would, describing one write's outcome as another's.
func TestAnAbandonedWritesResultLandsNowhere(t *testing.T) {
	opts, _ := writerOpts(t, nil)
	m := newModel(opts)
	first := m.beginWrite(approveSpec())
	stale := first().(previewMsg)

	// The user gives up on that one and starts another.
	m.updateModal(tea.KeyMsg{Type: tea.KeyEsc})
	second := approveSpec()
	second.ID = "999"
	second.Title = "Approve #999"
	m.beginWrite(second)

	m.updateModal(stale)
	if m.modal.preview != "" {
		t.Fatalf("the abandoned write's preview landed in the new modal: %q", m.modal.preview)
	}
	if m.modal.spec.ID != "999" {
		t.Fatalf("the open modal is for %q, want 999", m.modal.spec.ID)
	}
}

// A failed write raises the banner rather than failing quietly.
func TestAFailedWriteIsReportedRatherThanSwallowed(t *testing.T) {
	opts, _ := writerOpts(t, errors.New("401: your PAT is invalid"))
	m := newModel(opts)
	msg := m.beginWrite(approveSpec())().(previewMsg)
	m.updateModal(msg)
	if m.modal.state != modalFailed {
		t.Fatalf("state = %v, want modalFailed", m.modal.state)
	}
	if !strings.Contains(strings.Join(m.modalRows(80), "\n"), "PAT is invalid") {
		t.Fatalf("the modal does not show the failure:\n%s", strings.Join(m.modalRows(80), "\n"))
	}
}

// A write forgets what it made stale, so the change shows without pressing r.
// The sweep is narrow on purpose: an over-broad one costs a refetch of
// everything on screen, which reads as the TUI losing its place.
func TestASuccessfulWriteForgetsWhatItMadeStale(t *testing.T) {
	opts, _ := writerOpts(t, nil)
	m := newModel(opts)
	repo := "PROJ/repo-one"
	m.cache.put(key("bb", "pr", repo, "823"), "stale pr")
	m.cache.put(key("bb", "prs", repo, "open"), "stale open list")
	m.cache.put(key("bb", "prs", repo, "merged"), "stale merged list")
	m.cache.put(key("bb", "prs", "other-repo", "open"), "someone else's list")

	m.invalidate(approveSpec())

	for _, k := range []cacheKey{
		key("bb", "pr", repo, "823"),
		key("bb", "prs", repo, "open"),
		key("bb", "prs", repo, "merged"),
	} {
		if _, _, ok := m.cache.get(k); ok {
			t.Errorf("%s survived the write", k)
		}
	}
	if _, _, ok := m.cache.get(key("bb", "prs", "other-repo", "open")); !ok {
		t.Error("an unrelated repository's list was swept too")
	}
}

// --read-only stops a write before anything about it runs, including the part
// that would only gather text. A TUI that opened $EDITOR and then refused
// would have taken over the terminal for a write it was never going to make.
func TestReadOnlyRefusesBeforeAnythingAboutAWriteRuns(t *testing.T) {
	opts, made := writerOpts(t, nil)
	opts.ReadOnly = true
	m := newModel(opts)
	if cmd := m.beginWrite(approveSpec()); cmd != nil {
		t.Fatal("--read-only issued a preview command")
	}
	if m.modal != nil {
		t.Fatal("--read-only opened the write modal")
	}
	if len(*made) != 0 {
		t.Fatalf("--read-only built %d writers; it must build none", len(*made))
	}
	if !strings.Contains(m.status, "read-only") {
		t.Fatalf("status = %q, want it to say why nothing happened", m.status)
	}
}

// The second line of defence, for a caller that reaches the writer directly
// rather than through a keystroke. The Python TUI's begin_write has the same
// belt-and-braces check, and for the same reason.
func TestReadOnlyAlsoRefusesAtTheWriterItself(t *testing.T) {
	opts, _ := writerOpts(t, nil)
	opts.ReadOnly = true
	if _, _, err := writerFor(opts, false); err == nil {
		t.Fatal("writerFor handed out an execute writer under --read-only")
	}
	if _, _, err := writerFor(opts, true); err == nil {
		t.Fatal("writerFor handed out a preview writer under --read-only")
	}
}

// While the modal is open it takes every message, so no screen's key handler
// runs during a confirmation. That is what makes the ordering something the
// rest of the UI cannot step around.
func TestTheModalSwallowsKeysWhileItIsOpen(t *testing.T) {
	opts, _ := writerOpts(t, nil)
	m := newModel(opts)
	m.updateModal(m.beginWrite(approveSpec())())
	before := m.list.Selected
	next, _ := m.Update(rune1('j'))
	if got := next.(model).list.Selected; got != before {
		t.Fatalf("j moved the list from %d to %d while a write was being confirmed", before, got)
	}
}

var _ = url.Values{}

// The write path is reachable from a keystroke end to end: a key on a
// pull-request row opens the modal with the right spec, and nothing is sent.
func TestAWriteKeyOnAPullRequestRowOpensTheModal(t *testing.T) {
	opts, made := writerOpts(t, nil)
	code := &fakeCode{prs: []forge.PullRequest{{ID: 823, Title: "Fix the thing", State: "OPEN"}}}
	opts.Code = code
	m, _ := onPRs(t, opts, "open")
	next, _ := m.Update(loadedMsg{key: m.listKey, value: code.prs})
	got := next.(model)

	next2, cmd := got.Update(rune1('v'))
	if cmd == nil {
		t.Fatal("v produced no command on a pull-request row")
	}
	msg, ok := cmd().(beginWriteMsg)
	if !ok {
		t.Fatalf("v produced %T, want beginWriteMsg", cmd())
	}
	if msg.spec.Action != "approve" || msg.spec.ID != "823" {
		t.Fatalf("spec = %+v", msg.spec)
	}
	next3, cmd3 := next2.(model).Update(msg)
	if next3.(model).modal == nil {
		t.Fatal("the modal did not open")
	}
	if cmd3 == nil {
		t.Fatal("the modal asked for no preview")
	}
	for _, w := range *made {
		if len(w.sent) != 0 {
			t.Fatalf("opening the modal sent %v", w.sent)
		}
	}
}

// Under --read-only the same keystroke reaches nothing: no modal, no writer
// built, and a status line that says why rather than leaving the key silent.
func TestAWriteKeyUnderReadOnlyReachesNothing(t *testing.T) {
	opts, made := writerOpts(t, nil)
	opts.ReadOnly = true
	code := &fakeCode{prs: []forge.PullRequest{{ID: 823, Title: "Fix the thing", State: "OPEN"}}}
	opts.Code = code
	m, _ := onPRs(t, opts, "open")
	next, _ := m.Update(loadedMsg{key: m.listKey, value: code.prs})

	next2, cmd := next.(model).Update(rune1('v'))
	if cmd != nil {
		t.Fatalf("v produced a command under --read-only: %T", cmd())
	}
	got := next2.(model)
	if got.modal != nil {
		t.Fatal("--read-only opened the modal")
	}
	if len(*made) != 0 {
		t.Fatalf("--read-only built %d writers", len(*made))
	}
	if !strings.Contains(got.status, "read-only") {
		t.Fatalf("status = %q, want it to say why the key did nothing", got.status)
	}
	// The refusal still names the command, so the user can run it themselves.
	if !strings.Contains(got.status, "antler pr approve 823") {
		t.Fatalf("status = %q, want the equivalent antler command", got.status)
	}
}

// A key with no write behind it on this screen hands the user the command
// rather than doing nothing. `t` is the standing example: registered, never
// wired, and it must stay useful.
func TestAnUnwiredWriteKeyHandsOverTheCommand(t *testing.T) {
	opts, _ := writerOpts(t, nil)
	code := &fakeCode{prs: []forge.PullRequest{{ID: 823, Title: "x", State: "OPEN"}}}
	opts.Code = code
	m, _ := onPRs(t, opts, "open")
	next, _ := m.Update(loadedMsg{key: m.listKey, value: code.prs})
	next2, _ := next.(model).Update(rune1('t'))
	status := next2.(model).status
	// `t` needs a {key}, which a pull-request row has not got, so the honest
	// answer is that it does not apply here.
	if !strings.Contains(status, "not available here") {
		t.Fatalf("status = %q", status)
	}
}

// A key a screen does not handle still hands over the command, when the row
// can fill it.
//
// `t` on a Jira issue is the standing example, and it is deliberate rather
// than incidental: transition has to read the ticket's available moves and
// what each one requires before it can offer anything, so it stays an inert
// hint. The row fills `antler issue transition {key}`, and the user is handed
// the command rather than a key that does nothing -- as the read it is, since
// G-P4, not as a write the screen does not offer.
func TestAKeyTheScreenDoesNotHandleStillHandsOverTheCommand(t *testing.T) {
	src := &fakeIssues{issues: []tracker.Issue{issueFor("PROJ-1", "x", "Open", "", "")}}
	opts := jiraOpts(src)
	opts.Repo = forge.ParseRepoRef("PROJ/repo-one")
	m := newModel(opts)
	screenRows(t, &m, myIssuesScreen(m.cache, opts))
	next, _ := m.Update(rune1('t'))
	status := next.(model).status
	if !strings.Contains(status, "list them with") || !strings.Contains(status, "antler issue transition PROJ-1") {
		t.Fatalf("status = %q, want the hint carrying the equivalent command", status)
	}
}

// And `y` copies the command out of that hint rather than the hint's own
// wording: an unpasteable "no write here:  antler issue transition PROJ-1
// [y to copy]" is not what the user asked for.
func TestYankCopiesTheCommandOutOfTheHintRatherThanTheWording(t *testing.T) {
	src := &fakeIssues{issues: []tracker.Issue{issueFor("PROJ-1", "x", "Open", "", "")}}
	opts := jiraOpts(src)
	var copied string
	opts.copyFn = func(text string) (string, error) { copied = text; return "pbcopy", nil }
	m := newModel(opts)
	screenRows(t, &m, myIssuesScreen(m.cache, opts))
	next, _ := m.Update(rune1('t'))
	next2, _ := next.(model).Update(rune1('y'))
	if copied != "antler issue transition PROJ-1" {
		t.Fatalf("copied %q, want the command alone", copied)
	}
	if !strings.Contains(next2.(model).status, "copied") {
		t.Fatalf("status = %q", next2.(model).status)
	}
}

// The defect this exists for: the TUI's create sent an empty target and no
// reviewers because it called CreatePR without what antler pr create decides.
// It now plans once, in the preview, and the execute half sends exactly
// that plan -- so what the modal showed is what was sent.
func TestACreateIsPlannedOnceAndSendsThePlan(t *testing.T) {
	opts, made := writerOpts(t, nil)
	calls := 0
	opts.PlanPRCreate = stubPlanPRCreate(&calls, nil)
	m := newModel(opts)
	msg := m.beginWrite(createSpec())().(previewMsg)
	if msg.err != nil {
		t.Fatal(msg.err)
	}
	if !strings.Contains(msg.text, "CREATE a pull request in PROJ/repo-one?") ||
		!strings.Contains(msg.text, "[dry-run] POST ") {
		t.Fatalf("preview = %q, want the plan's summary above the gate's dry-run", msg.text)
	}
	m.updateModal(msg)
	for _, r := range "yes" {
		m.updateModal(rune1(r))
	}
	run, _ := m.updateModal(tea.KeyMsg{Type: tea.KeyEnter})
	if run == nil {
		t.Fatal("typing yes did not start the create")
	}
	if done := run().(writeDoneMsg); done.err != nil {
		t.Fatal(done.err)
	}
	if calls != 1 {
		t.Fatalf("planned %d times, want once: a second plan could differ from the one shown", calls)
	}
	var sent []forge.CreateIntent
	for _, w := range *made {
		sent = append(sent, w.created...)
	}
	if len(sent) != 1 {
		t.Fatalf("created %d, want 1", len(sent))
	}
	in := sent[0]
	if in.Source != "refs/heads/feature/x" || in.Target != "refs/heads/develop" ||
		in.Title != "Add it" || in.Description != "why" ||
		len(in.Reviewers) != 1 || in.Reviewers[0] != "c.dev" {
		t.Fatalf("sent %+v, want the plan verbatim", in)
	}
}

func TestAPlannerRefusalFailsTheModalAndSendsNothing(t *testing.T) {
	opts, made := writerOpts(t, nil)
	opts.PlanPRCreate = stubPlanPRCreate(nil, errors.New("source and target are both 'develop'"))
	m := newModel(opts)
	m.updateModal(m.beginWrite(createSpec())())
	if m.modal.state != modalFailed || !strings.Contains(m.modal.err.Error(), "source and target are both") {
		t.Fatalf("state = %v err = %v, want the planner's refusal", m.modal.state, m.modal.err)
	}
	for _, w := range *made {
		if len(w.sent) != 0 {
			t.Fatalf("a refused create sent %v", w.sent)
		}
	}
}

func TestAnUnplannedCreateIsRefused(t *testing.T) {
	opts, _ := writerOpts(t, nil)
	w, _, err := writerFor(opts, true)
	if err != nil {
		t.Fatal(err)
	}
	spec := createSpec() // a request, but no plan attached
	if _, err := applyWrite(context.Background(), w, spec); err == nil {
		t.Fatal("a create with no plan reached CreatePR; it would send an empty target")
	}
}

func TestACreateWithNoPlannerWiredIsRefusedByName(t *testing.T) {
	opts, _ := writerOpts(t, nil)
	opts.PlanPRCreate = nil
	m := newModel(opts)
	m.updateModal(m.beginWrite(createSpec())())
	if m.modal.state != modalFailed || !strings.Contains(m.modal.err.Error(), "cannot plan") {
		t.Fatalf("state = %v err = %v, want a refusal naming the missing planner", m.modal.state, m.modal.err)
	}
}

// Planning is several requests now, so a user can Esc out of it and start
// another write before it lands. Its answer carries a planned spec, and that
// spec must not replace the open modal's.
func TestAStalePlannedPreviewDoesNotReplaceTheOpenModalsSpec(t *testing.T) {
	opts, _ := writerOpts(t, nil)
	m := newModel(opts)
	stale := m.beginWrite(createSpec())
	m.updateModal(tea.KeyMsg{Type: tea.KeyEsc})
	m.beginWrite(approveSpec())
	m.updateModal(stale())
	if m.modal == nil || m.modal.spec.Action != "approve" || m.modal.spec.PRPlan != nil {
		t.Fatalf("the abandoned create's plan landed in the approve modal: %+v", m.modal)
	}
}
