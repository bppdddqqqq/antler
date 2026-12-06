package jirav2

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// The recordings these tests read were MEASURED on a live Jira Data Center
// server (2026-11-12) and anonymised: the answers are the server's shapes, the
// names, keys, ids and text are placeholders. Each says so, and what was
// trimmed, in its own "provenance" line.
const (
	boardsRecording          = "GET_rest_agile_1.0_board_maxResults=50&projectKeyOrId=SYN.json"
	board1ConfigRecording    = "GET_rest_agile_1.0_board_1_configuration_.json"
	board2ConfigRecording    = "GET_rest_agile_1.0_board_2_configuration_.json"
	board1SprintsRecording   = "GET_rest_agile_1.0_board_1_sprint_state=active.json"
	sprint101IssuesRecording = "GET_rest_agile_1.0_board_1_sprint_101_issue_b4a8a225be0c4bb0.json"
	board2IssuesRecording    = "GET_rest_agile_1.0_board_2_issue_8b463757628fc3d6.json"
)

// recordedBody is the "body" of one recording under
// tests/fixtures/replay/boards, served verbatim by requestHarness.
func recordedBody(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "tests", "fixtures", "replay", "boards", name))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Body json.RawMessage `json:"body"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return string(doc.Body)
}

// Measured (2026-11-12, Data Center): no board in the listing carries a
// location, so ProjectKey is "" for every one. Location's reading is pinned by
// TestABoardLocationIsReadWhenTheServerSendsOne.
func TestBoardsAsksForTheProjectsBoards(t *testing.T) {
	a, asked := requestHarness(t, recordedBody(t, boardsRecording))
	boards, total, err := a.Boards(context.Background(), "SYN", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(*asked) != 1 {
		t.Fatalf("asked %d times, want 1", len(*asked))
	}
	u := (*asked)[0]
	if u.Path != "/rest/agile/1.0/board" {
		t.Errorf("path = %q", u.Path)
	}
	if got := u.Query().Get("projectKeyOrId"); got != "SYN" {
		t.Errorf("projectKeyOrId = %q", got)
	}
	if got := u.Query().Get("maxResults"); got != "50" {
		t.Errorf("maxResults = %q", got)
	}
	want := []tracker.Board{
		{ID: 1, Name: "Board One", Type: "scrum"},
		{ID: 2, Name: "Board Two", Type: "kanban"},
		{ID: 3, Name: "Board Three", Type: "scrum"},
	}
	if !reflect.DeepEqual(boards, want) {
		t.Errorf("boards = %+v\nwant     %+v", boards, want)
	}
	if total != 3 {
		t.Errorf("total = %d, want 3", total)
	}
	if a.LastRaw() == nil {
		t.Error("LastRaw is empty after a board list")
	}
}

// The published shape's location, which Data Center did not send: a
// deployment that does is filtered on it (internal/cli's boardLocated).
func TestABoardLocationIsReadWhenTheServerSendsOne(t *testing.T) {
	a, _ := requestHarness(t, `{"total":1,"values":[{"id":7,"name":"B","type":"scrum","location":{"projectKey":"SYN"}}]}`)
	boards, _, err := a.Boards(context.Background(), "SYN", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(boards) != 1 || boards[0].ProjectKey != "SYN" {
		t.Errorf("boards = %+v", boards)
	}
}

func TestABoardListWithNoProjectIsRefusedBeforeAnyRequest(t *testing.T) {
	a, asked := requestHarness(t, recordedBody(t, boardsRecording))
	_, _, err := a.Boards(context.Background(), "", 50)
	if err == nil || err.Error() != "a board list needs a project" {
		t.Fatalf("err = %v", err)
	}
	if len(*asked) != 0 {
		t.Errorf("asked %d times before refusing", len(*asked))
	}
}

func TestBoardConfigReadsColumnsInOrderWithTheirStatusIDs(t *testing.T) {
	a, asked := requestHarness(t, recordedBody(t, board1ConfigRecording))
	cfg, err := a.BoardConfig(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if got := (*asked)[0].Path; got != "/rest/agile/1.0/board/1/configuration" {
		t.Errorf("path = %q", got)
	}
	var names []string
	var ids [][]string
	for _, c := range cfg.Columns {
		names = append(names, c.Name)
		ids = append(ids, c.StatusIDs)
	}
	if want := []string{"To Do", "Review", "Testing", "Ready", "Column 5", "Done"}; !reflect.DeepEqual(names, want) {
		t.Errorf("columns = %q, want %q", names, want)
	}
	// Measured: a status id is a JSON string, and a column holds several.
	if want := []string{"8", "9"}; !reflect.DeepEqual(ids[1], want) {
		t.Errorf("Review's status ids = %q, want %q", ids[1], want)
	}
	if cfg.SubQuery != "" {
		t.Errorf("board 1 SubQuery = %q, want none (scrum)", cfg.SubQuery)
	}
	if cfg.Name != "Board One" || cfg.Type != "scrum" {
		t.Errorf("the configuration names the board: %q %q", cfg.Name, cfg.Type)
	}

	a2, _ := requestHarness(t, recordedBody(t, board2ConfigRecording))
	cfg2, err := a2.BoardConfig(context.Background(), 2)
	if err != nil {
		t.Fatal(err)
	}
	if want := "fixVersion in unreleasedVersions() OR fixVersion is EMPTY"; cfg2.SubQuery != want {
		t.Errorf("board 2 SubQuery = %q, want %q", cfg2.SubQuery, want)
	}
	// Measured: a kanban board's Backlog column can hold no status at all.
	if cfg2.Type != "kanban" || len(cfg2.Columns) != 4 || len(cfg2.Columns[0].StatusIDs) != 0 {
		t.Errorf("board 2 = %+v", cfg2)
	}
}

func TestActiveSprintsReadsNameAndEnd(t *testing.T) {
	a, asked := requestHarness(t, recordedBody(t, board1SprintsRecording))
	sprints, err := a.ActiveSprints(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	u := (*asked)[0]
	if u.Path != "/rest/agile/1.0/board/1/sprint" || u.Query().Get("state") != "active" {
		t.Errorf("asked %s", u)
	}
	// Measured: two sprints active at once on one board, and the dates are
	// RFC 3339 with milliseconds and a colon in the offset. (The dates
	// themselves were edited by hand, so no test depends on the clock.)
	if len(sprints) != 2 {
		t.Fatalf("sprints = %+v", sprints)
	}
	s := sprints[1]
	if s.ID != 101 || s.Name != "Sprint 1" || s.State != "active" {
		t.Errorf("sprint = %+v", s)
	}
	if want := time.Date(2099, 12, 31, 12, 33, 0, 0, time.UTC); !s.End.Equal(want) {
		t.Errorf("End = %v, want %v", s.End, want)
	}
	if want := time.Date(2026, 9, 25, 11, 33, 0, 0, time.UTC); !s.Start.Equal(want) {
		t.Errorf("Start = %v, want %v", s.Start, want)
	}
}

// Measured (2026-11-12, Data Center): GET /rest/agile/1.0/board/<id>/quickfilter
// answers 404 on a board whose configuration and sprints answered 200; the
// vendored jira-dc-11.json lists no such path either. So the adapter refuses
// by name, before any request, rather than spending one to learn a 404.
func TestQuickFiltersAreRefusedOnDataCenterBeforeAnyRequest(t *testing.T) {
	a, asked := requestHarness(t, "{}")
	_, err := a.QuickFilters(context.Background(), 1)
	if !errors.Is(err, tracker.ErrNoQuickFilters) {
		t.Fatalf("err = %v, want tracker.ErrNoQuickFilters", err)
	}
	if len(*asked) != 0 {
		t.Errorf("asked %d times before refusing", len(*asked))
	}
}

// A caller's extra field that a search already asks for is sent once: the
// board-activity read asked for "updated" on top of searchFields, and the
// request carried it twice.
func TestBoardIssuesAsksEachFieldOnce(t *testing.T) {
	a, asked := requestHarness(t, `{"total":0,"issues":[]}`)
	q := tracker.BoardIssueQuery{Board: 1, Fields: []string{"updated", "customfield_x", "customfield_x"}}
	if _, _, err := a.BoardIssues(context.Background(), q, 1); err != nil {
		t.Fatal(err)
	}
	if got, want := (*asked)[0].Query().Get("fields"), strings.Join(searchFields, ",")+",customfield_x"; got != want {
		t.Errorf("fields = %q, want %q", got, want)
	}
}

func TestBoardIssuesAsksTheSprintsIssuesWithTheFieldsAndJQL(t *testing.T) {
	a, asked := requestHarness(t, recordedBody(t, sprint101IssuesRecording))
	q := tracker.BoardIssueQuery{Board: 1, Sprint: 101, JQL: "assignee = currentUser()", Fields: []string{"customfield_10002"}}
	cards, total, err := a.BoardIssues(context.Background(), q, 200)
	if err != nil {
		t.Fatal(err)
	}
	u := (*asked)[0]
	if u.Path != "/rest/agile/1.0/board/1/sprint/101/issue" {
		t.Errorf("path = %q", u.Path)
	}
	if got := u.Query().Get("jql"); got != "assignee = currentUser()" {
		t.Errorf("jql = %q", got)
	}
	if got := u.Query().Get("fields"); got != strings.Join(searchFields, ",")+",customfield_10002" {
		t.Errorf("fields = %q", got)
	}
	if got := u.Query().Get("maxResults"); got != "200" {
		t.Errorf("maxResults = %q", got)
	}
	if total != 8 || len(cards) != 8 {
		t.Fatalf("total %d, %d cards; want 8 and 8", total, len(cards))
	}
	var statuses, keys []string
	for _, c := range cards {
		statuses = append(statuses, c.StatusID)
		keys = append(keys, c.Issue.Key)
	}
	// Measured: fields.status.id is a JSON string, the same ids the
	// configuration's columns hold.
	if want := []string{"11", "1", "22", "22", "3", "7", "7", "22"}; !reflect.DeepEqual(statuses, want) {
		t.Errorf("status ids = %q, want %q", statuses, want)
	}
	if keys[0] != "SYN-2" || keys[7] != "SYN-9" {
		t.Errorf("keys = %q", keys)
	}
	// Measured: story points are a JSON number, null when unset, and the key
	// can be missing from an issue altogether; both of the latter read as "".
	for i, want := range map[int]string{5: "8.0", 6: "3.0", 0: "", 3: ""} {
		if got := cards[i].Issue.Extra["customfield_10002"]; got != want {
			t.Errorf("%s points = %q, want %q", keys[i], got, want)
		}
	}
	if cards[0].Issue.Assignee == nil || cards[0].Issue.Assignee.DisplayName != "Robin Sample" || cards[0].Issue.Updated == "" {
		t.Errorf("SYN-2 = %+v", cards[0].Issue)
	}
}

func TestBoardIssuesOmitsAnEmptyJQL(t *testing.T) {
	a, asked := requestHarness(t, recordedBody(t, board2IssuesRecording))
	cards, total, err := a.BoardIssues(context.Background(), tracker.BoardIssueQuery{Board: 2}, 200)
	if err != nil {
		t.Fatal(err)
	}
	u := (*asked)[0]
	if u.Path != "/rest/agile/1.0/board/2/issue" {
		t.Errorf("path = %q", u.Path)
	}
	if _, present := u.Query()["jql"]; present {
		t.Errorf("jql sent although empty: %s", u.RawQuery)
	}
	if got := u.Query().Get("fields"); got != strings.Join(searchFields, ",") {
		t.Errorf("fields = %q", got)
	}
	if total != 8 || len(cards) != 8 {
		t.Errorf("total %d, %d cards; want 8 and 8", total, len(cards))
	}
	if cards[0].Issue.Extra != nil {
		t.Errorf("Extra = %v with no extra fields asked for", cards[0].Issue.Extra)
	}
}

func TestBoardIssuesRefusesAJQLWithoutRawQuery(t *testing.T) {
	a, asked := requestHarness(t, recordedBody(t, board2IssuesRecording))
	a.features = nil
	_, _, err := a.BoardIssues(context.Background(), tracker.BoardIssueQuery{Board: 2, JQL: "x = y"}, 200)
	if err == nil || err.Error() != "this tracker cannot run a raw query" {
		t.Fatalf("err = %v", err)
	}
	if len(*asked) != 0 {
		t.Errorf("asked %d times before refusing", len(*asked))
	}
}

func TestCloudDoesNotDeclareBoards(t *testing.T) {
	a, _ := requestHarness(t, "{}")
	if New(a.c, DeploymentCloud).Capabilities().Can(tracker.FeatureBoards) {
		t.Error("Cloud declares boards; only Data Center's agile API has been measured")
	}
	if !New(a.c, "").Capabilities().Can(tracker.FeatureBoards) {
		t.Error("Data Center does not declare boards")
	}
}

// A board is an optional capability: the adapter answers it by implementing
// the interface, which a caller asks for by type assertion.
func TestTheJiraAdapterIsABoardReader(t *testing.T) {
	a, _ := requestHarness(t, "{}")
	var issues tracker.Issues = a
	if _, ok := issues.(tracker.BoardReader); !ok {
		t.Error("the Jira adapter is not a tracker.BoardReader")
	}
}

func TestASprintWithNoDatesMarshalsNone(t *testing.T) {
	b, err := json.Marshal(tracker.Sprint{ID: 1, Name: "s", State: "future"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "start") || strings.Contains(string(b), "end") {
		t.Errorf("zero dates marshalled: %s", b)
	}
	b, _ = json.Marshal(tracker.Sprint{End: time.Date(2026, 11, 20, 11, 0, 0, 0, time.UTC)})
	if !strings.Contains(string(b), `"end":"2026-11-20T11:00:00Z"`) {
		t.Errorf("end not RFC 3339: %s", b)
	}
}
