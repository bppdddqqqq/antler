package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/markup"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// jiraOpts is a caller-shaped Options: the queries and the sorts are handed
// in, exactly as internal/cli hands them in, because this package must not
// hold a second copy of that query language.
func jiraOpts(src *fakeIssues) Options {
	return Options{
		Issues:      src,
		JiraProject: "PROJ",
		JiraSorts:   []string{"updated", "priority", "key"},
		IssuesQuery: func(project string, sprint bool, assignee string, unassigned bool, sort string) (tracker.Query, error) {
			out := "project = " + project
			if sprint {
				out += " AND sprint in openSprints()"
			}
			if assignee != "" {
				out += ` AND assignee = "` + assignee + `"`
			}
			if unassigned {
				out += " AND assignee IS EMPTY"
			}
			return tracker.Query{Raw: out + " ORDER BY " + sort}, nil
		},
		MineQuery: func() (tracker.Query, error) {
			return tracker.Query{Raw: "assignee = currentUser() AND statusCategory != Done ORDER BY updated DESC"}, nil
		},
		IssueCaps: tracker.Capabilities{
			Features: []string{tracker.FeatureRawQuery, tracker.FeatureSprint},
			Language: tracker.LanguageJQL,
		},
	}
}

// fakeIssues stands in for a tracker adapter. It records the Query it was
// handed, which is how the tests still check the caller's JQL reached the
// server now that the screens no longer build a request.
type fakeIssues struct {
	issues   []tracker.Issue
	issue    *tracker.Issue
	comments []tracker.Comment
	err      error
	// detailErr, when set, fails one issue's own read (and its comments)
	// while the search still answers -- a list whose rows' details fail.
	detailErr func(key string) error
	gotQuery  []tracker.Query
	// gotLimit is every Search's limit, in order.
	gotLimit []int
	// gotPaths records every issue key asked for, which is what the debounce
	// tests count: the question "how many fetches did scrolling cause" is the
	// same one whether the seam is a URL or a method.
	gotPaths []string
	// gotCtx is the context each Issue fetch was handed, so a test can watch
	// the model cancel one.
	gotCtx []context.Context
	// commentCalls counts Comments, which the request-budget tests need: an
	// issue row's detail is two keys, and a duplicate of either is a request.
	commentCalls int
	// total and commentTotal, when set, are the server's counts Search and
	// Comments report in place of len(): what a capped read is told.
	total, commentTotal int
	// commentsErr fails the comments read alone, the issue's own read
	// answering: the half of a detail that is an extra.
	commentsErr error
}

func (f *fakeIssues) Issue(ctx context.Context, key string, _ []string) (*tracker.Issue, error) {
	f.gotPaths = append(f.gotPaths, key)
	f.gotCtx = append(f.gotCtx, ctx)
	if f.err != nil {
		return nil, f.err
	}
	if f.detailErr != nil {
		if err := f.detailErr(key); err != nil {
			return nil, err
		}
	}
	return f.issue, nil
}

func (f *fakeIssues) Search(_ context.Context, q tracker.Query, limit int) ([]tracker.Issue, int, error) {
	f.gotQuery = append(f.gotQuery, q)
	f.gotLimit = append(f.gotLimit, limit)
	if f.err != nil {
		return nil, 0, f.err
	}
	if f.total != 0 {
		return f.issues, f.total, nil
	}
	return f.issues, len(f.issues), nil
}

func (f *fakeIssues) Comments(_ context.Context, key string, _ int) ([]tracker.Comment, int, error) {
	f.commentCalls++
	if f.err != nil {
		return nil, 0, f.err
	}
	if f.commentsErr != nil {
		return nil, 0, f.commentsErr
	}
	if f.detailErr != nil {
		if err := f.detailErr(key); err != nil {
			return nil, 0, err
		}
	}
	if f.commentTotal != 0 {
		return f.comments, f.commentTotal, nil
	}
	return f.comments, len(f.comments), nil
}

// issueFor is the shape the row tests need, spelled once.
func issueFor(key, summary, status, priority, assignee string) tracker.Issue {
	iss := tracker.Issue{
		Key: key, Summary: summary, Status: status, Priority: priority,
		Updated: "2026-09-14T10:00:00.000+0200",
	}
	if assignee != "" {
		// ID is the source-local login, which is what round-trips in JQL.
		iss.Assignee = &tracker.User{ID: assignee + ".login", DisplayName: assignee}
	}
	return iss
}

func TestTheJiraMenuOffersTheFourWaysIn(t *testing.T) {
	opts := jiraOpts(&fakeIssues{})
	m := newModel(opts)
	rows := screenRows(t, &m, jiraMenuScreen(m.cache, opts))
	joined := ""
	for _, r := range rows {
		joined += r.text() + "\n"
	}
	for _, want := range []string{"My issues", "Project issues", "Current sprint", "JQL"} {
		if !strings.Contains(joined, want) {
			t.Errorf("the menu does not offer %q:\n%s", want, joined)
		}
	}
}

// The column beside the key is the one the list is SORTED by, because the
// column you are sorting by is the column you care about. key and summary
// fall back to status: both are already on the row, and repeating one would
// spend the only spare column saying nothing.
func TestAnIssueRowShowsTheColumnTheListIsSortedBy(t *testing.T) {
	issues := []tracker.Issue{issueFor("PROJ-1", "a summary", "In Progress", "High", "Ann")}
	for _, tc := range []struct{ sort, want string }{
		{"assignee", "Ann"},
		{"priority", "High"},
		// As every pane says a moment (when): two days before detailNow.
		{"updated", "2d ago"},
		{"status", "In Progress"},
		{"key", "In Progress"},
		{"summary", "In Progress"},
		{"", "In Progress"},
	} {
		rows := issueRows(issues, tc.sort, detailNow)
		if !strings.Contains(rows[0].text(), tc.want) {
			t.Errorf("sorted by %q the row is %q, want it to show %q", tc.sort, rows[0].text(), tc.want)
		}
	}
}

// A project key past issue 999 must grow the column rather than lose a digit
// to render.Fit's ellipsis: the key is the one cell a reader retypes into
// `antler issue <KEY>` or a browser, and no fixture key is ever long enough to
// catch a regression back to a fixed Width -- issueColumns' own declaration
// is what this reads, not a column built for the test.
func TestALongIssueKeyGrowsTheColumnRatherThanBeingCut(t *testing.T) {
	long := "A-VERY-LONG-PROJECT-KEY-1234"
	issues := []tracker.Issue{issueFor(long, "a summary", "Open", "", "")}
	rows := issueRows(issues, "status", detailNow)
	cols := resolveColumns(issueColumns, cellsOf(rows))
	got := renderCells(rows[0].Cells, cols, 60)
	if !strings.HasPrefix(got, long+" ") {
		t.Fatalf("row = %q, want the key intact and followed by its neighbour", got)
	}
	if strings.Contains(got, "…") {
		t.Fatalf("row = %q, the key must never be cut with an ellipsis", got)
	}
}

func TestAnUnassignedIssueSaysSoWhenSortedByAssignee(t *testing.T) {
	rows := issueRows([]tracker.Issue{{Key: "PROJ-1"}}, "assignee", detailNow)
	if !strings.Contains(rows[0].text(), "unassigned") {
		t.Fatalf("row = %q", rows[0].text())
	}
}

// A priority name the server does not use is left unstyled rather than
// guessed: a wrong colour on a status row is a wrong signal, and instances
// name their priorities differently.
func TestOnlyAKnownPriorityCarriesAStyle(t *testing.T) {
	for _, tc := range []struct{ name, want string }{
		{"Highest", "warn"}, {"High", "warn"}, {"high", "warn"},
		{"Low", "muted"}, {"Lowest", "muted"},
		{"Medium", ""}, {"Blocker", ""}, {"", ""},
	} {
		rows := issueRows([]tracker.Issue{{Key: "K", Priority: tc.name}}, "", detailNow)
		if rows[0].Style != tc.want {
			t.Errorf("priority %q styled %q, want %q", tc.name, rows[0].Style, tc.want)
		}
	}
}

// The query is the CLI's, handed in. Two copies of a query language drift,
// and the failure mode is a list quietly showing the wrong issues.
func TestTheIssueListPostsTheQueryTheCallerBuilt(t *testing.T) {
	src := &fakeIssues{issues: []tracker.Issue{issueFor("PROJ-1", "a summary", "Open", "High", "Ann")}}
	opts := jiraOpts(src)
	m := newModel(opts)
	rows := screenRows(t, &m, issuesScreen(m.cache, opts, issueScope{Project: "PROJ"}, "updated"))
	if len(rows) != 1 || !strings.Contains(rows[0].text(), "PROJ-1") {
		t.Fatalf("rows = %+v", rows)
	}
	if len(src.gotQuery) != 1 {
		t.Fatalf("%d searches, want one", len(src.gotQuery))
	}
	// The JQL itself, not a marshalled request body: the screen hands the
	// adapter a tracker.Query and the adapter decides what the request looks
	// like. maxResults left with it -- that is the adapter's business now, and
	// asserting it here would be this package pinning a request it no longer
	// builds.
	for _, want := range []string{"project = PROJ", "ORDER BY updated"} {
		if !strings.Contains(src.gotQuery[0].Raw, want) {
			t.Errorf("the query does not carry %q: %s", want, src.gotQuery[0].Raw)
		}
	}
}

func TestMyIssuesUsesTheWorklistQuery(t *testing.T) {
	src := &fakeIssues{}
	opts := jiraOpts(src)
	m := newModel(opts)
	screenRows(t, &m, myIssuesScreen(m.cache, opts))
	if len(src.gotQuery) != 1 {
		t.Fatalf("%d searches, want one", len(src.gotQuery))
	}
	if !strings.Contains(src.gotQuery[0].Raw, "currentUser()") {
		t.Fatalf("the query is not the worklist one: %s", src.gotQuery[0].Raw)
	}
}

// Each sort caches separately, so cycling back to one you have seen is
// instant -- and the cache key reads as the thing a person chose, not as the
// ORDER BY clause behind it.
func TestCyclingTheSortReplacesTheScreenAndKeysOnTheSortName(t *testing.T) {
	opts := jiraOpts(&fakeIssues{})
	m := newModel(opts)
	first := issuesScreen(m.cache, opts, issueScope{Project: "PROJ"}, "updated")
	next := replacedBy(t, first.onCycle())
	if next.Key.joined == first.Key.joined {
		t.Fatal("cycling kept the same cache key")
	}
	if !strings.Contains(next.Key.String(), "priority") {
		t.Fatalf("key = %s, want the sort's NAME in it", next.Key)
	}
	if !strings.Contains(next.Title, "priority") {
		t.Fatalf("title = %q, want it to name the ordering in force", next.Title)
	}
}

// A sort outside the list restarts it rather than sticking, and a list handed
// no sorts at all does not divide by zero.
func TestTheSortCycleSurvivesANameItDoesNotKnow(t *testing.T) {
	sorts := []string{"updated", "priority"}
	if got := nextJiraSort(sorts, "nonsense"); got != "updated" {
		t.Fatalf("an unknown sort went to %q, want the first", got)
	}
	if got := nextJiraSort(sorts, "priority"); got != "updated" {
		t.Fatalf("the cycle does not wrap: got %q", got)
	}
	if got := nextJiraSort(nil, "updated"); got != "updated" {
		t.Fatalf("with no sorts configured the sort changed to %q", got)
	}
}

// The description arrives as rows the adapter converted, and their styles are
// what the pane draws. This renderer no longer calls markup.WikiToLines itself:
// deciding that a Jira description is wiki markup rather than Markdown or ADF
// is the adapter's, and a second answer here is the standing precedent
// CLAUDE.md records against.
func TestTheIssueDetailDrawsTheRowsTheAdapterConverted(t *testing.T) {
	issue := &tracker.Issue{
		Key: "PROJ-1", Summary: "a summary",
		Status: "Open", Type: "Bug", Priority: "High",
		Assignee:    &tracker.User{DisplayName: "Ann"},
		Reporter:    &tracker.User{DisplayName: "Bo"},
		Description: tracker.Doc{Rows: markup.WikiToLines("h2. What happened\n* first\n* second")},
	}
	d := renderIssue(issue, nil, nil, detailNow)
	var heading bool
	var text []string
	for _, r := range d.Rows {
		text = append(text, r.Text)
		if r.Style == "heading" && strings.Contains(r.Text, "What happened") {
			heading = true
		}
	}
	joined := strings.Join(text, "\n")
	for _, want := range []string{"PROJ-1", "a summary", "Bug", "Open", "Ann", "Bo", "- first"} {
		if !strings.Contains(joined, want) {
			t.Errorf("the detail does not carry %q:\n%s", want, joined)
		}
	}
	if !heading {
		t.Fatalf("the wiki heading lost its style:\n%s", joined)
	}
}

func TestAnIssueWithNoDescriptionSaysSo(t *testing.T) {
	d := renderIssue(&tracker.Issue{Key: "PROJ-1"}, nil, nil, detailNow)
	var joined string
	for _, r := range d.Rows {
		joined += r.Text + "\n"
	}
	if !strings.Contains(joined, "(none)") {
		t.Fatalf("an empty description must say so:\n%s", joined)
	}
}

func TestIssueCommentsAppearUnderTheDescriptionWhenTheyLand(t *testing.T) {
	comments := []tracker.Comment{{
		Author: tracker.User{DisplayName: "Ann"}, Created: "2026-09-14T10:00:00.000+0200",
		Body: tracker.Doc{Rows: markup.WikiToLines("a remark")},
	}}
	d := renderIssue(&tracker.Issue{Key: "PROJ-1"}, comments, nil, detailNow)
	var joined string
	for _, r := range d.Rows {
		joined += r.Text + "\n"
	}
	if !strings.Contains(joined, "Comments") || !strings.Contains(joined, "a remark") {
		t.Fatalf("the comments did not reach the detail:\n%s", joined)
	}
	if strings.Index(joined, "Description") > strings.Index(joined, "a remark") {
		t.Fatal("the comments came before the description")
	}
}

// The rollup carries User.ID -- the source-local login -- and never the
// display name: only the login round-trips as `assignee = "..."` in JQL, and
// carrying the wrong one gives a query that matches nothing, which reads on
// screen as "that person has no issues" rather than as a bug.
//
// ID is the right field across deployments as well as within one: tracker.User
// has no separate login (#45), and ID is documented as source-local -- Data
// Centre's name, Cloud's accountId -- each of which is what its own JQL wants.
func TestAssigneeRowsRollUpTheFetchedPageBusiestFirst(t *testing.T) {
	issues := []tracker.Issue{
		{Key: "A", Assignee: &tracker.User{ID: "ann.login", DisplayName: "Ann"}},
		{Key: "B", Assignee: &tracker.User{ID: "bo.login", DisplayName: "Bo"}},
		{Key: "C", Assignee: &tracker.User{ID: "bo.login", DisplayName: "Bo"}},
		{Key: "D"},
	}
	rows := assigneeRows(issues)
	if len(rows) != 3 {
		t.Fatalf("%d rows, want two people and the unassigned bucket", len(rows))
	}
	if !strings.Contains(rows[0].text(), "Bo") {
		t.Fatalf("row 0 = %q, want the busiest first", rows[0].text())
	}
	first, _ := rows[0].Payload.(assigneePick)
	if first.Login != "bo.login" {
		t.Fatalf("the row carries %q, want the login that round-trips in JQL", first.Login)
	}
	last, _ := rows[2].Payload.(assigneePick)
	if !last.Unassigned || last.Login != "" {
		t.Fatalf("the last row is %+v, want the unassigned bucket", last)
	}
}

// Someone whose entry carries no login is dropped. A row that cannot build a
// query is worse than no row: it looks pickable and then returns nothing.
func TestAnAssigneeWithNoLoginIsDroppedRatherThanShown(t *testing.T) {
	rows := assigneeRows([]tracker.Issue{
		{Key: "A", Assignee: &tracker.User{DisplayName: "No Login"}},
	})
	if len(rows) != 0 {
		t.Fatalf("rows = %+v, want none", rows)
	}
}

// Picking a person keeps every filter that was already in force: from the
// current-sprint list you get that person's sprint issues, not their whole
// backlog. Three flat modes could not express that, which is why the scope is
// a record.
func TestPickingAnAssigneeStaysInsideTheScopeItCameFrom(t *testing.T) {
	opts := jiraOpts(&fakeIssues{})
	m := newModel(opts)
	scope := issueScope{Project: "PROJ", Sprint: true}
	s := assigneesScreen(m.cache, opts, scope, "updated", nil, "")
	pushed := pushedBy(t, s.onEnter(assigneePick{Login: "ann.login"}))
	if !strings.Contains(pushed.Key.String(), "ann.login") {
		t.Fatalf("key = %s, want the person picked", pushed.Key)
	}
	if !strings.Contains(pushed.Title, "current sprint") {
		t.Fatalf("title = %q, want the sprint filter carried through", pushed.Title)
	}
}

// The picker only knows the page that was fetched, and its title says so. A
// picker that silently omitted a colleague would be worse than one that
// admits its scope.
func TestTheAssigneePickerSaysItOnlyKnowsTheFetchedPage(t *testing.T) {
	opts := jiraOpts(&fakeIssues{})
	m := newModel(opts)
	s := assigneesScreen(m.cache, opts, issueScope{Project: "PROJ"}, "updated", nil, "")
	if !strings.Contains(s.Title, "fetched page") {
		t.Fatalf("title = %q", s.Title)
	}
}

// A list with no scope of its own -- my issues, a JQL result -- must not have
// the configured project printed over it as though it had one. The caller
// says so explicitly; deriving the title from the scope unconditionally is
// exactly the bug this parameter fixes.
func TestAPickerOverAScopelessListDoesNotClaimAProject(t *testing.T) {
	opts := jiraOpts(&fakeIssues{})
	m := newModel(opts)
	s := assigneesScreen(m.cache, opts, issueScope{Project: "PROJ"}, "updated", nil, "Assignees - fetched page")
	if strings.Contains(s.Title, "PROJ") {
		t.Fatalf("title = %q, want no project on a list that has none", s.Title)
	}
}

// Every Jira screen has its own cache entry, so none of them shows another's
// content and `r` refreshes the right thing.
func TestEachJiraScreenIsKeyedSeparately(t *testing.T) {
	opts := jiraOpts(&fakeIssues{})
	c := newCache(nil)
	screens := []Screen{
		issuesScreen(c, opts, issueScope{Project: "PROJ"}, "updated"),
		issuesScreen(c, opts, issueScope{Project: "PROJ", Sprint: true}, "updated"),
		issuesScreen(c, opts, issueScope{Project: "PROJ"}, "priority"),
		myIssuesScreen(c, opts),
		jqlScreen(c, opts, "JQL", "project = OTHER"),
		issueScreen(c, opts, "PROJ-1"),
		issueCommentsScreen(c, opts, "PROJ-1"),
	}
	seen := map[string]string{}
	for _, s := range screens {
		if other, clash := seen[s.Key.joined]; clash {
			t.Fatalf("%s and %s share the cache key %s", other, s.Name, s.Key)
		}
		seen[s.Key.joined] = s.Name
	}
}

// `a` assigns the selected issue to whoever is running this, and it is the
// one issue write that needs no prose and no field lookup.
func TestAssignIsOfferedWhereverAnIssueIsTheSubject(t *testing.T) {
	opts := jiraOpts(&fakeIssues{})
	c := newCache(nil)
	for _, s := range []Screen{
		issuesScreen(c, opts, issueScope{Project: "PROJ"}, "updated"),
		myIssuesScreen(c, opts),
		jqlScreen(c, opts, "JQL", "project = PROJ"),
		issueScreen(c, opts, "PROJ-1"),
		// A comment row names no issue; the screen supplies the one it is on.
		issueCommentsScreen(c, opts, "PROJ-1"),
	} {
		row := any(issuePick{Key: "PROJ-1"})
		if s.Name == "issue-comments" {
			row = issueCommentRow{index: 0}
		}
		cmd := s.onAction("assign", actionContext{Row: row})
		if cmd == nil {
			t.Fatalf("%s offered no assign", s.Name)
		}
		msg, ok := cmd().(beginWriteMsg)
		if !ok {
			t.Fatalf("%s produced %T", s.Name, cmd())
		}
		if msg.spec.Action != "assign" || msg.spec.Key != "PROJ-1" {
			t.Fatalf("%s built %+v", s.Name, msg.spec)
		}
	}
}

// `t` is deliberately not wired: it has to read the ticket's available moves
// and what each one requires before it can offer anything, so it stays an
// inert hint that hands the user the command.
func TestTransitionIsNotOfferedFromAnIssueScreen(t *testing.T) {
	opts := jiraOpts(&fakeIssues{})
	s := issueScreen(newCache(nil), opts, "PROJ-1")
	if cmd := s.onAction("transition", actionContext{Row: issuePick{Key: "PROJ-1"}}); cmd != nil {
		t.Fatal("transition was offered; it cannot be, it has no moves to offer yet")
	}
}

// ---------- one issue, split ----------

func twoComments() []tracker.Comment {
	return []tracker.Comment{
		{ID: "1", Author: tracker.User{DisplayName: "Ann"}, Created: "2026-09-14T10:00:00.000+0200",
			Body: tracker.Doc{Rows: markup.WikiToLines("first remark")}},
		{ID: "2", Author: tracker.User{DisplayName: "Bo"}, Created: "2026-09-15T09:30:00.000+0200",
			Body: tracker.Doc{Rows: markup.WikiToLines("\nsecond remark\nand more")}},
	}
}

func rowsText(rows []markup.Row) string {
	var out string
	for _, r := range rows {
		out += r.Text + "\n"
	}
	return out
}

// The issue screen is split the way a pull request's is: the description on
// one row, the comments on another that Enter opens.
func TestTheIssueScreenOffersDescriptionAndComments(t *testing.T) {
	opts := jiraOpts(&fakeIssues{issue: &tracker.Issue{Key: "PROJ-1"}})
	m := newModel(opts)
	rows := screenRows(t, &m, issueScreen(m.cache, opts, "PROJ-1"))
	if len(rows) != 2 || !strings.Contains(rows[0].text(), "Description") || !strings.Contains(rows[1].text(), "Comments") {
		t.Fatalf("rows = %v, want Description then Comments", rows)
	}
	// Both rows are the issue, so `o`, `y`, `i` and `a` answer on either.
	for i, r := range rows {
		if p, ok := r.Payload.(issuePick); !ok || p.Key != "PROJ-1" {
			t.Errorf("row %d carries %#v, want the issue", i, r.Payload)
		}
	}
}

// Each row shows its own half and only that: the comments are not under the
// description any more, and the Comments row is not the description.
func TestEachIssueRowShowsItsOwnHalf(t *testing.T) {
	opts := jiraOpts(&fakeIssues{})
	c := newCache(nil)
	c.put(issueKeyFor("", "PROJ-1"), &tracker.Issue{Key: "PROJ-1", Summary: "the summary",
		Description: tracker.Doc{Rows: markup.WikiToLines("the description")}})
	c.put(issueCommentsKey("", "PROJ-1"), twoComments())
	s := issueScreen(c, opts, "PROJ-1")

	d, fetch := s.onSelect(issuePick{Key: "PROJ-1"}, 60)
	desc := rowsText(d.Rows)
	if fetch != nil || !strings.Contains(desc, "the description") || strings.Contains(desc, "first remark") {
		t.Fatalf("the Description row drew (fetch %v):\n%s", fetch, desc)
	}
	d, fetch = s.onSelect(issuePick{Key: "PROJ-1", Comments: true}, 60)
	got := rowsText(d.Rows)
	if fetch != nil || !strings.Contains(got, "first remark") || !strings.Contains(got, "second remark") ||
		strings.Contains(got, "the description") {
		t.Fatalf("the Comments row drew (fetch %v):\n%s", fetch, got)
	}
}

// A list's pane is still the preview of both, as it was before the split.
func TestAListsPaneStillShowsTheDescriptionAndTheComments(t *testing.T) {
	c := newCache(nil)
	c.put(issueKeyFor("", "PROJ-1"), &tracker.Issue{Key: "PROJ-1"})
	c.put(issueCommentsKey("", "PROJ-1"), twoComments())
	d, _ := issueDetail(c, jiraOpts(&fakeIssues{}))(issuePick{Key: "PROJ-1"}, 60)
	if got := rowsText(d.Rows); !strings.Contains(got, "Description") || !strings.Contains(got, "first remark") {
		t.Fatalf("the list's pane lost a half:\n%s", got)
	}
}

// The Comments row waits for the comments, not for the issue: the issue
// landing first must not draw an empty comment list.
func TestTheCommentsRowWaitsForTheComments(t *testing.T) {
	c := newCache(nil)
	c.put(issueKeyFor("", "PROJ-1"), &tracker.Issue{Key: "PROJ-1"})
	s := issueScreen(c, jiraOpts(&fakeIssues{}), "PROJ-1")
	d, fetch := s.onSelect(issuePick{Key: "PROJ-1", Comments: true}, 60)
	if d.Text != "loading..." {
		t.Fatalf("drew %+v before the comments landed", d)
	}
	if len(fetch) != 1 || fetch[0].key != issueCommentsKey("", "PROJ-1") {
		t.Fatalf("fetch = %+v, want the comments alone", fetch)
	}
}

// On the one-request path a failed read leaves the comments key empty for
// good; the Comments row says why rather than loading forever.
func TestTheCommentsRowNamesAFailedOneRequestRead(t *testing.T) {
	c := newCache(nil)
	c.put(issueKeyFor("", "PROJ-1"), errors.New("HTTP 500"))
	opts := jiraOpts(&fakeIssues{})
	opts.Issues = &combinedIssues{fakeIssues: &fakeIssues{}}
	s := issueScreen(c, opts, "PROJ-1")
	d, fetch := s.onSelect(issuePick{Key: "PROJ-1", Comments: true}, 60)
	if fetch != nil || !strings.Contains(d.Text, "HTTP 500") {
		t.Fatalf("drew %+v with fetch %v, want the error and no request", d, fetch)
	}
}

// On the two-request path the issue's own failure says nothing about the
// comments, which are still on their way.
func TestTheCommentsRowKeepsWaitingWhenOnlyTheIssueFailed(t *testing.T) {
	c := newCache(nil)
	c.put(issueKeyFor("", "PROJ-1"), errors.New("HTTP 500"))
	s := issueScreen(c, jiraOpts(&fakeIssues{}), "PROJ-1")
	d, fetch := s.onSelect(issuePick{Key: "PROJ-1", Comments: true}, 60)
	if d.Text != "loading..." || len(fetch) != 1 {
		t.Fatalf("drew %+v with fetch %v, want the comments still loading", d, fetch)
	}
}

func TestEnterOnTheCommentsRowOpensTheCommentsScreen(t *testing.T) {
	opts := jiraOpts(&fakeIssues{})
	s := issueScreen(newCache(nil), opts, "PROJ-1")
	if cmd := s.onEnter(issuePick{Key: "PROJ-1"}); cmd != nil {
		t.Fatal("Enter on the Description row went somewhere; there is nowhere further to go")
	}
	msg, ok := s.onEnter(issuePick{Key: "PROJ-1", Comments: true})().(pushMsg)
	if !ok || msg.screen.Name != "issue-comments" || msg.screen.Title != "Comments PROJ-1" {
		t.Fatalf("Enter on Comments produced %#v", msg)
	}
}

// One row per comment, and selecting one shows that comment alone.
func TestTheCommentsScreenIsOneRowPerCommentAndShowsOneAtATime(t *testing.T) {
	src := &fakeIssues{comments: twoComments()}
	opts := jiraOpts(src)
	m := newModel(opts)
	rows := screenRows(t, &m, issueCommentsScreen(m.cache, opts, "PROJ-1"))
	if len(rows) != 2 {
		t.Fatalf("rows = %v, want one per comment", rows)
	}
	// The first line WITH text: the second body opens on a blank line.
	for i, want := range []string{"2026-09-14 Ann first remark", "2026-09-15 Bo second remark"} {
		if got := rows[i].text(); got != want {
			t.Errorf("row %d = %q, want %q", i, got, want)
		}
	}
	d, _ := m.current().onSelect(rows[1].Payload, 60)
	got := rowsText(d.Rows)
	if !strings.Contains(got, "and more") || strings.Contains(got, "first remark") || !strings.Contains(d.Title, "2/2") {
		t.Fatalf("the second comment drew %q:\n%s", d.Title, got)
	}
}

func TestACommentsScreenWithNoneSaysSo(t *testing.T) {
	opts := jiraOpts(&fakeIssues{})
	m := newModel(opts)
	rows := screenRows(t, &m, issueCommentsScreen(m.cache, opts, "PROJ-1"))
	if len(rows) != 1 || !strings.Contains(rows[0].text(), "no comments") {
		t.Fatalf("rows = %v", rows)
	}
}

// Arriving from the issue screen asks for nothing: the comments are already
// under the key the detail filled.
func TestTheCommentsScreenReusesTheCommentsTheDetailFetched(t *testing.T) {
	src := &fakeIssues{}
	opts := jiraOpts(src)
	m := newModel(opts)
	m.cache.put(issueCommentsKey("", "PROJ-1"), twoComments())
	if cmd := m.push(issueCommentsScreen(m.cache, opts, "PROJ-1")); cmd != nil {
		runCmd(t, cmd)
	}
	if src.commentCalls != 0 {
		t.Fatalf("asked for the comments %d times, want none", src.commentCalls)
	}
	if len(m.list.Rows) != 2 {
		t.Fatalf("rows = %v", m.list.Rows)
	}
}

// The screen's own load reports a failure. The detail's degrades to an empty
// list, because there the comments are an extra; here they are the screen.
func TestTheCommentsScreenReportsAFailedLoad(t *testing.T) {
	src := &fakeIssues{err: errors.New("HTTP 500")}
	opts := jiraOpts(src)
	s := issueCommentsScreen(newCache(nil), opts, "PROJ-1")
	msg, ok := s.load()().(loadedMsg)
	if !ok || msg.err == nil {
		t.Fatalf("load produced %#v, want the error", msg)
	}
}

var _ = forge.RepoRef{}
