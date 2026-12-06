package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bppdddqqqq/antler/internal/create"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
)

// scriptedEditor answers each opening of $EDITOR with the next function,
// recording every template it was handed.
func scriptedEditor(t *testing.T, steps ...func(template string) string) (func(string) (string, error), *[]string) {
	t.Helper()
	seen := &[]string{}
	return func(template string) (string, error) {
		*seen = append(*seen, template)
		i := len(*seen) - 1
		if i >= len(steps) {
			t.Fatalf("the editor was opened %d times; the script has %d", i+1, len(steps))
		}
		return steps[i](template), nil
	}, seen
}

// onBranches is a model on the Branches screen of repo-one, with one row,
// feature/x.
func onBranches(t *testing.T, opts Options) model {
	t.Helper()
	m := newModel(opts)
	m.push(branchesScreen(m.cache, opts, testRepo()))
	next, _ := m.Update(loadedMsg{key: m.listKey, value: []forge.Branch{{Ref: forge.Ref{Display: "feature/x"}}}})
	return next.(model)
}

func createOpts(t *testing.T) Options {
	t.Helper()
	opts, _ := writerOpts(t, nil)
	opts.Repo = testRepo()
	opts.PRCreateDefaults = func(context.Context, forge.RepoRef, string) create.PRDefaults {
		return create.PRDefaults{Target: "develop", Reviewers: []string{"c.dev"}, ReviewersKnown: true}
	}
	return opts
}

func TestCOpensATemplatePreFilledWithTheDefaults(t *testing.T) {
	opts := createOpts(t)
	var asked []string
	opts.PRCreateDefaults = func(_ context.Context, repo forge.RepoRef, source string) create.PRDefaults {
		asked = append(asked, repo.String()+" "+source)
		return create.PRDefaults{Target: "develop", Reviewers: []string{"c.dev"}, ReviewersKnown: true}
	}
	edit, seen := scriptedEditor(t, func(tpl string) string { return fill(t, tpl, "Add it", "why") })
	opts.editorFn = edit
	got := drive(t, onBranches(t, opts), rune1('C'))
	if len(asked) != 1 || asked[0] != "PROJ/repo-one feature/x" {
		t.Fatalf("defaults asked for %v", asked)
	}
	if len(*seen) != 1 || !strings.Contains((*seen)[0], "Target: develop\nReviewers: c.dev\n") {
		t.Fatalf("templates = %q", *seen)
	}
	if got.modal == nil || got.modal.spec.PRCreate == nil {
		t.Fatalf("no create modal opened: modal = %+v status = %q", got.modal, got.status)
	}
	r := got.modal.spec.PRCreate
	if r.Source != "feature/x" || r.Target != "develop" || r.Title != "Add it" || !r.NoDefaultReviewers {
		t.Fatalf("request = %+v", r)
	}
}

func TestAMistypedHeaderReopensTheEditorWithTheTextAndTheReason(t *testing.T) {
	opts := createOpts(t)
	edit, seen := scriptedEditor(t,
		func(tpl string) string {
			return strings.Replace(fill(t, tpl, "Add it", "# Steps\nlong description"), "Reviewers:", "Reviewer:", 1)
		},
		func(tpl string) string { return strings.Replace(tpl, "Reviewer:", "Reviewers:", 1) },
	)
	opts.editorFn = edit
	got := drive(t, onBranches(t, opts), rune1('C'))
	if len(*seen) != 2 {
		t.Fatalf("the editor opened %d times, want 2", len(*seen))
	}
	second := (*seen)[1]
	if !strings.Contains(second, `# error: unknown header "Reviewer:"`) || !strings.Contains(second, "# Steps\nlong description") {
		t.Fatalf("the reopened editor lost the text or the reason:\n%s", second)
	}
	if got.modal == nil || got.modal.state != modalConfirm || got.modal.spec.PRCreate.Body != "# Steps\nlong description" {
		t.Fatalf("modal = %+v status = %q", got.modal, got.status)
	}
}

func TestAPlannerRefusalReopensTheEditorWithTheReason(t *testing.T) {
	opts := createOpts(t)
	calls := 0
	refusals := []error{errors.New("source and target are both 'develop'"), nil}
	opts.PlanPRCreate = func(ctx context.Context, r create.PRRequest) (create.PRPlan, error) {
		calls++
		if err := refusals[calls-1]; err != nil {
			return create.PRPlan{}, err
		}
		return stubPlanPRCreate(nil, nil)(ctx, r)
	}
	edit, seen := scriptedEditor(t,
		func(tpl string) string { return fill(t, tpl, "Add it", "why") },
		func(tpl string) string { return strings.Replace(tpl, "Target: develop", "Target: main", 1) },
	)
	opts.editorFn = edit
	got := drive(t, onBranches(t, opts), rune1('C'))
	if len(*seen) != 2 || !strings.Contains((*seen)[1], "# error: source and target are both 'develop'") {
		t.Fatalf("templates = %q", *seen)
	}
	if got.modal == nil || got.modal.state != modalConfirm || got.modal.spec.PRCreate.Target != "main" {
		t.Fatalf("modal = %+v status = %q", got.modal, got.status)
	}
}

// A refusal that is not the text's fault -- the host unreachable, a 429 --
// is retried by sending the same text again. Saving it unchanged cancels, so
// the way to do that is to delete the error lines, and the reopened buffer
// says so. Deleting them alone must send what was typed.
func TestDeletingTheErrorLinesSendsTheTextAgain(t *testing.T) {
	opts := createOpts(t)
	calls := 0
	opts.PlanPRCreate = func(ctx context.Context, r create.PRRequest) (create.PRPlan, error) {
		calls++
		if calls == 1 {
			return create.PRPlan{}, errors.New("antler: cannot reach the host (VPN?)")
		}
		return stubPlanPRCreate(nil, nil)(ctx, r)
	}
	edit, seen := scriptedEditor(t,
		func(tpl string) string { return fill(t, tpl, "Add it", "# Steps\nlong description") },
		func(tpl string) string {
			var keep []string
			for _, l := range strings.Split(tpl, "\n") {
				if !strings.HasPrefix(l, errorPrefix) {
					keep = append(keep, l)
				}
			}
			return strings.Join(keep, "\n")
		},
	)
	opts.editorFn = edit
	got := drive(t, onBranches(t, opts), rune1('C'))
	if len(*seen) != 2 || !strings.Contains((*seen)[1], retryHint) {
		t.Fatalf("the reopened editor does not say how to retry: %q", *seen)
	}
	if got.modal == nil || got.modal.state != modalConfirm {
		t.Fatalf("modal = %+v status = %q", got.modal, got.status)
	}
	if r := got.modal.spec.PRCreate; r.Title != "Add it" || r.Body != "# Steps\nlong description" {
		t.Fatalf("request = %+v; the text did not survive the retry", r)
	}
	// The refusal is over: a later failure must not be read as one the
	// editor can fix.
	if strings.Contains(got.status, "refused") {
		t.Fatalf("status = %q after the retry reached the modal", got.status)
	}
}

// Esc off the branches C opened goes back to the list, and the list's own
// status with it: "pick a branch, then C" there points at a screen that is
// no longer on show.
func TestLeavingTheHintedBranchesTakesItsHintAlong(t *testing.T) {
	opts := createOpts(t)
	code := &fakeCode{prs: []forge.PullRequest{{ID: 823, Title: "x", State: "OPEN"}}}
	opts.Code = code
	m, _ := onPRs(t, opts, "open")
	next, _ := m.Update(loadedMsg{key: m.listKey, value: code.prs})
	got := drive(t, next.(model), rune1('C'))
	landed, _ := got.Update(loadedMsg{key: got.listKey, value: []forge.Branch{{Ref: forge.Ref{Display: "feature/x"}}}})
	got = landed.(model)
	if !strings.Contains(got.status, pickABranch) {
		t.Fatalf("status = %q on the branches", got.status)
	}
	got = drive(t, got, tea.KeyMsg{Type: tea.KeyEsc})
	if s := got.current(); s == nil || s.Name != "prs" {
		t.Fatalf("Esc left %+v on top", s)
	}
	if strings.Contains(got.status, pickABranch) {
		t.Fatalf("status = %q back on the pull-request list", got.status)
	}
}

// vim's :q exits 0 and leaves the file as it was. After a refusal that must
// stop the create, not send the same text to be refused again forever.
func TestQuittingTheReopenedEditorUnchangedCancels(t *testing.T) {
	opts := createOpts(t)
	opts.PlanPRCreate = stubPlanPRCreate(nil, errors.New("branch 'feature/x' is not on the server"))
	edit, seen := scriptedEditor(t,
		func(tpl string) string { return fill(t, tpl, "Add it", "why") },
		func(tpl string) string { return tpl },
	)
	opts.editorFn = edit
	got := drive(t, onBranches(t, opts), rune1('C'))
	if len(*seen) != 2 {
		t.Fatalf("the editor opened %d times, want 2", len(*seen))
	}
	if got.modal != nil || !strings.Contains(got.status, "cancelled") {
		t.Fatalf("modal = %+v status = %q; an unchanged buffer must cancel", got.modal, got.status)
	}
}

func TestTheModalShowsTheReviewerWarningAboveTheSummary(t *testing.T) {
	opts := createOpts(t)
	opts.PlanPRCreate = func(ctx context.Context, r create.PRRequest) (create.PRPlan, error) {
		p, err := stubPlanPRCreate(nil, nil)(ctx, r)
		p.Warning = "\n  warning: 1 reviewer login(s) the directory does not confirm\n"
		return p, err
	}
	edit, _ := scriptedEditor(t, func(tpl string) string { return fill(t, tpl, "Add it", "why") })
	opts.editorFn = edit
	got := drive(t, onBranches(t, opts), rune1('C'))
	if got.modal == nil {
		t.Fatalf("no modal; status = %q", got.status)
	}
	w := strings.Index(got.modal.preview, "warning: 1 reviewer")
	s := strings.Index(got.modal.preview, "CREATE a pull request")
	if w < 0 || s < 0 || w > s {
		t.Fatalf("preview =\n%s", got.modal.preview)
	}
}

func TestReadOnlyNeverReadsTheDefaults(t *testing.T) {
	opts := createOpts(t)
	opts.ReadOnly = true
	read := false
	opts.PRCreateDefaults = func(context.Context, forge.RepoRef, string) create.PRDefaults {
		read = true
		return create.PRDefaults{}
	}
	opts.editorFn = func(string) (string, error) { t.Fatal("the editor opened under --read-only"); return "", nil }
	drive(t, onBranches(t, opts), rune1('C'))
	if read {
		t.Fatal("--read-only read the defaults for a write it will not make")
	}
}

const pickABranch = "pick a branch, then C"

func pushedScreen(t *testing.T, msgs []tea.Msg) (Screen, string) {
	t.Helper()
	var s Screen
	var status string
	for _, msg := range msgs {
		switch m := msg.(type) {
		case pushMsg:
			s = m.screen
		case statusMsg:
			status = m.text
		}
	}
	return s, status
}

func TestCOnAPullRequestListOpensItsBranchesToPickFrom(t *testing.T) {
	opts := createOpts(t)
	code := &fakeCode{prs: []forge.PullRequest{{ID: 823, Title: "x", State: "OPEN"}}}
	opts.Code = code
	m, _ := onPRs(t, opts, "open")
	next, _ := m.Update(loadedMsg{key: m.listKey, value: code.prs})
	got := drive(t, next.(model), rune1('C'))
	if s := got.current(); s == nil || s.Name != "branches" || !strings.Contains(s.Title, "PROJ/repo-one") {
		t.Fatalf("screen = %+v", s)
	}
	if !strings.Contains(got.status, pickABranch) {
		t.Fatalf("status = %q", got.status)
	}
}

func TestCOnADashboardCodeSectionUsesTheRowsRepository(t *testing.T) {
	opts := createOpts(t)
	opts.Sections = []config.Section{{Title: "Mine", Role: config.RoleCode}}
	scr := dashboardScreen(newCache(nil), opts, 0)
	row := sectionPR{Repo: forge.ParseRepoRef("PROJ/repo-two"), PR: forge.PullRequest{ID: 1}}
	s, status := pushedScreen(t, runCmd(t, scr.onAction("create", actionContext{Row: row})))
	if s.Name != "branches" || !strings.Contains(s.Title, "PROJ/repo-two") {
		t.Fatalf("pushed %+v; want repo-two's branches, the row's own repository", s)
	}
	if !strings.Contains(status, pickABranch) {
		t.Fatalf("status = %q", status)
	}
}

func TestCOnAnEmptyDashboardCodeSectionRefusesByName(t *testing.T) {
	opts := createOpts(t)
	opts.Sections = []config.Section{{Title: "Mine", Role: config.RoleCode}}
	scr := dashboardScreen(newCache(nil), opts, 0)
	s, status := pushedScreen(t, runCmd(t, scr.onAction("create", actionContext{})))
	if s.Name != "" || !strings.Contains(status, "no pull request here") {
		t.Fatalf("pushed %+v, status %q", s, status)
	}
}

// --read-only refuses in handleAction before onAction runs, so C on a pull
// request list must not even open the branches: opening them would be the
// first step of a write the flag promises never starts.
func TestReadOnlyCOnAPullRequestListOpensNothing(t *testing.T) {
	opts := createOpts(t)
	opts.ReadOnly = true
	code := &fakeCode{prs: []forge.PullRequest{{ID: 823, Title: "x", State: "OPEN"}}}
	opts.Code = code
	m, _ := onPRs(t, opts, "open")
	next, _ := m.Update(loadedMsg{key: m.listKey, value: code.prs})
	got := drive(t, next.(model), rune1('C'))
	if s := got.current(); s == nil || s.Name != "prs" {
		t.Fatalf("--read-only C left the PR list for %+v", s)
	}
	if strings.Contains(got.status, pickABranch) {
		t.Fatalf("status = %q; the read-only refusal should be on it", got.status)
	}
}

// A dashboard code section answers C and nothing else: every other write key
// must come back nil so handleAction still hands over its antler command, as it
// did before the section had an onAction at all.
func TestADashboardCodeSectionLeavesTheOtherWriteKeysToTheirHint(t *testing.T) {
	opts := createOpts(t)
	opts.Sections = []config.Section{{Title: "Mine", Role: config.RoleCode}}
	scr := dashboardScreen(newCache(nil), opts, 0)
	row := sectionPR{Repo: forge.ParseRepoRef("PROJ/repo-two"), PR: forge.PullRequest{ID: 1}}
	for _, a := range actions {
		if a.Name == "create" {
			continue
		}
		if cmd := scr.onAction(a.Name, actionContext{Row: row}); cmd != nil {
			t.Errorf("%s (%s) returned a command; want nil so the hint is shown", a.Key, a.Name)
		}
	}
}

func TestASuccessfulCreateOpensTheNewPullRequest(t *testing.T) {
	opts := createOpts(t)
	edit, _ := scriptedEditor(t, func(tpl string) string { return fill(t, tpl, "Add it", "why") })
	opts.editorFn = edit
	got := drive(t, onBranches(t, opts), rune1('C'))
	if got.modal == nil || got.modal.state != modalConfirm {
		t.Fatalf("modal = %+v status = %q", got.modal, got.status)
	}
	for _, r := range "yes" {
		got = drive(t, got, rune1(r))
	}
	got = drive(t, got, tea.KeyMsg{Type: tea.KeyEnter})
	if got.modal != nil {
		t.Fatalf("the modal stayed open after the create: %+v", got.modal)
	}
	if s := got.current(); s == nil || s.Name != "pr" || !strings.HasSuffix(s.Title, "#9") {
		t.Fatalf("screen = %+v; want the new pull request, #9", s)
	}
	if !strings.Contains(got.status, "created PR #9") {
		t.Fatalf("status = %q", got.status)
	}
}

// A write that is not a create still ends in the modal's own "done" state;
// only a create has a new entity to go to.
func TestOtherWritesStillEndInTheModal(t *testing.T) {
	opts, _ := writerOpts(t, nil)
	m := newModel(opts)
	m.updateModal(m.beginWrite(approveSpec())())
	run, _ := m.updateModal(rune1('y'))
	m.updateModal(run())
	if m.modal == nil || m.modal.state != modalDone {
		t.Fatalf("modal = %+v", m.modal)
	}
}

// publish and edit answer with a *forge.PullRequest too, the same type a
// create returns; it is the action, not the type, that says something new
// was made. Without that check a retitle would "open" the pull request it is
// already on, as #0 where the adapter's answer carries no id.
func TestAnEditThatAnswersWithAPullRequestStillEndsInTheModal(t *testing.T) {
	for _, action := range []string{"publish", "edit"} {
		t.Run(action, func(t *testing.T) {
			opts, _ := writerOpts(t, nil)
			m := newModel(opts)
			spec := approveSpec()
			spec.Action, spec.Subject = action, "New title"
			m.updateModal(m.beginWrite(spec)())
			run := m.confirmed()
			m.updateModal(run())
			if m.modal == nil || m.modal.state != modalDone {
				t.Fatalf("modal = %+v", m.modal)
			}
			if s := m.current(); s != nil && s.Name == "pr" {
				t.Fatalf("a %s opened a pull-request screen: %+v", action, s)
			}
		})
	}
}

// A create that failed made nothing to go to: the modal shows the failure and
// no screen is pushed, even if a result somehow rode along with the error.
func TestAFailedCreateOpensNoScreen(t *testing.T) {
	opts, _ := writerOpts(t, nil)
	m := newModel(opts)
	before := len(m.stack)
	m.gen++
	m.modal = &modal{gen: m.gen, spec: writeSpec{Action: "create", Repo: testRepo()}, state: modalRunning}
	m.updateModal(writeDoneMsg{gen: m.gen, err: errors.New("409 conflict"), created: &forge.PullRequest{ID: 9}})
	if m.modal == nil || m.modal.state != modalFailed {
		t.Fatalf("modal = %+v", m.modal)
	}
	if len(m.stack) != before {
		t.Fatalf("a failed create pushed a screen: %d -> %d", before, len(m.stack))
	}
}
