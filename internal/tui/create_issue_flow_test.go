package tui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bppdddqqqq/antler/internal/create"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

type fakeIssueWriter struct {
	buf     *bytes.Buffer
	dryRun  bool
	created []create.IssuePlan
	// assigned is every key a sent (not dry-run) Assign named, so a test can
	// see which organisation's writer an assign reached.
	assigned []string
}

func (w *fakeIssueWriter) Assign(_ context.Context, key, _ string) error {
	if w.dryRun {
		fmt.Fprintf(w.buf, "\n  [dry-run] PUT https://example.invalid/issue/%s/assignee\n  [dry-run] nothing was sent.\n", key)
		return nil
	}
	w.assigned = append(w.assigned, key)
	return nil
}

func (w *fakeIssueWriter) Create(_ context.Context, p create.IssuePlan) (string, error) {
	if w.dryRun {
		fmt.Fprintf(w.buf, "\n  [dry-run] POST https://example.invalid/rest/api/2/issue\n  [dry-run] nothing was sent.\n")
		return "", nil
	}
	w.created = append(w.created, p)
	return "PROJ-101", nil
}

func issueCreateOpts(t *testing.T, plan func(context.Context, create.IssueRequest) (create.IssuePlan, error)) (Options, *[]*fakeIssueWriter) {
	t.Helper()
	made := &[]*fakeIssueWriter{}
	if plan == nil {
		plan = func(_ context.Context, r create.IssueRequest) (create.IssuePlan, error) {
			return create.IssuePlan{
				Intent:  tracker.CreateIntent{Project: r.Project, Type: r.Type, Summary: r.Summary, Description: r.Description},
				Summary: "  CREATE a " + r.Type + " in Jira project " + r.Project + "?",
			}, nil
		}
	}
	return Options{
		JiraProject: "PROJ",
		// A reader, as the pull-request create tests carry Code: the new
		// issue's screen reads it, and with nothing to read from that read
		// fails and the status says so instead of "created".
		Issues: &fakeIssues{issue: &tracker.Issue{Key: "PROJ-101", Summary: "It broke"}},
		NewIssueWriter: func(dryRun bool) (IssueWriter, *bytes.Buffer, error) {
			var buf bytes.Buffer
			w := &fakeIssueWriter{buf: &buf, dryRun: dryRun}
			*made = append(*made, w)
			return w, &buf, nil
		},
		PlanIssueCreate: plan,
		IssueCreateDefaults: func(context.Context, string) create.IssueDefaults {
			return create.IssueDefaults{Project: "PROJ", HasTypes: true, Type: "Task",
				Types: []create.IssueType{{Name: "Task"}, {Name: "Sub-task", Subtask: true}}}
		},
	}, made
}

// onIssueList is a model on a plain issue list with one row, PROJ-1.
func onIssueList(t *testing.T, opts Options) model {
	t.Helper()
	m := newModel(opts)
	m.push(Screen{Name: "issues", Key: key("jira", "issues", "test"),
		rowsFn:   func() []listRow { return []listRow{{Cells: []string{"PROJ-1"}, Payload: issuePick{Key: "PROJ-1"}}} },
		onAction: issueActionsFor(opts, "")})
	return m
}

func TestIOpensAnIssueTemplateAndCreatesTheIssue(t *testing.T) {
	opts, made := issueCreateOpts(t, nil)
	edit, seen := scriptedEditor(t, func(tpl string) string { return fill(t, tpl, "It broke", "# Steps") })
	opts.editorFn = edit
	got := drive(t, onIssueList(t, opts), rune1('I'))
	if len(*seen) != 1 || !strings.Contains((*seen)[0], "Project: PROJ\nType: Task\n") ||
		!strings.Contains((*seen)[0], "Related: \n") {
		t.Fatalf("templates = %q; a list's I starts a plain issue", *seen)
	}
	if got.modal == nil || got.modal.state != modalConfirm || got.modal.spec.IssueCreate == nil {
		t.Fatalf("modal = %+v status = %q", got.modal, got.status)
	}
	if !strings.Contains(got.modal.preview, "CREATE a Task in Jira project PROJ?") ||
		!strings.Contains(got.modal.preview, "[dry-run] POST") {
		t.Fatalf("preview =\n%s", got.modal.preview)
	}
	for _, r := range "yes" {
		got = drive(t, got, rune1(r))
	}
	got = drive(t, got, tea.KeyMsg{Type: tea.KeyEnter})
	var sent []create.IssuePlan
	for _, w := range *made {
		sent = append(sent, w.created...)
	}
	if len(sent) != 1 || sent[0].Intent.Summary != "It broke" || sent[0].Intent.Description != "# Steps" {
		t.Fatalf("sent %+v", sent)
	}
	if s := got.current(); s == nil || s.Name != "issue" || s.Title != "PROJ-101" {
		t.Fatalf("screen = %+v; want the new issue", s)
	}
	if !strings.Contains(got.status, "created PROJ-101") {
		t.Fatalf("status = %q", got.status)
	}
}

func TestIOnAnIssuePreFillsRelated(t *testing.T) {
	opts, _ := issueCreateOpts(t, nil)
	edit, seen := scriptedEditor(t, func(tpl string) string { return tpl })
	opts.editorFn = edit
	m := newModel(opts)
	m.push(issueScreen(m.cache, opts, "PROJ-1"))
	drive(t, m, rune1('I'))
	if len(*seen) != 1 || !strings.Contains((*seen)[0], "Related: PROJ-1\n") {
		t.Fatalf("templates = %q", *seen)
	}
}

func TestAMissingRequiredFieldReopensTheEditorWithIt(t *testing.T) {
	calls := 0
	opts, _ := issueCreateOpts(t, func(_ context.Context, r create.IssueRequest) (create.IssuePlan, error) {
		calls++
		if len(r.Fields) == 0 {
			return create.IssuePlan{}, errors.New("cannot create PROJ/Task - required field(s) missing:\n  customfield_10200  Team\nnothing was changed.")
		}
		return create.IssuePlan{Intent: tracker.CreateIntent{Summary: r.Summary}, Summary: "  CREATE a Task in Jira project PROJ?"}, nil
	})
	edit, seen := scriptedEditor(t,
		func(tpl string) string { return fill(t, tpl, "It broke", "why") },
		func(tpl string) string { return strings.Replace(tpl, "Field:", "Field: customfield_10200=Core", 1) },
	)
	opts.editorFn = edit
	got := drive(t, onIssueList(t, opts), rune1('I'))
	if len(*seen) != 2 || !strings.Contains((*seen)[1], "# error:   customfield_10200  Team") || !strings.Contains((*seen)[1], "why") {
		t.Fatalf("templates = %q", *seen)
	}
	if got.modal == nil || got.modal.state != modalConfirm || calls != 2 {
		t.Fatalf("modal = %+v calls = %d", got.modal, calls)
	}
}

func TestAnIssueCreateWhoseReplyNamedNoKeyOpensNothing(t *testing.T) {
	opts, _ := issueCreateOpts(t, nil)
	m := newModel(opts)
	m.modal = &modal{gen: 1, spec: writeSpec{Action: "create-issue"}, state: modalRunning}
	m.gen = 1
	m.updateModal(writeDoneMsg{gen: 1})
	if m.modal == nil || m.modal.state != modalDone {
		t.Fatalf("modal = %+v; with no key there is nothing to open", m.modal)
	}
}

// A new issue shows in every issue list and in the detail of the issues it
// was filed under or linked to -- and nowhere else, since an over-broad sweep
// reads as the TUI losing its place.
func TestAnIssueCreateForgetsTheListsAndTheIssuesItTouched(t *testing.T) {
	m := newModel(Options{})
	stale := []cacheKey{
		key("jira", "issues", "PROJ", "0", "", "0", "updated"),
		key("jira", "mine"),
		key("jira", "jql", "project = PROJ"),
		key("section", string(config.RoleIssues), "Mine"),
		issueKeyFor("", "PROJ-1"),
		issueKeyFor("", "PROJ-2"),
	}
	kept := []cacheKey{
		issueKeyFor("", "PROJ-3"),
		key("bb", "prs", "PROJ/repo-one", "open"),
		key("section", string(config.RoleCode), "Reviews"),
	}
	for _, k := range append(append([]cacheKey{}, stale...), kept...) {
		m.cache.put(k, "x")
	}
	m.invalidate(writeSpec{Action: "create-issue", IssuePlan: &create.IssuePlan{Intent: tracker.CreateIntent{
		Parent: "PROJ-1", Links: []tracker.LinkAdd{{Type: "Relates", Key: "PROJ-2"}},
	}}})
	for _, k := range stale {
		if _, _, ok := m.cache.get(k); ok {
			t.Errorf("%v survived an issue create", k)
		}
	}
	for _, k := range kept {
		if _, _, ok := m.cache.get(k); !ok {
			t.Errorf("%v was dropped by an issue create that does not touch it", k)
		}
	}
}

func TestReadOnlyIOpensNothing(t *testing.T) {
	opts, _ := issueCreateOpts(t, nil)
	opts.ReadOnly = true
	read := false
	opts.IssueCreateDefaults = func(context.Context, string) create.IssueDefaults { read = true; return create.IssueDefaults{} }
	opts.editorFn = func(string) (string, error) { t.Fatal("the editor opened under --read-only"); return "", nil }
	drive(t, onIssueList(t, opts), rune1('I'))
	if read {
		t.Fatal("--read-only read the defaults")
	}
}

func TestAnUnplannedIssueCreateIsRefused(t *testing.T) {
	opts, _ := issueCreateOpts(t, nil)
	w, _, err := issueWriterFor(opts, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := applyIssueWrite(context.Background(), w, writeSpec{Action: "create-issue", IssueCreate: &create.IssueRequest{}}); err == nil {
		t.Fatal("an issue create with no plan reached Create")
	}
}

// I on an issue reads the defaults for THAT issue's project: in an
// organisation with no default project, opts.JiraProject is empty, and the
// template would open with nothing on its Project line.
func TestIOnAnIssueReadsTheDefaultsForThatIssuesProject(t *testing.T) {
	opts, _ := issueCreateOpts(t, nil)
	var asked []string
	opts.IssueCreateDefaults = func(_ context.Context, project string) create.IssueDefaults {
		asked = append(asked, project)
		return create.IssueDefaults{Project: project}
	}
	unchanged := func(tpl string) string { return tpl }
	opts.editorFn, _ = scriptedEditor(t, unchanged, unchanged)

	opts.JiraProject = ""
	m := newModel(opts)
	m.push(issueScreen(m.cache, opts, "OTHER-7"))
	drive(t, m, rune1('I'))

	opts.JiraProject = "PROJ"
	drive(t, onIssueList(t, opts), rune1('I'))

	if strings.Join(asked, "|") != "OTHER|PROJ" {
		t.Fatalf("defaults asked for %q, want OTHER from the issue, then PROJ from the list", asked)
	}
}

func TestTheProjectOfAnIssueKey(t *testing.T) {
	for _, c := range []struct{ related, fallback, want string }{
		{"OTHER-7", "PROJ", "OTHER"},
		{"MY_PROJ2-15", "", "MY_PROJ2"},
		{"acme/widgets#5", "PROJ", "acme/widgets"},
		{"", "PROJ", "PROJ"},
		{"not-a-key", "PROJ", "PROJ"},
		{"proj-1", "PROJ", "PROJ"},
	} {
		if got := issueCreateProject(c.related, c.fallback); got != c.want {
			t.Errorf("issueCreateProject(%q, %q) = %q, want %q", c.related, c.fallback, got, c.want)
		}
	}
}
