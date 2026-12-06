package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/pkg/forge"
)

// TestThePRListRendersTheModelNotAPayload is amendment A1 as a test.
//
// The screen is handed forge.PullRequest values, so nothing in internal/tui
// knows what shape a server sent. What this replaces is a test of parsePRs,
// a hand-rolled decoder of Bitbucket's values[].author.user.name -- a second
// answer to a question pkg/forge/bitbucket already answers, and one that
// could not have read a GitLab source at all.
func TestThePRListRendersTheModelNotAPayload(t *testing.T) {
	prs := []forge.PullRequest{{
		ID:     823,
		Title:  "Fix the thing",
		State:  "OPEN",
		Author: forge.User{Name: "pat", DisplayName: "Pat Sample"},
	}}
	got := prRows(prs, "")
	if len(got) != 1 {
		t.Fatalf("got %d rows, want 1", len(got))
	}
	if !strings.Contains(got[0].text(), "#823") || !strings.Contains(got[0].text(), "Fix the thing") {
		t.Fatalf("row = %q", got[0].text())
	}
}

// prLine is the row as the pane draws it: the cells laid out under the
// screen's own columns, in the width the pane has. Asserting on the cells
// alone would grade what prRows believed rather than what a reader sees, which
// is the gap this whole issue is about.
func prLine(prs []forge.PullRequest, width int) string {
	rows := prRows(prs, "")
	return renderCells(rows[0].Cells, resolveColumns(prColumns, cellsOf(rows)), width)
}

// Titles are hard-capped through render.Fit, not render.Trunc: Trunc APPENDS a
// note saying how much it cut, which makes its result longer than the column
// it was meant to fit -- wrong for a fixed-width list. See render.Fit's doc
// comment for why the two functions must stay separate.
func TestALongTitleIsFitToTheColumn(t *testing.T) {
	long := "0123456789012345678901234567890123456789012345678901234567890123456789"
	line := prLine([]forge.PullRequest{{ID: 1, Title: long, State: "OPEN"}}, 40)
	if n := len([]rune(line)); n > 40 {
		t.Fatalf("line is %d runes wide, want <= 40: %q", n, line)
	}
	if !strings.HasSuffix(strings.TrimSpace(line), "…") {
		t.Fatalf("a fitted title must end in the ellipsis render.Fit adds: %q", line)
	}
}

// A PR id past 99999 must grow the column rather than lose a digit to
// render.Fit's ellipsis: `#823` is the one cell a reader retypes into `antler pr
// <id>` or a browser, and no fixture id is ever long enough to catch a
// regression back to a fixed Width -- prColumns' own declaration is what
// prLine reads through resolveColumns. The width is wide enough that the
// title needs no cutting either, so any ellipsis in the line can only be the
// id's.
func TestALongPRIDGrowsTheColumnRatherThanBeingCut(t *testing.T) {
	line := prLine([]forge.PullRequest{{ID: 123456, Title: "Fix the thing", State: "OPEN"}}, 60)
	if !strings.HasPrefix(line, "#123456 ") {
		t.Fatalf("line = %q, want the id intact and followed by its neighbour", line)
	}
	if strings.Contains(line, "…") {
		t.Fatalf("line = %q, the PR id must never be cut with an ellipsis", line)
	}
}

func TestAnEmptyListSaysSoRatherThanRenderingNothing(t *testing.T) {
	lines := prRows(nil, "")
	if len(lines) != 1 {
		t.Fatalf("got %d lines, want one saying the list is empty", len(lines))
	}
}

// Narrower than the id and state columns, subtracting them goes negative, and
// render.Fit answers "" for a non-positive width -- which would leave those
// columns alone on a row still wider than the pane. The whole row is fitted
// instead, so the list never overflows however narrow the window is.
func TestARowNeverExceedsAVeryNarrowTerminal(t *testing.T) {
	prs := []forge.PullRequest{{ID: 823, Title: "Fix the thing", State: "OPEN"}}
	for _, width := range []int{1, 5, 12, 16, 17, 20} {
		line := prLine(prs, width)
		if n := len([]rune(line)); n > width {
			t.Errorf("width %d: row is %d runes: %q", width, n, line)
		}
		if strings.TrimSpace(line) == "" {
			t.Errorf("width %d: row rendered blank", width)
		}
	}
}

// A width of zero means no WindowSizeMsg has arrived yet: the width is
// unknown, not tiny, so nothing is cut. The next size message re-fits the row.
func TestAnUnknownWidthCapsNothingRatherThanBlankingTheRow(t *testing.T) {
	prs := []forge.PullRequest{{ID: 823, Title: "Fix the thing", State: "OPEN"}}
	if !strings.Contains(prLine(prs, 0), "Fix the thing") {
		t.Fatalf("row = %q, want the whole title before any size is known", prLine(prs, 0))
	}
}

// ---------- the six screens ----------

// screenRows drives one screen the way the model does: reload it, let its
// load land in the cache, reload again. Anything less tests rowsFn rather
// than the screen, and rowsFn on a cold cache is the placeholder.
func screenRows(t *testing.T, m *model, s Screen) []listRow {
	t.Helper()
	cmd := m.push(s)
	for _, msg := range runCmd(t, cmd) {
		if l, ok := msg.(loadedMsg); ok {
			if l.err != nil {
				t.Fatalf("load for %s failed: %v", l.key, l.err)
			}
			m.cache.put(l.key, l.value)
		}
	}
	m.reload()
	return m.list.Rows
}

func testRepo() forge.RepoRef { return forge.ParseRepoRef("PROJ/repo-one") }

// The menu is built from the repositories the CONFIGURATION names, handed in
// by the caller. Discovering them here would be a second answer to a question
// internal/cli already answers with a flag > user config > built-in
// precedence, and the two would disagree the first time someone passed --repo.
func TestTheBitbucketMenuListsTheConfiguredRepositories(t *testing.T) {
	opts := Options{Repos: []forge.RepoRef{
		forge.ParseRepoRef("PROJ/repo-one"), forge.ParseRepoRef("PROJ/repo-two"),
	}}
	m := newModel(opts)
	rows := screenRows(t, &m, bitbucketMenuScreen(m.cache, opts))
	var labels []string
	for _, r := range rows {
		labels = append(labels, r.text())
	}
	joined := strings.Join(labels, "\n")
	for _, want := range []string{"Repos", "repo-one", "repo-two"} {
		if !strings.Contains(joined, want) {
			t.Errorf("the menu does not mention %q:\n%s", want, joined)
		}
	}
	// Two rows per repo: a pull-request list and a branch list, which is what
	// the menu is for -- a repo with only one of them is a repo you have to
	// go the long way round to reach.
	if n := strings.Count(joined, "repo-one"); n != 2 {
		t.Errorf("repo-one appears %d times, want 2 (pull requests and branches)", n)
	}
}

func TestTheReposScreenListsWhatTheCodeHostReturns(t *testing.T) {
	code := &fakeCode{repos: []forge.Repo{
		{Ref: forge.ParseRepoRef("PROJ/repo-one"), Name: "Repo One", Slug: "repo-one"},
	}}
	opts := Options{Code: code, Project: "PROJ"}
	m := newModel(opts)
	rows := screenRows(t, &m, reposScreen(m.cache, opts))
	if len(rows) != 1 || !strings.Contains(rows[0].text(), "repo-one") {
		t.Fatalf("rows = %+v", rows)
	}
	if code.sawProject != "PROJ" {
		t.Fatalf("listed under project %q, want the one the caller resolved", code.sawProject)
	}
}

// A slug longer than 28 must grow the column rather than lose its tail to
// render.Fit's ellipsis: the slug is the one cell a reader retypes into `antler
// pr` or a browser, and no fixture slug is ever long enough to catch a
// regression back to a fixed Width -- repoColumns' own declaration is what
// this reads.
func TestALongRepoSlugGrowsTheColumnRatherThanBeingCut(t *testing.T) {
	long := "a-repository-slug-that-runs-long"
	rows := []listRow{{Cells: []string{long, "A Repository"}}}
	cols := resolveColumns(repoColumns, cellsOf(rows))
	got := renderCells(rows[0].Cells, cols, 60)
	if !strings.HasPrefix(got, long+" ") {
		t.Fatalf("row = %q, want the slug intact and followed by its neighbour", got)
	}
	if strings.Contains(got, "…") {
		t.Fatalf("row = %q, the slug must never be cut with an ellipsis", got)
	}
}

// Drilling into a repository opens THAT repository's pull requests, not the
// one the session was started on. A screen that read opts.Repo here would
// show the wrong repo's list under the right repo's title, which is the kind
// of wrong that reads as the server being confused.
func TestEnteringARepoOpensThatRepositorysPullRequests(t *testing.T) {
	opts := Options{Code: &fakeCode{}, Project: "PROJ", Repo: forge.ParseRepoRef("PROJ/other")}
	m := newModel(opts)
	s := reposScreen(m.cache, opts)
	cmd := s.onEnter(forge.Repo{Ref: forge.ParseRepoRef("PROJ/repo-one"), Slug: "repo-one"})
	pushed := pushedBy(t, cmd)
	if pushed.Name != "prs" {
		t.Fatalf("entered %q, want the pull-request list", pushed.Name)
	}
	if !strings.Contains(pushed.Title, "repo-one") {
		t.Fatalf("title = %q, want the repository entered", pushed.Title)
	}
}

// pushedBy runs a command and returns the screen it asked to push.
func pushedBy(t *testing.T, cmd tea.Cmd) Screen {
	t.Helper()
	for _, msg := range runCmd(t, cmd) {
		if p, ok := msg.(pushMsg); ok {
			return p.screen
		}
	}
	t.Fatalf("no screen was pushed")
	return Screen{}
}

// replacedBy runs a command and returns the screen it asked to replace with.
func replacedBy(t *testing.T, cmd tea.Cmd) Screen {
	t.Helper()
	for _, msg := range runCmd(t, cmd) {
		if r, ok := msg.(replaceMsg); ok {
			return r.screen
		}
	}
	t.Fatalf("no screen was put in place of the current one")
	return Screen{}
}

// `s` REPLACES the list rather than stacking another one on top: cycling a
// filter is another view of the same subject, and pushing would make Esc walk
// back through every state the user cycled past.
func TestCyclingThePRStateReplacesTheScreenAndCachesEachStateSeparately(t *testing.T) {
	opts := Options{Code: &fakeCode{}, Repo: testRepo()}
	m := newModel(opts)
	first := prsScreen(m.cache, opts, testRepo(), "all-open")
	next := replacedBy(t, first.onCycle())
	if next.Key.joined == first.Key.joined {
		t.Fatal("cycling kept the same cache key; each state must cache separately")
	}
	if !strings.Contains(next.Title, "open") && !strings.Contains(next.Title, "draft") {
		t.Fatalf("title = %q, want it to name the state now in force", next.Title)
	}
}

// The cycle is deduplicated: all-open, draft+open and open+draft are three
// spellings of one filter, and stepping through all three would make `s` look
// like it did nothing twice running.
func TestThePRStateCycleVisitsEachDistinctFilterOnce(t *testing.T) {
	cycle := prStateCycle()
	seen := map[string]bool{}
	for _, s := range cycle {
		if seen[s] {
			t.Fatalf("%q appears twice in the cycle %v", s, cycle)
		}
		seen[s] = true
	}
	for _, want := range []string{"all-open", "open", "draft", "merged", "declined"} {
		if !seen[want] {
			t.Errorf("the cycle never reaches %q: %v", want, cycle)
		}
	}
	if got := nextPRState(cycle[len(cycle)-1]); got != cycle[0] {
		t.Fatalf("the cycle does not wrap: after %q comes %q", cycle[len(cycle)-1], got)
	}
	// A name outside the cycle restarts it rather than sticking: `s` on a
	// screen opened under an alias must still go somewhere.
	if got := nextPRState("open+draft"); got != cycle[0] {
		t.Fatalf("an alias outside the cycle went to %q, want %q", got, cycle[0])
	}
}

func TestThePRScreenOffersOverviewDiffAndComments(t *testing.T) {
	opts := Options{Code: &fakeCode{}, Repo: testRepo()}
	m := newModel(opts)
	rows := screenRows(t, &m, prScreen(m.cache, opts, testRepo(), "823"))
	var labels []string
	for _, r := range rows {
		labels = append(labels, r.text())
	}
	want := []string{"Overview", "Diff", "Comments"}
	if len(rows) != 3 {
		t.Fatalf("rows = %v, want %v", labels, want)
	}
	for i, w := range want {
		if !strings.Contains(labels[i], w) {
			t.Errorf("row %d = %q, want %q", i, labels[i], w)
		}
	}
}

// The overview reads the model. Every field it shows is one forge normalises,
// so the same assertion holds against a GitLab source -- which is the whole
// of amendment A1 restated for a detail pane.
func TestTheOverviewRendersTheModelIncludingItsReviewers(t *testing.T) {
	pr := &forge.PullRequest{
		ID: 823, Title: "Fix the thing", State: "open",
		Author:      forge.User{DisplayName: "Pat Sample"},
		Source:      forge.Ref{Display: "feature/x"},
		Target:      forge.Ref{Display: "master"},
		Description: "why it changed",
		Reviewers: []forge.Reviewer{
			{User: forge.User{DisplayName: "Reviewer One"}, Status: "approved", Approved: true},
			{User: forge.User{DisplayName: "Reviewer Two"}, Status: "needs-work"},
		},
	}
	got := rowsText(renderPR(pr, detailNow).Rows)
	for _, want := range []string{
		"#823", "Fix the thing", "feature/x → master", "Pat Sample",
		"1/2 approved", "needs-work", "Reviewer One", "why it changed",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the overview does not mention %q:\n%s", want, got)
		}
	}
}

func TestAPullRequestWithNoDescriptionSaysSo(t *testing.T) {
	got := rowsText(renderPR(&forge.PullRequest{ID: 1}, detailNow).Rows)
	if !strings.Contains(got, "(none)") {
		t.Fatalf("an empty description must say so:\n%s", got)
	}
}

func TestTheDiffScreenListsOneRowPerFileWithItsCounts(t *testing.T) {
	code := &fakeCode{diff: &forge.Diff{Files: []forge.FileDiff{{
		Path: "src/app.go",
		Hunks: []forge.Hunk{{Header: "@@ -1,2 +1,3 @@", Lines: []forge.Line{
			{Type: "context", Text: "a", SourceLine: 1, DestLine: 1},
			{Type: "added", Text: "b", SourceLine: 2, DestLine: 2},
			{Type: "removed", Text: "c", SourceLine: 2, DestLine: 3},
		}}},
	}}}}
	opts := Options{Code: code, Repo: testRepo()}
	m := newModel(opts)
	rows := screenRows(t, &m, prDiffScreen(m.cache, opts, testRepo(), "823"))
	if len(rows) != 1 {
		t.Fatalf("rows = %+v, want one per file", rows)
	}
	if !strings.Contains(rows[0].text(), "src/app.go") ||
		!strings.Contains(rows[0].text(), "+1") || !strings.Contains(rows[0].text(), "-1") {
		t.Fatalf("row = %q, want the path and its add/delete counts", rows[0].text())
	}
}

// A hunk header is not anchorable and must get no node. Offering one would
// let `c` post a comment that Bitbucket accepts and then silently orphans,
// which is the one failure in this tool that produces no error at all.
func TestOnlyAnchorableDiffLinesGetANode(t *testing.T) {
	file := forge.FileDiff{Path: "src/app.go", Hunks: []forge.Hunk{{
		Header: "@@ -1,2 +1,3 @@",
		Lines: []forge.Line{
			{Type: "context", Text: "keep", SourceLine: 10, DestLine: 20},
			{Type: "added", Text: "new", SourceLine: 11, DestLine: 21},
			{Type: "removed", Text: "old", SourceLine: 11, DestLine: 22},
		},
	}}}
	d := renderDiffFile(file, "823", 80)
	if len(d.Nodes) != 3 {
		t.Fatalf("%d nodes, want one per numbered line and none for the hunk header", len(d.Nodes))
	}
	for _, n := range d.Nodes {
		for row := n.First; row < n.End; row++ {
			if strings.HasPrefix(strings.TrimSpace(d.Lines[row]), "@@") {
				t.Fatalf("row %d (%q) is a hunk header and is inside a node span",
					row, d.Lines[row])
			}
		}
	}
}

// A REMOVED line is numbered on the source side and everything else on the
// destination side. Getting that pairing wrong is exactly what orphans an
// inline comment, so it is asserted rather than assumed -- and the numbers
// come off the model, which both adapters already agree about.
func TestADiffLineIsNumberedOnTheSideItConsumes(t *testing.T) {
	file := forge.FileDiff{Path: "f", Hunks: []forge.Hunk{{
		Header: "@@ -10,3 +20,3 @@",
		Lines: []forge.Line{
			{Type: "context", Text: "keep", SourceLine: 10, DestLine: 20},
			{Type: "added", Text: "new", SourceLine: 11, DestLine: 21},
			{Type: "removed", Text: "old", SourceLine: 11, DestLine: 22},
		},
	}}}
	d := renderDiffFile(file, "823", 80)
	want := []struct {
		line     int
		lineType string
	}{{20, "CONTEXT"}, {21, "ADDED"}, {11, "REMOVED"}}
	for i, w := range want {
		a, ok := d.Nodes[i].Ref.(diffAnchor)
		if !ok {
			t.Fatalf("node %d carries %T, want a diff anchor", i, d.Nodes[i].Ref)
		}
		if a.Line != w.line || a.LineType != w.lineType {
			t.Errorf("node %d = line %d (%s), want line %d (%s)",
				i, a.Line, a.LineType, w.line, w.lineType)
		}
	}
}

// The node's own text is the CODE, not the drawn row: a copied snippet should
// paste as source, not as a sign column and a line number.
func TestADiffNodeCarriesTheSourceLineNotTheDrawnRow(t *testing.T) {
	file := forge.FileDiff{Path: "f", Hunks: []forge.Hunk{{
		Header: "@@ -1,1 +1,1 @@",
		Lines:  []forge.Line{{Type: "added", Text: "    return nil", DestLine: 7}},
	}}}
	d := renderDiffFile(file, "823", 80)
	if got := d.Nodes[0].Text; got != "    return nil" {
		t.Fatalf("node text = %q, want the line's own source", got)
	}
}

// anchorLineOf builds forge.Anchor.Line, which is a pointer so that a
// comment on the FILE can say it has no line at all (#87).
func anchorLineOf(n int) *int { return &n }

func TestTheCommentsScreenIsOneRowPerThread(t *testing.T) {
	code := &fakeCode{comments: []forge.Comment{
		{ID: 1, Text: "top level", Author: forge.User{DisplayName: "Ann"},
			Replies: []forge.Comment{{ID: 2, Text: "a reply"}}},
		{ID: 3, Text: "on a line", Author: forge.User{DisplayName: "Bo"},
			Anchor: &forge.Anchor{File: "src/deep/app.go", Line: anchorLineOf(42)}},
	}}
	opts := Options{Code: code, Repo: testRepo()}
	m := newModel(opts)
	rows := screenRows(t, &m, prCommentsScreen(m.cache, opts, testRepo(), "823"))
	if len(rows) != 2 {
		t.Fatalf("rows = %+v, want one per root comment", rows)
	}
	if !strings.Contains(rows[0].text(), "PR") || !strings.Contains(rows[0].text(), "(1)") {
		t.Fatalf("row 0 = %q, want it anchored to the PR and counting its replies", rows[0].text())
	}
	// The basename, not the whole path: the list pane is a third of the
	// screen and a full path eats the row. The thread's own header carries
	// the full path, one keypress away.
	if !strings.Contains(rows[1].text(), "app.go:42") || strings.Contains(rows[1].text(), "src/deep") {
		t.Fatalf("row 1 = %q, want the basename and line", rows[1].text())
	}
}

// A comment body is free text. A newline inside a row label would corrupt the
// list pane's one-row-per-entry layout, so only the first line is shown.
func TestAMultiLineCommentIsOneRow(t *testing.T) {
	rows := threadRows([]forge.Comment{{ID: 1, Text: "first line\nsecond line"}})
	if len(rows) != 1 || strings.Contains(rows[0].text(), "\n") {
		t.Fatalf("row = %q", rows[0].text())
	}
	if strings.Contains(rows[0].text(), "second line") {
		t.Fatalf("row = %q, want the first line only", rows[0].text())
	}
}

// Every comment in a thread is separately addressable, so `c` replies to the
// one the cursor is on rather than always to the root.
func TestAThreadGivesEveryCommentItsOwnNode(t *testing.T) {
	thread := forge.Comment{
		ID: 1, Text: "root", Author: forge.User{DisplayName: "Ann"},
		Replies: []forge.Comment{
			{ID: 2, Text: "reply", Author: forge.User{DisplayName: "Bo"},
				Replies: []forge.Comment{{ID: 3, Text: "nested", Author: forge.User{DisplayName: "Cy"}}}},
		},
	}
	d := renderThread(thread, 60, detailNow)
	if len(d.Nodes) != 3 {
		t.Fatalf("%d nodes, want one per comment in the whole subtree", len(d.Nodes))
	}
	var ids []int64
	for _, n := range d.Nodes {
		ref, ok := n.Ref.(commentRef)
		if !ok {
			t.Fatalf("node carries %T, want a comment reference", n.Ref)
		}
		ids = append(ids, ref.ID)
	}
	if ids[0] != 1 || ids[1] != 2 || ids[2] != 3 {
		t.Fatalf("node ids = %v, want the subtree in depth-first order", ids)
	}
	if !d.Prewrapped {
		t.Fatal("a thread's lines are wrapped by its renderer; re-wrapping would move every span")
	}
}

// A reply is indented by its depth, and the indent survives because the
// renderer wraps at the width left AFTER it. Wrapping the padded text instead
// sends a long reply back to column zero and collapses the nesting.
func TestAReplyIsIndentedBelowItsParent(t *testing.T) {
	thread := forge.Comment{ID: 1, Text: "root", Author: forge.User{DisplayName: "Ann"},
		Replies: []forge.Comment{{ID: 2, Text: "reply", Author: forge.User{DisplayName: "Bo"}}}}
	d := renderThread(thread, 60, detailNow)
	reply := d.Lines[d.Nodes[1].First]
	if !strings.HasPrefix(reply, "  ") {
		t.Fatalf("the reply's first line %q is not indented", reply)
	}
}

// The branch list renders on the branch fetch alone. The pull-request
// annotation fills in when that second fetch lands, and a failed one costs
// the badge and nothing else -- a branch list broken by an unrelated failure
// would be the regression.
func TestBranchRowsAnnotateWithThePullRequestOpenedFromThem(t *testing.T) {
	branches := []forge.Branch{
		{Ref: forge.Ref{Display: "feature/x"}},
		{Ref: forge.Ref{Display: "feature/y"}},
	}
	prs := []forge.PullRequest{{ID: 823, State: "open", Source: forge.Ref{Display: "feature/x"}}}
	rows := branchRows(branches, prs, "")
	if len(rows) != 2 {
		t.Fatalf("rows = %+v", rows)
	}
	if !strings.Contains(rows[0].text(), "#823") {
		t.Fatalf("row 0 = %q, want the pull request open from it", rows[0].text())
	}
	if strings.Contains(rows[1].text(), "#") {
		t.Fatalf("row 1 = %q, want no annotation for a branch with no pull request", rows[1].text())
	}
	bare := branchRows(branches, nil, "")
	for i, r := range bare {
		if !strings.Contains(r.text(), branches[i].Display) {
			t.Fatalf("with no pull requests known, row %d = %q", i, r.text())
		}
	}
}

// Every screen's rows come from its own cache entry. Two screens sharing one
// would show each other's content, and `r` would refresh the wrong thing.
func TestEachBitbucketScreenIsKeyedSeparately(t *testing.T) {
	opts := Options{Code: &fakeCode{}, Repo: testRepo(), Project: "PROJ"}
	c := newCache(nil)
	screens := []Screen{
		reposScreen(c, opts),
		prsScreen(c, opts, testRepo(), "open"),
		prsScreen(c, opts, testRepo(), "merged"),
		prDiffScreen(c, opts, testRepo(), "823"),
		prCommentsScreen(c, opts, testRepo(), "823"),
		branchesScreen(c, opts, testRepo()),
	}
	seen := map[string]string{}
	for _, s := range screens {
		if other, clash := seen[s.Key.joined]; clash {
			t.Fatalf("%s and %s share the cache key %s", other, s.Name, s.Key)
		}
		seen[s.Key.joined] = s.Name
	}
}

// The branch list and the pull-request list share ONE key for the pull
// requests, so visiting either warms the other. Two keys over the same
// payload would fetch it twice and let the two views disagree about it.
func TestTheBranchScreenJoinsAgainstThePullRequestListsOwnCacheEntry(t *testing.T) {
	opts := Options{Code: &fakeCode{}, Repo: testRepo()}
	c := newCache(nil)
	prs := prsScreen(c, opts, testRepo(), "all-open")
	c.put(prs.Key, []forge.PullRequest{{ID: 9, Source: forge.Ref{Display: "feature/x"}}})
	branches := branchesScreen(c, opts, testRepo())
	c.put(branches.Key, []forge.Branch{{Ref: forge.Ref{Display: "feature/x"}}})
	rows := branches.rowsFn()
	if len(rows) != 1 || !strings.Contains(rows[0].text(), "#9") {
		t.Fatalf("rows = %+v, want the annotation from the PR list's own entry", rows)
	}
}

// A thread wraps two cells short of the pane, as setText does: View draws the
// pane behind a one-cell gutter (#236), so a line the full width of the pane
// lost its last cell there. An unbroken word is the case that fills a line
// exactly, since wrapText splits it at the room it has.
func TestAThreadLineFitsBesideTheGutter(t *testing.T) {
	const width = 40
	thread := forge.Comment{ID: 1, Author: forge.User{DisplayName: "Ann"},
		Text:    "see https://example.invalid/" + strings.Repeat("x", 60),
		Replies: []forge.Comment{{ID: 2, Author: forge.User{DisplayName: "Bo"}, Text: strings.Repeat("y", 80)}}}
	for _, line := range renderThread(thread, width, detailNow).Lines {
		if w := render.Width(line); w > width-2 {
			t.Errorf("line is %d cells, more than the %d a %d-cell pane draws beside its gutter and margin: %q", w, width-2, width, line)
		}
	}
}
