package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/internal/tui"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// boardStubIssues is a tuiStubIssues that also reads boards: a set of boards,
// each one's activity (its open issues of mine and the newest's time), and
// the board a JiraBoard seam reads. Every BoardReader request is counted, so
// a test can say what the slot cost; block makes Boards wait for its context.
type boardStubIssues struct {
	tuiStubIssues
	mu        sync.Mutex
	calls     int
	boards    []tracker.Board
	boardsErr error
	act       map[int64]boardActivity
	actErr    map[int64]error
	block     bool
	blockAct  map[int64]bool // these boards' activity reads wait for the context
	cfg       tracker.BoardConfig
	cards     []tracker.BoardCard
	filters   []tracker.QuickFilter
	fields    [][]string // each card read's extra fields
}

func boardCaps(extra ...string) tracker.Capabilities {
	return tracker.Capabilities{
		Features: append([]string{tracker.FeatureRawQuery, tracker.FeatureAssigneeByLogin}, extra...),
		Language: tracker.LanguageJQL}
}

func newBoardStub(boards []tracker.Board, act map[int64]boardActivity) *boardStubIssues {
	return &boardStubIssues{tuiStubIssues: tuiStubIssues{caps: boardCaps(tracker.FeatureBoards)}, boards: boards, act: act}
}

func (s *boardStubIssues) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

func (s *boardStubIssues) asked() {
	s.mu.Lock()
	s.calls++
	s.mu.Unlock()
}

func (s *boardStubIssues) Boards(ctx context.Context, _ string, _ int) ([]tracker.Board, int, error) {
	s.asked()
	if s.block {
		<-ctx.Done()
		return nil, 0, ctx.Err()
	}
	if s.boardsErr != nil {
		return nil, 0, s.boardsErr
	}
	return s.boards, len(s.boards), nil
}

func (s *boardStubIssues) BoardConfig(context.Context, int64) (tracker.BoardConfig, error) {
	s.asked()
	return s.cfg, nil
}

func (s *boardStubIssues) ActiveSprints(context.Context, int64) ([]tracker.Sprint, error) {
	s.asked()
	return nil, nil
}

func (s *boardStubIssues) QuickFilters(context.Context, int64) ([]tracker.QuickFilter, error) {
	s.asked()
	return s.filters, nil
}

func (s *boardStubIssues) BoardIssues(ctx context.Context, q tracker.BoardIssueQuery, limit int) ([]tracker.BoardCard, int, error) {
	s.asked()
	if q.JQL == boardMineJQL && limit == 1 {
		if s.blockAct[q.Board] {
			<-ctx.Done()
			return nil, 0, ctx.Err()
		}
		if err := s.actErr[q.Board]; err != nil {
			return nil, 0, err
		}
		a := s.act[q.Board]
		if a.Open == 0 {
			return nil, 0, nil
		}
		return []tracker.BoardCard{{Issue: tracker.Issue{Updated: a.Latest.Format("2006-01-02T15:04:05.000-0700")}}}, a.Open, nil
	}
	s.mu.Lock()
	s.fields = append(s.fields, q.Fields)
	s.mu.Unlock()
	return s.cards, len(s.cards), nil
}

var boardT0 = time.Date(2026, 11, 10, 9, 0, 0, 0, time.UTC)

// fiveBoards: five boards located in PROJ and one elsewhere; B3 holds nothing
// of mine, so four qualify, ranked B2, B4, B1, B5 by their newest activity.
func fiveBoards() *boardStubIssues {
	return newBoardStub(
		[]tracker.Board{
			{ID: 1, Name: "B1", Type: "scrum", ProjectKey: "PROJ"},
			{ID: 2, Name: "B2", Type: "kanban", ProjectKey: "PROJ"},
			{ID: 3, Name: "B3", Type: "scrum", ProjectKey: "PROJ"},
			{ID: 4, Name: "B4", Type: "scrum", ProjectKey: "PROJ"},
			{ID: 5, Name: "B5", Type: "scrum", ProjectKey: "PROJ"},
			{ID: 6, Name: "Elsewhere", Type: "scrum", ProjectKey: "OTHER"},
		},
		map[int64]boardActivity{
			1: {Open: 1, Latest: boardT0.Add(-time.Hour)},
			2: {Open: 2, Latest: boardT0.Add(time.Hour)},
			3: {Open: 0},
			4: {Open: 5, Latest: boardT0},
			5: {Open: 1, Latest: boardT0.Add(-2 * time.Hour)},
			6: {Open: 9, Latest: boardT0.Add(5 * time.Hour)},
		})
}

// boardsDerive is deriveBoard with the acting organisation's issues read
// through stub.
func boardsDerive(t *testing.T, tuiJSON string, stub *boardStubIssues) *boardRun {
	t.Helper()
	b := deriveBoard(t, twoRepos, tuiJSON)
	b.stubs["local"].issues = stub
	return b
}

func boardNoteContaining(notes []string, sub string) bool {
	return slices.ContainsFunc(notes, func(n string) bool { return strings.Contains(n, sub) })
}

func TestTheSlotIsUpToThreeOfYourBoardsMostRecentlyActiveFirst(t *testing.T) {
	stub := fiveBoards()
	b := boardsDerive(t, "", stub)
	runBoard(t, b)
	want := []string{"Overview", "B2", "B4", "B1", "repo-one", "repo-two", "CI"}
	if got := titlesOf(b.opts); !slices.Equal(got, want) {
		t.Fatalf("sections %v, want %v", got, want)
	}
	for i, id := range []int64{2, 4, 1} {
		s := b.opts.Sections[1+i]
		if s.JiraBoard != id || s.From != "" || s.Role != tui.JiraBoardSection(tui.JiraBoardRef{}, "").Role {
			t.Errorf("tab %d is %+v, want board %d", 1+i, s, id)
		}
	}
	// The project's boards, then one activity read per located board: the
	// board elsewhere is never asked about.
	if n := stub.count(); n != 1+5 {
		t.Errorf("%d board requests, want 6", n)
	}
	if len(b.opts.BoardNotes) != 0 {
		t.Errorf("board notes %q", b.opts.BoardNotes)
	}
	if b.opts.JiraBoard == nil || b.opts.JiraBoards == nil || b.opts.JiraQuickFilters == nil || b.opts.PRCI == nil {
		t.Errorf("seams: board %v boards %v quick filters %v prci %v", b.opts.JiraBoard != nil, b.opts.JiraBoards != nil,
			b.opts.JiraQuickFilters != nil, b.opts.PRCI != nil)
	}
	if e := b.env.Stderr.(*bytes.Buffer).String(); e != "" {
		t.Errorf("stderr %q", e)
	}
}

// Ruling: an activity read failing for one board costs that board and the
// ones after it, not the ones already ranked.
func TestAFailingActivityReadKeepsTheBoardsAlreadyRanked(t *testing.T) {
	stub := fiveBoards()
	stub.actErr = map[int64]error{4: errors.New("502 from the server")}
	b := boardsDerive(t, "", stub)
	runBoard(t, b)
	want := []string{"Overview", "B2", "B1", "repo-one", "repo-two", "CI"}
	if got := titlesOf(b.opts); !slices.Equal(got, want) {
		t.Fatalf("sections %v, want %v", got, want)
	}
	if !boardNoteContaining(b.opts.BoardNotes, "502 from the server") {
		t.Errorf("board notes %q do not say a board could not be read", b.opts.BoardNotes)
	}
}

func TestNoQualifyingBoardKeepsThePlainTabAndSaysWhereTheBoardsAre(t *testing.T) {
	stub := fiveBoards()
	stub.act = map[int64]boardActivity{}
	b := boardsDerive(t, "", stub)
	runBoard(t, b)
	want := []string{"Overview", "PROJ", "repo-one", "repo-two", "CI"}
	if got := titlesOf(b.opts); !slices.Equal(got, want) {
		t.Fatalf("sections %v, want %v", got, want)
	}
	note := "note: no board in PROJ holds an open issue assigned to you; the 1 menu's Boards lists them."
	if !slices.Contains(b.opts.BoardNotes, note) {
		t.Fatalf("board notes %q, want %q", b.opts.BoardNotes, note)
	}
}

func TestARefusedAgileAPIKeepsThePlainTabWithItsReason(t *testing.T) {
	stub := fiveBoards()
	stub.boardsErr = errors.New("403 Forbidden\nfrom the agile API")
	b := boardsDerive(t, "", stub)
	runBoard(t, b)
	if got := titlesOf(b.opts); !slices.Equal(got, []string{"Overview", "PROJ", "repo-one", "repo-two", "CI"}) {
		t.Fatalf("sections %v", got)
	}
	note := "note: antler could not read PROJ's boards: 403 Forbidden from the agile API; showing its issue list instead."
	if !slices.Contains(b.opts.BoardNotes, note) {
		t.Fatalf("board notes %q, want %q", b.opts.BoardNotes, note)
	}
}

// Review focus 1: a server that never answers costs the deadline and no
// more, and the program still starts with the plain tab.
func TestASlowBoardServerCostsTheDeadlineAndKeepsThePlainTab(t *testing.T) {
	saved := jiraBoardSlotDeadline
	jiraBoardSlotDeadline = 50 * time.Millisecond
	t.Cleanup(func() { jiraBoardSlotDeadline = saved })
	stub := fiveBoards()
	stub.block = true
	b := boardsDerive(t, "", stub)
	start := time.Now()
	runBoard(t, b)
	if took := time.Since(start); took > time.Second {
		t.Fatalf("the run took %v", took)
	}
	if got := titlesOf(b.opts); !slices.Equal(got, []string{"Overview", "PROJ", "repo-one", "repo-two", "CI"}) {
		t.Fatalf("sections %v", got)
	}
	if !boardNoteContaining(b.opts.BoardNotes, "antler could not read PROJ's boards: no answer within 50ms; showing its issue list instead.") {
		t.Fatalf("board notes %q", b.opts.BoardNotes)
	}
	if e := b.env.Stderr.(*bytes.Buffer).String(); e != "" {
		t.Errorf("stderr %q", e)
	}
}

// A deadline that passes mid-ranking falls back WHOLE, unlike a board whose
// read fails: the boards it never reached might have outranked the ones it
// did, so the ones already ranked are not kept as the tabs.
func TestADeadlineMidRankingKeepsThePlainTabNotThePartialRanking(t *testing.T) {
	saved := jiraBoardSlotDeadline
	jiraBoardSlotDeadline = 50 * time.Millisecond
	t.Cleanup(func() { jiraBoardSlotDeadline = saved })
	stub := fiveBoards()
	stub.blockAct = map[int64]bool{4: true} // B1 and B2 rank; B4 never answers
	b := boardsDerive(t, "", stub)
	runBoard(t, b)
	if got := titlesOf(b.opts); !slices.Equal(got, []string{"Overview", "PROJ", "repo-one", "repo-two", "CI"}) {
		t.Fatalf("sections %v, want the plain issue tab", got)
	}
	if !boardNoteContaining(b.opts.BoardNotes, "antler could not read PROJ's boards: no answer within 50ms; showing its issue list instead.") {
		t.Fatalf("board notes %q", b.opts.BoardNotes)
	}
}

func TestATrackerWithoutBoardsDerivesThePlainTabAndNoSeams(t *testing.T) {
	stub := fiveBoards()
	stub.caps = boardCaps() // implements the reads, declares no FeatureBoards
	b := boardsDerive(t, "", stub)
	runBoard(t, b)
	if got := titlesOf(b.opts); !slices.Equal(got, []string{"Overview", "PROJ", "repo-one", "repo-two", "CI"}) {
		t.Fatalf("sections %v", got)
	}
	if b.opts.JiraBoard != nil || b.opts.JiraBoards != nil || b.opts.JiraQuickFilters != nil {
		t.Fatal("a tracker without boards was handed a board seam")
	}
	if n := stub.count(); n != 0 {
		t.Fatalf("%d board requests", n)
	}
	if len(b.opts.BoardNotes) != 0 {
		t.Fatalf("board notes %q", b.opts.BoardNotes)
	}
}

func TestARefusedDeclaredBoardSpendsNoBoardRequest(t *testing.T) {
	bugs := `{"title":"Bugs","role":"issues","issues":{"jql":"type = Bug"}}`
	stub := fiveBoards()
	stub.caps = tracker.Capabilities{Features: []string{tracker.FeatureBoards}} // no query language
	b := boardsDerive(t, `{"sections":[`+bugs+`]}`, stub)
	err := b.run()
	if err == nil || !strings.Contains(err.Error(), `tui section "Bugs" states "issues.jql"`) || b.ran {
		t.Fatalf("got %v (ran %v)", err, b.ran)
	}
	if n := stub.count(); n != 0 {
		t.Fatalf("%d board requests before the refusal", n)
	}
}

func TestHidingABoardByItsName(t *testing.T) {
	b := boardsDerive(t, `{"sections":[],"hide":["B2"]}`, fiveBoards())
	runBoard(t, b)
	want := []string{"Overview", "B4", "B1", "repo-one", "repo-two", "CI"}
	if got := titlesOf(b.opts); !slices.Equal(got, want) {
		t.Fatalf("sections %v, want %v", got, want)
	}
	if len(b.opts.BoardNotes) != 0 {
		t.Fatalf("board notes %q", b.opts.BoardNotes)
	}
}

// public's tracker is a stub with boards behind a github source, so its board
// slot needs a project the issues role reads: on GitHub that is a repository,
// owner/repo -- a bare github.project is the owner the code role lists, which
// no issue listing reads (jiraProject).
func TestAnotherOrganisationsBoardsAreLabelledAndScoped(t *testing.T) {
	doc := `{"schema":"3.7","name":"mainline","organisations":{"primary":"inhouse","also":["public"]},` +
		`"settings":{"gitlab":{"repos":["inhouse/app"]},"github":{"repos":["public/antler"],"project":"public/antler"}},` +
		`"tui":{"sections":[]}}`
	b := boardWiring(t, doc, "")
	stub := newBoardStub([]tracker.Board{{ID: 9, Name: "B9", Type: "kanban"}}, map[int64]boardActivity{9: {Open: 1, Latest: boardT0}})
	b.stubs["public"].issues = stub
	runBoard(t, b)
	var got []string
	for _, s := range b.opts.Sections {
		got = append(got, sectionLabel(s))
	}
	if !slices.Contains(got, "B9 @public") {
		t.Fatalf("sections %v, want a \"B9 @public\" tab", got)
	}
	for _, s := range b.opts.Sections {
		if s.Title == "B9" && (s.From != "public" || s.JiraBoard != 9) {
			t.Fatalf("the board tab is %+v", s)
		}
	}
	pub := b.opts.Orgs["public"]
	if pub.JiraBoard == nil || pub.JiraBoards == nil {
		t.Fatal("public's board seams are missing")
	}
	if b.opts.JiraBoard != nil {
		t.Fatal("the acting organisation, whose tracker has no boards, was handed a board seam")
	}
	refs, err := pub.JiraBoards(context.Background())
	if err != nil || len(refs) != 1 || refs[0] != (tui.JiraBoardRef{ID: 9, Name: "B9", Type: "kanban"}) {
		t.Fatalf("public's boards: %+v %v", refs, err)
	}
}

// prStubCode answers PRs per repository and counts the calls.
type prStubCode struct {
	tuiStubCode
	mu    sync.Mutex
	calls []string
	prs   map[string][]forge.PullRequest
	err   map[string]error
}

func (c *prStubCode) PRs(_ context.Context, repo forge.RepoRef, f forge.PRFilter) ([]forge.PullRequest, error) {
	c.mu.Lock()
	c.calls = append(c.calls, repo.String()+"|"+f.State)
	c.mu.Unlock()
	if err := c.err[repo.String()]; err != nil {
		return nil, err
	}
	return c.prs[repo.String()], nil
}

func boardSeamStub() *boardStubIssues {
	stub := newBoardStub(nil, nil)
	stub.cfg = tracker.BoardConfig{Name: "Board One", Type: "kanban", Columns: []tracker.BoardColumn{
		{Name: "To Do", StatusIDs: []string{"1"}}, {Name: "Done", StatusIDs: []string{"3"}}}}
	stub.cards = []tracker.BoardCard{
		{Issue: tracker.Issue{Key: "SYN-1", Summary: "one", Status: "Open"}, StatusID: "1"},
		{Issue: tracker.Issue{Key: "SYN-2", Summary: "two", Status: "Done"}, StatusID: "3"},
		{Issue: tracker.Issue{Key: "SYN-3", Summary: "three", Status: "Odd"}, StatusID: "99"},
	}
	return stub
}

func TestTheBoardSeamReadsEachRepoOnceAndLinksCards(t *testing.T) {
	b := deriveBoard(t, twoRepos, "")
	one, two := forge.ParseRepoRef("PROJ/repo-one"), forge.ParseRepoRef("PROJ/repo-two")
	code := &prStubCode{prs: map[string][]forge.PullRequest{
		"PROJ/repo-one": {
			{ID: 15, State: "merged", Title: "later", Source: forge.Ref{Display: "feature/SYN-1-later"}},
			{ID: 12, State: "open", Title: "SYN-1 the work", Reviewers: []forge.Reviewer{{Status: "approved"}, {Status: "unapproved"}}},
		},
		"PROJ/repo-two": {{ID: 4, State: "declined", Title: "SYN-2 abandoned"}},
	}}
	seam := b.env.tuiJiraBoard(boardSeamStub(), code, []forge.RepoRef{one, two})
	if seam == nil {
		t.Fatal("no board seam")
	}
	v, err := seam(context.Background(), 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(code.calls, []string{"PROJ/repo-one|all", "PROJ/repo-two|all"}) {
		t.Fatalf("PR lists read %v, want each repo once in state all", code.calls)
	}
	if v.Board != (tui.JiraBoardRef{ID: 1, Name: "Board One", Type: "kanban"}) || len(v.Columns) != 2 || v.Unplaced != 1 || v.Total != 3 || v.PRsErr != "" {
		t.Fatalf("view %+v", v)
	}
	c1 := v.Columns[0].Cards[0]
	if c1.Issue.Key != "SYN-1" || c1.PR == nil || c1.PR.PR.ID != 12 || c1.PR.Repo != one || c1.PRMore != 1 || c1.PR.Approvals != "1/2 ✓" {
		t.Fatalf("SYN-1's card %+v (PR %+v)", c1, c1.PR)
	}
	c2 := v.Columns[1].Cards[0]
	if c2.PR == nil || c2.PR.PR.ID != 4 || c2.PR.Repo != two || c2.PRMore != 0 || c2.PR.Approvals != "" {
		t.Fatalf("SYN-2's card %+v (PR %+v)", c2, c2.PR)
	}
	if _, err := seam(context.Background(), 1, 0); err != nil || len(code.calls) != 4 {
		t.Fatalf("a second load read %v (%v), want each repo once more", code.calls, err)
	}
}

func TestLinkedPRPrefersTheHighestOpenElseTheNewest(t *testing.T) {
	r := forge.ParseRepoRef("PROJ/repo-one")
	l := func(id int64, state, title string) listedPR {
		return listedPR{Repo: r, PR: forge.PullRequest{ID: id, State: state, Title: title}}
	}
	listed := []listedPR{l(3, "open", "SYN-1 a"), l(9, "open", "SYN-1 b"), l(20, "merged", "SYN-1 c"), l(5, "declined", "SYN-2"), l(7, "merged", "SYN-2 d")}
	// Across repositories ids are two counters, so the later Updated wins:
	// repo-two's #40 is older than repo-one's #9.
	other := forge.ParseRepoRef("PROJ/repo-two")
	listed[1].PR.Updated = boardT0
	listed = append(listed, listedPR{Repo: other, PR: forge.PullRequest{ID: 40, State: "open", Title: "SYN-1 e", Updated: boardT0.Add(-time.Hour)}})
	if pr, more := linkedPR("SYN-1", listed); pr == nil || pr.PR.ID != 9 || pr.Repo != r || more != 3 {
		t.Fatalf("SYN-1 across repositories: %+v +%d", pr, more)
	}
	listed[len(listed)-1].PR.Updated = boardT0.Add(time.Hour)
	if pr, _ := linkedPR("SYN-1", listed); pr == nil || pr.PR.ID != 40 || pr.Repo != other {
		t.Fatalf("SYN-1, repo-two's newer: %+v", pr)
	}
	listed = listed[:len(listed)-1]
	if pr, more := linkedPR("SYN-1", listed); pr == nil || pr.PR.ID != 9 || more != 2 {
		t.Fatalf("SYN-1: %+v +%d", pr, more)
	}
	if pr, more := linkedPR("SYN-2", listed); pr == nil || pr.PR.ID != 7 || more != 1 {
		t.Fatalf("SYN-2: %+v +%d", pr, more)
	}
	if pr, more := linkedPR("SYN-3", listed); pr != nil || more != 0 {
		t.Fatalf("SYN-3: %+v +%d", pr, more)
	}
}

func TestAFailingPRListCostsTheLinksNotTheBoard(t *testing.T) {
	b := deriveBoard(t, twoRepos, "")
	one, two := forge.ParseRepoRef("PROJ/repo-one"), forge.ParseRepoRef("PROJ/repo-two")
	code := &prStubCode{
		prs: map[string][]forge.PullRequest{"PROJ/repo-one": {{ID: 12, State: "open", Title: "SYN-1"}}},
		err: map[string]error{"PROJ/repo-two": errors.New("503 Service Unavailable")},
	}
	v, err := b.env.tuiJiraBoard(boardSeamStub(), code, []forge.RepoRef{one, two})(context.Background(), 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(v.PRsErr, "503 Service Unavailable") {
		t.Fatalf("PRsErr %q", v.PRsErr)
	}
	if len(v.Columns) != 2 || len(v.Columns[0].Cards) != 1 {
		t.Fatalf("the board did not land: %+v", v)
	}
	for _, col := range v.Columns {
		for _, c := range col.Cards {
			if c.PR != nil {
				t.Fatalf("a half-read PR list linked %s to #%d", c.Issue.Key, c.PR.PR.ID)
			}
		}
	}
}

func TestTheQuickFilterSeamHandsBackTheBoardsFilters(t *testing.T) {
	b := deriveBoard(t, twoRepos, "")
	stub := newBoardStub(nil, nil)
	stub.filters = []tracker.QuickFilter{{ID: 7, Name: "Mine", JQL: "assignee = currentUser()"}}
	got, err := b.env.tuiJiraQuickFilters(stub)(context.Background(), 1)
	if err != nil || !slices.Equal(got, []tui.JiraQuickFilter{{ID: 7, Name: "Mine"}}) {
		t.Fatalf("quick filters %+v %v", got, err)
	}
}

func TestPRCIJudgesTheHeadBuild(t *testing.T) {
	r := prBuildRig(t, "OPEN", ciWireBuild(7, "FAILURE", prBuildHead, 1760000500000))
	src, note := r.env.openTUICI()
	if src == nil {
		t.Fatalf("openTUICI: %q", note)
	}
	if r.env.tuiPRCI(nil) != nil {
		t.Fatal("a PRCI seam without a CI source")
	}
	seam := r.env.tuiPRCI(src)
	repo := forge.ParseRepoRef("PROJ/repo-one")
	pr := forge.PullRequest{ID: 854, State: "open", Source: forge.Ref{Commit: prBuildHead}}
	if w, err := seam(context.Background(), repo, pr); err != nil || w != "failed" {
		t.Fatalf("CI word %q %v, want failed", w, err)
	}
	if w, err := seam(context.Background(), forge.ParseRepoRef("PROJ/unmapped"), pr); err != nil || w != "" {
		t.Fatalf("an unmapped repo's word %q %v", w, err)
	}
	r.stopJenkins()
	if w, err := seam(context.Background(), repo, pr); err != nil || !strings.HasPrefix(w, "unavailable: ") {
		t.Fatalf("a CI that cannot be reached: %q %v", w, err)
	}
}

// The slot against the measured replay: Data Center locates no board, so
// every listed board is asked, and they tie on activity, so the lower id
// wins. Data Center serves no quick filters, so there is no picker seam.
func TestTheFixtureProjectDerivesItsBoards(t *testing.T) {
	const profile = `{
  "schema": "3.0", "name": "walk",
  "sources": {
    "walk-jira": {"kind": "jira", "host": "jira.invalid", "credentialKey": "walk-jira-pat"},
    "walk-bitbucket": {"kind": "bitbucket", "host": "bitbucket.invalid", "credentialKey": "walk-bitbucket-pat"}},
  "organisations": {"walk": {"roles": {"issues": "walk-jira", "code": "walk-bitbucket"},
    "defaults": {"jira": {"project": "SYN"}, "bitbucket": {"project": "OTHER", "repos": ["repo-one", "repo-two"]}}}},
  "projects": {"walk-project": {"organisation": "walk", "roots": ["/nowhere/walk"]}}
}`
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "walk.json"), []byte(profile), 0o600); err != nil {
		t.Fatal(err)
	}
	replay, err := filepath.Abs(boardFixtureDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_STATE", filepath.Join(t.TempDir(), "seen.json"))
	t.Setenv("ANTLER_CACHE", t.TempDir())
	t.Setenv("ANTLER_PROFILE_PATH", dir)
	t.Setenv("ANTLER_PROJECT", "walk-project")
	t.Setenv("ANTLER_HTTP_REPLAY", replay)
	cfg, err := config.Assemble(config.ResolveInput{})
	if err != nil || cfg.ResolutionErr != nil {
		t.Fatalf("resolution: %v %v", err, cfg.ResolutionErr)
	}
	var stderr bytes.Buffer
	env := &Env{Cfg: cfg, Opts: &Options{MaxChars: 6000}, Stdout: &bytes.Buffer{}, Stderr: &stderr,
		Stdin: strings.NewReader(""), Store: secret.Fake{}}
	opts := captureTUI(t, env)
	want := []string{"Overview", "Board One", "Board Two", "Board Three", "repo-one", "repo-two"}
	if got := titlesOf(opts); !slices.Equal(got, want) {
		t.Fatalf("sections %v, want %v (notes %q)", got, want, opts.BoardNotes)
	}
	if len(opts.BoardNotes) != 0 || stderr.Len() != 0 {
		t.Fatalf("board notes %q, stderr %q", opts.BoardNotes, stderr.String())
	}
	if opts.JiraBoard == nil || opts.JiraBoards == nil {
		t.Fatal("the board seams are missing")
	}
	if opts.JiraQuickFilters != nil {
		t.Fatal("Data Center serves no quick filters, but the picker seam is set")
	}
}

// A board with no name still gets a tab a person can see and hide; a name
// is server text, so it reaches the title on one line (render.Line). Control
// characters are the tab row's to neutralise where it draws (Task 6).
func TestABoardTabAlwaysHasATitleOnOneLine(t *testing.T) {
	stub := newBoardStub(
		[]tracker.Board{{ID: 7, Name: "  ", Type: "scrum"}, {ID: 8, Name: "Two\nlines", Type: "scrum"}},
		map[int64]boardActivity{7: {Open: 1, Latest: boardT0}, 8: {Open: 1, Latest: boardT0.Add(-time.Hour)}})
	b := boardsDerive(t, `{"sections":[],"hide":["Board 7"]}`, stub)
	runBoard(t, b)
	got := titlesOf(b.opts)
	if len(got) < 2 || got[1] == "" || got[1] != "Two lines" {
		t.Fatalf("sections %q", got)
	}
	if slices.Contains(got, "") || slices.Contains(got, "Board 7") {
		t.Fatalf("the nameless board's tab is %q, want \"Board 7\" (hidden here by that name)", got)
	}
	if len(b.opts.BoardNotes) != 0 {
		t.Fatalf("board notes %q: tui.hide did not find \"Board 7\"", b.opts.BoardNotes)
	}
}

// countingStore answers like secret.Fake and counts every Get.
type countingStore struct {
	secret.Fake
	mu   sync.Mutex
	gets int
}

func (s *countingStore) Get(service string) (transport.Credential, error) {
	s.mu.Lock()
	s.gets++
	s.mu.Unlock()
	return s.Fake.Get(service)
}

// Every board load used to build the Jira client again for the story-points
// lookup, and building one reads the credential. The seam builds it once per
// organisation, however many loads follow. The field id comes from the
// override, so no lookup leaves the process.
func TestTheBoardSeamBuildsTheJiraClientOnceAcrossLoads(t *testing.T) {
	const profile = `{
  "schema": 2, "name": "points-example",
  "sources": {"pts-issues": {"kind": "jira", "host": "jira.invalid", "credentialKey": "pts-jira-pat"}},
  "organisations": {"pts": {"roles": {"issues": "pts-issues"},
    "defaults": {"jira": {"project": "SYN", "fields": {"story_points": "customfield_10002"}}}}},
  "projects": {"points-example": {"organisation": "pts", "roots": ["/nowhere/points-example"]}}
}`
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "points-example.json"), []byte(profile), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_CACHE", t.TempDir())
	t.Setenv("ANTLER_PROFILE_PATH", dir)
	t.Setenv("ANTLER_PROJECT", "points-example")
	t.Setenv("ANTLER_HTTP_REPLAY", "") // a replayed client reads no credential, and would count nothing
	cfg, err := config.Assemble(config.ResolveInput{})
	if err != nil || cfg.ResolutionErr != nil {
		t.Fatalf("resolution: %v %v", err, cfg.ResolutionErr)
	}
	store := &countingStore{Fake: secret.Fake{"pts-jira-pat": "NOTAREALTOKEN"}}
	env := &Env{Cfg: cfg, Opts: &Options{MaxChars: 6000}, Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{},
		Stdin: strings.NewReader(""), Store: store}
	stub := boardSeamStub()
	seam := env.tuiJiraBoard(stub, nil, nil)
	for i := 0; i < 3; i++ {
		if _, err := seam(context.Background(), 1, 0); err != nil {
			t.Fatal(err)
		}
	}
	if store.gets != 1 {
		t.Fatalf("%d credential reads in three board loads, want 1", store.gets)
	}
	for i, f := range stub.fields {
		if !slices.Equal(f, []string{"customfield_10002"}) {
			t.Fatalf("load %d asked for fields %v, want the story points", i+1, f)
		}
	}
	if len(stub.fields) != 3 {
		t.Fatalf("%d card reads", len(stub.fields))
	}
}
