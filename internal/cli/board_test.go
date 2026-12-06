package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	pkgclient "github.com/bppdddqqqq/antler/pkg/client"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

const boardJiraProfile = `{
  "schema": 2, "name": "board-example",
  "sources": {"example-issues": {"kind": "jira", "host": "jira.invalid", "credentialKey": "example-jira-pat"}},
  "organisations": {"example": {"roles": {"issues": "example-issues"},
    "defaults": {"jira": {"project": "SYN", "fields": {}}}}},
  "projects": {"board-example": {"organisation": "example", "roots": ["/nowhere/board-example"]}}
}`

const boardGitLabProfile = `{
  "schema": 2, "name": "board-example",
  "sources": {"example-issues": {"kind": "gitlab", "host": "gitlab.invalid", "credentialKey": "example-gitlab-pat"}},
  "organisations": {"example": {"roles": {"issues": "example-issues"},
    "defaults": {"gitlab": {"repos": ["group/repo-one"]}}}},
  "projects": {"board-example": {"organisation": "example", "roots": ["/nowhere/board-example"]}}
}`

var boardFixtureDir = filepath.Join("..", "..", "tests", "fixtures", "replay", "boards")

// boardRunIn is statusRun's shape with an inline profile; replay is the
// directory the recordings are read from.
func boardRunIn(t *testing.T, profile, replay string, argv ...string) (string, int) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "board-example.json"), []byte(profile), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_STATE", filepath.Join(t.TempDir(), "seen.json"))
	t.Setenv("ANTLER_CACHE", t.TempDir())
	t.Setenv("ANTLER_PROFILE_PATH", dir)
	t.Setenv("ANTLER_PROJECT", "board-example")
	t.Setenv("ANTLER_HTTP_REPLAY", replay)
	var out, errOut bytes.Buffer
	code := Execute(argv, &out, &errOut)
	return out.String() + dropSeamNotice(errOut.String()), code
}

func jiraBoardRun(t *testing.T, argv ...string) (string, int) {
	t.Helper()
	return boardRunIn(t, boardJiraProfile, boardFixtureDir, argv...)
}

// stubBoards is a BoardReader that records what it was asked, so a test can
// say how many requests a read costs and what JQL it sent.
type stubBoards struct {
	boards   []tracker.Board
	cfg      tracker.BoardConfig
	sprints  []tracker.Sprint
	filters  []tracker.QuickFilter
	cards    []tracker.BoardCard
	total    int
	queries  []tracker.BoardIssueQuery
	limits   []int
	issueErr error
	updated  string // what every one-card activity read answers
}

func (s *stubBoards) Boards(context.Context, string, int) ([]tracker.Board, int, error) {
	return s.boards, len(s.boards), nil
}
func (s *stubBoards) BoardConfig(context.Context, int64) (tracker.BoardConfig, error) {
	return s.cfg, nil
}
func (s *stubBoards) ActiveSprints(context.Context, int64) ([]tracker.Sprint, error) {
	return s.sprints, nil
}
func (s *stubBoards) QuickFilters(context.Context, int64) ([]tracker.QuickFilter, error) {
	return s.filters, nil
}
func (s *stubBoards) BoardIssues(_ context.Context, q tracker.BoardIssueQuery, limit int) ([]tracker.BoardCard, int, error) {
	s.queries = append(s.queries, q)
	s.limits = append(s.limits, limit)
	if s.issueErr != nil {
		return nil, 0, s.issueErr
	}
	if limit == 1 && s.updated != "" {
		return []tracker.BoardCard{{Issue: tracker.Issue{Updated: s.updated}}}, 1, nil
	}
	return s.cards, s.total, nil
}

func card(key, status, statusID string) tracker.BoardCard {
	return tracker.BoardCard{Issue: tracker.Issue{Key: key, Summary: "summary " + key, Status: status, Type: "Task"}, StatusID: statusID}
}

func columnKeys(d boardDoc) map[string][]string {
	out := map[string][]string{}
	for _, c := range d.Columns {
		keys := []string{}
		for _, i := range c.Issues {
			keys = append(keys, i.Key)
		}
		out[c.Name] = keys
	}
	return out
}

func TestBoardListPrintsTheProjectsBoards(t *testing.T) {
	out, code := jiraBoardRun(t, "board", "list")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	for _, want := range []string{"Board One", "Board Two", "Board Three", "scrum", "kanban"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if n := strings.Count(out, "Board "); n != 3 {
		t.Errorf("want three board rows, got %d:\n%s", n, out)
	}
	// Measured: Data Center sends no location, and an absent project is not
	// printed as an empty column.
	if !strings.Contains(out, "1  scrum  Board One\n") {
		t.Errorf("want the row without an empty project column:\n%s", out)
	}
}

// Measured (2026-11-12, Data Center): no board carries a location, so every
// listed board is asked; and every board answered with the same newest issue
// (the boards share the project's filter), so the tie goes to the lower id.
// The ranking's order is pinned without the server by
// TestRankBoardsDropsBoardsWithNothingOpenAndBreaksTiesByID.
func TestBoardListMineAsksEveryUnlocatedBoardAndBreaksTiesByID(t *testing.T) {
	out, code := jiraBoardRun(t, "board", "list", "--mine", "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	var rows []struct {
		ID     int64  `json:"id"`
		Name   string `json:"name"`
		Open   int    `json:"open"`
		Latest string `json:"latest"`
	}
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if len(rows) != 3 || rows[0].Name != "Board One" || rows[1].Name != "Board Two" || rows[2].Name != "Board Three" {
		t.Fatalf("want [Board One, Board Two, Board Three], got %+v", rows)
	}
	if rows[0].Open == 0 || rows[0].Latest == "" {
		t.Errorf("--mine rows carry open and latest: %+v", rows[0])
	}
}

func TestRankBoardsDropsBoardsWithNothingOpenAndBreaksTiesByID(t *testing.T) {
	t0 := time.Date(2026, 11, 10, 9, 0, 0, 0, time.UTC)
	boards := []tracker.Board{{ID: 9}, {ID: 4}, {ID: 7}, {ID: 2}}
	act := map[int64]boardActivity{
		9: {Open: 1, Latest: t0},
		4: {Open: 3, Latest: t0},
		7: {Open: 0, Latest: t0.Add(time.Hour)}, // nothing open: dropped
		2: {Open: 1, Latest: t0.Add(-time.Hour)},
	}
	got := rankBoards(boards, act)
	var ids []int64
	for _, b := range got {
		ids = append(ids, b.ID)
	}
	if len(ids) != 3 || ids[0] != 4 || ids[1] != 9 || ids[2] != 2 {
		t.Fatalf("want [4 9 2] (tie on latest goes to the lower id), got %v", ids)
	}
}

func TestBoardLocatedKeepsEveryBoardWhenTheServerGivesNoLocation(t *testing.T) {
	none := []tracker.Board{{ID: 1}, {ID: 2}}
	if got := boardLocated("SYN", none); len(got) != 2 {
		t.Errorf("no board carries a location, so every one counts: %v", got)
	}
	some := []tracker.Board{{ID: 1, ProjectKey: "SYN"}, {ID: 2, ProjectKey: "OTHER"}, {ID: 3}}
	got := boardLocated("SYN", some)
	if len(got) != 1 || got[0].ID != 1 {
		t.Errorf("a server that locates boards keeps only the project's: %v", got)
	}
}

func TestBoardActivityAsksAtMostTenBoards(t *testing.T) {
	var boards []tracker.Board
	for i := 1; i <= 12; i++ {
		boards = append(boards, tracker.Board{ID: int64(i)})
	}
	s := &stubBoards{total: 2, updated: "2026-11-10T09:30:00.000+0100"}
	act, err := boardActivityOf(context.Background(), s, boards)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.queries) != jiraBoardsChecked || len(act) != jiraBoardsChecked {
		t.Fatalf("want %d reads, got %d (activity for %d)", jiraBoardsChecked, len(s.queries), len(act))
	}
	q := s.queries[0]
	// No extra field: `updated` is already among the fields every board read
	// asks for, and asking again sent it twice.
	if q.JQL != boardMineJQL || len(q.Fields) != 0 || s.limits[0] != 1 {
		t.Errorf("the activity read is one card of my open issues: %+v limit %d", q, s.limits[0])
	}
}

func TestBoardActivityStopsAtTheFirstErrorAndWhenTheContextIsDone(t *testing.T) {
	boards := []tracker.Board{{ID: 1}, {ID: 2}, {ID: 3}}
	s := &stubBoards{issueErr: errors.New("boom")}
	if _, err := boardActivityOf(context.Background(), s, boards); err == nil || len(s.queries) != 1 {
		t.Errorf("want the first error after one read, got %v after %d", err, len(s.queries))
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s2 := &stubBoards{updated: "2026-11-10T09:30:00.000+0100", total: 1}
	if _, err := boardActivityOf(ctx, s2, boards); err == nil || len(s2.queries) != 0 {
		t.Errorf("a done context reads nothing: %v after %d", err, len(s2.queries))
	}
}

func TestBoardShowPlacesCardsByStatus(t *testing.T) {
	out, code := jiraBoardRun(t, "board", "show", "1", "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	var d boardDoc
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if d.Sprint == nil || d.Sprint.Name != "Sprint 1" {
		t.Errorf("sprint: %+v", d.Sprint)
	}
	// Measured: every card's status id is one a column holds.
	got := columnKeys(d)
	if strings.Join(got["To Do"], " ") != "SYN-6 SYN-7 SYN-8" || strings.Join(got["Testing"], " ") != "SYN-2 SYN-3" ||
		strings.Join(got["Done"], " ") != "SYN-4 SYN-5 SYN-9" || len(got["Review"]) != 0 {
		t.Errorf("columns: %v", got)
	}
	if len(d.Unplaced) != 0 {
		t.Errorf("unplaced: %+v", d.Unplaced)
	}
	if d.Total != 8 || d.Board.Name != "Board One" || d.Board.Type != "scrum" || d.SprintsMore != 1 {
		t.Errorf("total %d board %+v more %d", d.Total, d.Board, d.SprintsMore)
	}
	if d.Columns[0].Issues[1].Points != "8" || d.Columns[0].Issues[0].Points != "" {
		t.Errorf("points (a number, or null): %+v", d.Columns[0].Issues)
	}
	if d.Columns[0].Issues[0].Assignee == nil || d.Columns[0].Issues[0].Updated == "" {
		t.Errorf("card fields: %+v", d.Columns[0].Issues[0])
	}
}

// A card whose status no column holds is counted, not dropped. The measured
// board had none, so the server's part is a stub here.
func TestACardOnNoColumnIsCountedAsUnplaced(t *testing.T) {
	s := &stubBoards{cfg: tracker.BoardConfig{Type: "kanban", Columns: []tracker.BoardColumn{{Name: "To Do", StatusIDs: []string{"1"}}}},
		cards: []tracker.BoardCard{card("SYN-1", "To Do", "1"), card("SYN-2", "Odd", "99")}, total: 2}
	d, err := (&Env{}).readBoard(context.Background(), s, 2, boardRead{Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Unplaced) != 1 || d.Unplaced[0].Key != "SYN-2" || len(d.Columns[0].Issues) != 1 {
		t.Errorf("unplaced %+v columns %+v", d.Unplaced, d.Columns)
	}
	var sb strings.Builder
	writeBoardText(&sb, d)
	if !strings.Contains(sb.String(), "+1 not on a column") {
		t.Errorf("text:\n%s", sb.String())
	}
}

func TestBoardShowTextHasAHeaderAndColumns(t *testing.T) {
	out, code := jiraBoardRun(t, "board", "show", "1")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	for _, want := range []string{"Board One", "scrum", "Sprint 1 ends 12-31", "(+1 more active)", "To Do (3)", "SYN-7", "Jo Sample", "synthetic summary 7", "8 matching; showing 8"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

func TestAScrumBoardWithNoActiveSprintSaysSoAndReadsNoIssues(t *testing.T) {
	s := &stubBoards{cfg: tracker.BoardConfig{Name: "Board One", Type: "scrum",
		Columns: []tracker.BoardColumn{{Name: "To Do", StatusIDs: []string{"1"}}}}}
	d, err := (&Env{}).readBoard(context.Background(), s, 1, boardRead{Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	if !d.NoSprint || d.Sprint != nil || d.Total != 0 || len(s.queries) != 0 {
		t.Errorf("no sprint reads no issues: %+v after %d reads", d, len(s.queries))
	}
	if len(d.Columns) != 1 || d.Columns[0].Issues == nil {
		t.Errorf("the columns still list, each empty: %+v", d.Columns)
	}
	raw, _ := json.Marshal(d)
	if !strings.Contains(string(raw), `"sprint":null`) || !strings.Contains(string(raw), `"unplaced":[]`) {
		t.Errorf("sprint is null and unplaced is an empty list: %s", raw)
	}
	var sb strings.Builder
	writeBoardText(&sb, d)
	if !strings.Contains(sb.String(), "no active sprint -- the backlog is not shown") {
		t.Errorf("header: %s", sb.String())
	}
}

func TestTheSprintEndingFirstIsShownAndTheRestCounted(t *testing.T) {
	d0 := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	s := &stubBoards{cfg: tracker.BoardConfig{Type: "scrum"}, sprints: []tracker.Sprint{
		{ID: 1, Name: "Late", End: d0.Add(48 * time.Hour)},
		{ID: 2, Name: "Early", End: d0},
		{ID: 3, Name: "Undated"},
	}}
	// Now is after every end date: none is running, so the one ending first.
	d, err := (&Env{}).readBoard(context.Background(), s, 1, boardRead{Limit: 200, Now: d0.Add(72 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if d.Sprint == nil || d.Sprint.Name != "Early" || d.SprintsMore != 2 || s.queries[0].Sprint != 2 {
		t.Errorf("sprint %+v more %d query %+v", d.Sprint, d.SprintsMore, s.queries)
	}
}

// A board shows what Jira's own kanban "hide completed issues older than 2
// weeks" would: the clause goes on every card read exactly once. Only the
// last part's ORDER BY is kept; a sub-query's is dropped.
func TestBoardCardReadsHideDoneOlderThanTwoWeeks(t *testing.T) {
	const want = "statusCategory != Done OR updated >= -14d"
	if boardDoneWindowJQL != want {
		t.Fatalf("boardDoneWindowJQL = %q, want %q", boardDoneWindowJQL, want)
	}
	s := &stubBoards{cfg: tracker.BoardConfig{Type: "kanban", SubQuery: "a = 1 ORDER BY Rank ASC"}}
	if _, err := (&Env{}).readBoard(context.Background(), s, 2, boardRead{Mine: true, Limit: 200}); err != nil {
		t.Fatal(err)
	}
	got := s.queries[0].JQL
	if strings.Count(got, want) != 1 || got != "(a = 1) AND ("+want+") AND (assignee = currentUser())" {
		t.Errorf("kanban JQL %q", got)
	}
	s2 := &stubBoards{cfg: tracker.BoardConfig{Type: "scrum"}, sprints: []tracker.Sprint{{ID: 101}}}
	if _, err := (&Env{}).readBoard(context.Background(), s2, 1, boardRead{Limit: 200}); err != nil {
		t.Fatal(err)
	}
	if got := s2.queries[0].JQL; got != want {
		t.Errorf("scrum JQL %q, want just the window", got)
	}
	if got := pkgclient.JQLAnd("x = 1", boardDoneWindowJQL, "y = 2 ORDER BY updated DESC"); !strings.HasSuffix(got, " ORDER BY updated DESC") || strings.Count(got, "ORDER BY") != 1 {
		t.Errorf("ORDER BY not last: %q", got)
	}
	// The --mine activity read already excludes Done, and is not given the window.
	s3 := &stubBoards{total: 1, updated: "2026-11-10T09:30:00.000+0100"}
	if _, err := boardActivityOf(context.Background(), s3, []tracker.Board{{ID: 1}}); err != nil {
		t.Fatal(err)
	}
	if s3.queries[0].JQL != boardMineJQL {
		t.Errorf("activity JQL %q", s3.queries[0].JQL)
	}
}

// Measured (2026-11-12, Data Center): an overdue sprint can stay active beside
// the current one. The sprint shown is the one whose range holds now; failing
// that, the one ending first; ties to the lower id.
func TestPickSprint(t *testing.T) {
	now := time.Date(2026, 11, 12, 9, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	overdue := tracker.Sprint{ID: 101, Start: now.Add(-48 * day), End: now.Add(-20 * day)}
	current := tracker.Sprint{ID: 102, Start: now.Add(-6 * day), End: now.Add(8 * day)}
	older := tracker.Sprint{ID: 103, Start: now.Add(-60 * day), End: now.Add(-30 * day)}
	for _, c := range []struct {
		name    string
		sprints []tracker.Sprint
		want    int64
	}{
		{"an overdue sprint beside a current one: the current one", []tracker.Sprint{overdue, current}, 102},
		{"two overdue: the one ending first", []tracker.Sprint{overdue, older}, 103},
		{"no dates: the first, as before", []tracker.Sprint{{ID: 7}, {ID: 5}}, 7},
		{"undated beside dated: the dated one", []tracker.Sprint{{ID: 7}, overdue}, 101},
		{"a tie on the end: the lower id", []tracker.Sprint{{ID: 9, End: overdue.End}, {ID: 4, End: overdue.End}}, 4},
		{"two holding now: the one ending first, then the lower id",
			[]tracker.Sprint{{ID: 8, Start: current.Start, End: current.End}, {ID: 6, Start: current.Start, End: current.End}}, 6},
	} {
		if got := c.sprints[pickSprint(c.sprints, now)].ID; got != c.want {
			t.Errorf("%s: got %d, want %d", c.name, got, c.want)
		}
	}
}

func TestAKanbanBoardIsReadWithItsSubQuery(t *testing.T) {
	const sub = "resolution = EMPTY OR resolution changed after -2w"
	s := &stubBoards{cfg: tracker.BoardConfig{Type: "kanban", SubQuery: sub}}
	d, err := (&Env{}).readBoard(context.Background(), s, 2, boardRead{Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	if len(s.queries) != 1 || s.queries[0].JQL != "("+sub+") AND ("+boardDoneWindowJQL+")" || s.queries[0].Sprint != 0 || s.limits[0] != 200 {
		t.Errorf("kanban read: %+v", s.queries)
	}
	if d.Sprint != nil || d.NoSprint {
		t.Errorf("a kanban board has no sprint and is not 'without' one: %+v", d)
	}
}

func TestMineAndAQuickFilterAreANDedIntoTheBoardsJQL(t *testing.T) {
	s := &stubBoards{
		cfg:     tracker.BoardConfig{Type: "scrum"},
		sprints: []tracker.Sprint{{ID: 101, Name: "Sprint 1"}},
		filters: []tracker.QuickFilter{{ID: 301, Name: "Only my issues", JQL: "assignee = currentUser()"}},
	}
	d, err := (&Env{}).readBoard(context.Background(), s, 1, boardRead{Mine: true, QuickFilterName: "only my issues", Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	if want := "(" + boardDoneWindowJQL + ") AND (assignee = currentUser()) AND (assignee = currentUser())"; s.queries[0].JQL != want {
		t.Errorf("JQL %q, want %q", s.queries[0].JQL, want)
	}
	if d.Filter == nil || d.Filter.ID != 301 {
		t.Errorf("the applied filter is in the document: %+v", d.Filter)
	}
	// By id, with the list asked for too.
	s2 := &stubBoards{cfg: s.cfg, sprints: s.sprints, filters: s.filters}
	d2, err := (&Env{}).readBoard(context.Background(), s2, 1, boardRead{QuickFilter: 301, QuickFilters: true, Limit: 200})
	if err != nil || d2.Filter == nil || len(d2.QuickFilters) != 1 || s2.queries[0].JQL != "("+boardDoneWindowJQL+") AND (assignee = currentUser())" {
		t.Errorf("by id: %v %+v %+v", err, d2, s2.queries)
	}
}

func TestAnUnknownQuickFilterIsRefusedNamingTheChoices(t *testing.T) {
	s := &stubBoards{cfg: tracker.BoardConfig{Type: "kanban"},
		filters: []tracker.QuickFilter{{ID: 1, Name: "Alpha"}, {ID: 2, Name: "Beta"}}}
	_, err := (&Env{}).readBoard(context.Background(), s, 1, boardRead{QuickFilterName: "Gamma", Limit: 200})
	if err == nil || !strings.Contains(err.Error(), "Gamma") || !strings.Contains(err.Error(), "Alpha") || !strings.Contains(err.Error(), "Beta") {
		t.Fatalf("want the unknown name and the choices, got %v", err)
	}
	if len(s.queries) != 0 {
		t.Errorf("a refused filter reads no issues")
	}
	_, err = (&Env{}).readBoard(context.Background(), s, 1, boardRead{QuickFilter: 99, Limit: 200})
	if err == nil || !strings.Contains(err.Error(), "99") {
		t.Errorf("an unknown id is refused by name too: %v", err)
	}
}

// boardRecordInto writes one recording the way tests/fixtures/replay does, so
// a test can give the server an answer the shared recordings do not have.
func boardRecordInto(t *testing.T, dir, path string, params url.Values, body string) {
	t.Helper()
	route := strings.ReplaceAll(strings.Trim(path, "/"), "/", "_")
	name := "GET_" + route + "_" + params.Encode() + ".json"
	rec := `{"status":200,"headers":{"content-type":"application/json"},"body":` + body + `}`
	if err := os.WriteFile(filepath.Join(dir, name), []byte(rec), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestStoryPointsResolveByNameAndAreAbsentWhenTheFieldIsNot(t *testing.T) {
	cards := `{"total":1,"issues":[{"id":"1","key":"SYN-1","fields":{"summary":"s","status":{"name":"To Do","id":"1"},"issuetype":{"name":"Task"},"updated":"2026-11-10T09:30:00.000+0100","customfield_10002":5.0}}]}`
	setup := func(t *testing.T, fieldList string) string {
		dir := t.TempDir()
		boardRecordInto(t, dir, "/rest/agile/1.0/board/1/configuration", nil,
			`{"name":"Board One","type":"kanban","columnConfig":{"columns":[{"name":"To Do","statuses":[{"id":"1"}]}]}}`)
		const base = "summary,status,issuetype,assignee,priority,updated"
		boardRecordInto(t, dir, "/rest/agile/1.0/board/1/issue",
			url.Values{"fields": {base + ",customfield_10002"}, "jql": {boardDoneWindowJQL}, "maxResults": {"200"}}, cards)
		boardRecordInto(t, dir, "/rest/agile/1.0/board/1/issue",
			url.Values{"fields": {base}, "jql": {boardDoneWindowJQL}, "maxResults": {"200"}}, strings.Replace(cards, `"customfield_10002":5.0`, `"customfield_x":1`, 1))
		boardRecordInto(t, dir, "/rest/api/2/field", nil, fieldList)
		return dir
	}
	out, code := boardRunIn(t, boardJiraProfile,
		setup(t, `[{"id":"customfield_10002","name":"Story Points"}]`), "board", "show", "1", "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	var d boardDoc
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatal(err)
	}
	if got := d.Columns[0].Issues[0].Points; got != "5" {
		t.Errorf("points by name: %q", got)
	}
	// The field is not on the server: no points, and no error.
	out, code = boardRunIn(t, boardJiraProfile, setup(t, `[{"id":"summary","name":"Summary"}]`), "board", "show", "1", "--json")
	if code != 0 {
		t.Fatalf("an absent field is not an error: exit %d: %s", code, out)
	}
	if strings.Contains(out, `"points"`) {
		t.Errorf("no points when the field is absent:\n%s", out)
	}
}

// jira.fields.story_points names the field by id, and wins over the name: a
// server whose points field is called something else is fixed in the config.
// The field list here has no "Story Points" at all, so only the override can
// make the points appear.
func TestTheStoryPointsOverrideNamesTheField(t *testing.T) {
	dir := t.TempDir()
	boardRecordInto(t, dir, "/rest/agile/1.0/board/1/configuration", nil,
		`{"name":"Board One","type":"kanban","columnConfig":{"columns":[{"name":"To Do","statuses":[{"id":"1"}]}]}}`)
	const base = "summary,status,issuetype,assignee,priority,updated"
	boardRecordInto(t, dir, "/rest/agile/1.0/board/1/issue",
		url.Values{"fields": {base + ",customfield_20000"}, "jql": {boardDoneWindowJQL}, "maxResults": {"200"}},
		`{"total":1,"issues":[{"id":"1","key":"SYN-1","fields":{"summary":"s","status":{"name":"To Do","id":"1"},"issuetype":{"name":"Task"},"updated":"2026-11-10T09:30:00.000+0100","customfield_20000":3.0}}]}`)
	boardRecordInto(t, dir, "/rest/api/2/field", nil, `[{"id":"customfield_10002","name":"Estimate"}]`)
	profile := strings.Replace(boardJiraProfile, `"fields": {}`, `"fields": {"story_points": "customfield_20000"}`, 1)
	out, code := boardRunIn(t, profile, dir, "board", "show", "1", "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	var d boardDoc
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if got := d.Columns[0].Issues[0].Points; got != "3" {
		t.Errorf("points through the override: %q", got)
	}
}

// Measured (2026-11-12, Data Center): the server has no quick-filter endpoint,
// so --quick-filter on a Jira board is refused by name, before ANY request:
// the replay directory here is empty, so a request -- the board's
// configuration, read first -- would fail on its missing recording instead.
func TestAQuickFilterOnAJiraBoardIsRefusedByName(t *testing.T) {
	out, code := boardRunIn(t, boardJiraProfile, t.TempDir(), "board", "show", "1", "--quick-filter", "anything")
	if code == 0 || !strings.Contains(out, "--quick-filter: this Jira's agile API serves no quick filters") {
		t.Fatalf("exit %d: %s", code, out)
	}
}

func TestBoardShowRefusesJSONRaw(t *testing.T) {
	out, code := jiraBoardRun(t, "board", "show", "1", "--json-raw")
	if code == 0 || !strings.Contains(out, "board show has no server payload for --json-raw") {
		t.Fatalf("exit %d: %s", code, out)
	}
}

func TestBoardListJSONRawIsTheServersPage(t *testing.T) {
	out, code := jiraBoardRun(t, "board", "list", "--json-raw")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	if !strings.Contains(out, `"values"`) || !strings.Contains(out, `"self"`) {
		t.Errorf("want the server's own page:\n%s", out)
	}
	out, code = jiraBoardRun(t, "board", "list", "--mine", "--json-raw")
	if code == 0 || !strings.Contains(out, "--json-raw") {
		t.Errorf("--mine is assembled, so --json-raw is refused: exit %d: %s", code, out)
	}
}

func TestAGitLabTrackerIsRefusedByName(t *testing.T) {
	out, code := boardRunIn(t, boardGitLabProfile, boardFixtureDir, "board", "list")
	if code == 0 || !strings.Contains(out, "example-issues (gitlab) has no boards antler can read") {
		t.Fatalf("exit %d: %s", code, out)
	}
}

func TestBoardsAreReadOnJiraDataCenterOnly(t *testing.T) {
	// A Jira that has not declared FeatureBoards: Cloud.
	src := config.Source{Name: "example-issues", Kind: "jira"}
	_, err := boardReaderOf(noFeatureBoards{}, src)
	if err == nil || !strings.Contains(err.Error(), "boards are read on Jira Data Center only") {
		t.Fatalf("got %v", err)
	}
}

type noFeatureBoards struct{ tracker.Issues }

func (noFeatureBoards) Capabilities() tracker.Capabilities { return tracker.Capabilities{} }
func (noFeatureBoards) Boards(context.Context, string, int) ([]tracker.Board, int, error) {
	return nil, 0, nil
}
func (noFeatureBoards) BoardConfig(context.Context, int64) (tracker.BoardConfig, error) {
	return tracker.BoardConfig{}, nil
}
func (noFeatureBoards) ActiveSprints(context.Context, int64) ([]tracker.Sprint, error) {
	return nil, nil
}
func (noFeatureBoards) QuickFilters(context.Context, int64) ([]tracker.QuickFilter, error) {
	return nil, nil
}
func (noFeatureBoards) BoardIssues(context.Context, tracker.BoardIssueQuery, int) ([]tracker.BoardCard, int, error) {
	return nil, 0, nil
}
