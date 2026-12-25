package tracker

import (
	"context"
	"errors"
	"time"
)

// Board is one agile board: a saved filter with columns, which is what a
// team's work is arranged on. ProjectKey is the board's location, "" when
// the server gave none -- a board can sit on a filter spanning projects, so
// a listing asked for one project's boards may still name another's.
type Board struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Type       string `json:"type"`                 // "scrum" | "kanban" | as the server says
	ProjectKey string `json:"projectKey,omitempty"` // location; "" when the server gave none
}

// BoardColumn is one column and the statuses it holds. A board places an
// issue by its status ID, never by the status name: two workflows can share
// a name for different statuses, and the column mapping is by id.
type BoardColumn struct {
	Name      string   `json:"name"`
	StatusIDs []string `json:"statusIds"`
}

// BoardConfig is a board's columns, in the server's order, and the
// refinement a kanban board applies on top of its filter.
type BoardConfig struct {
	// Name and Type are the board's own, as its configuration says them, so a
	// caller holding only an id can still say what it is showing. Measured
	// (2026-11-12, Data Center): the configuration carries both.
	Name     string        `json:"name,omitempty"`
	Type     string        `json:"type,omitempty"`
	Columns  []BoardColumn `json:"columns"`
	SubQuery string        `json:"subQuery,omitempty"` // kanban's own filter refinement
}

// Sprint is one sprint of a scrum board. Start and End are zero when the
// server sent no date (a future sprint has none), and omitzero keeps a zero
// date out of --json rather than printing the year 1.
type Sprint struct {
	ID    int64     `json:"id"`
	Name  string    `json:"name"`
	State string    `json:"state"`
	Start time.Time `json:"start,omitzero"`
	End   time.Time `json:"end,omitzero"`
}

// ErrNoQuickFilters is what QuickFilters answers on a tracker whose agile API
// serves no quick filters, so a caller can leave the picker out rather than
// show a failure. Measured (2026-11-12, Data Center): the public agile API's
// board/<id>/quickfilter answers 404 there, and Atlassian's Data Center
// document does not list it.
var ErrNoQuickFilters = errors.New("this Jira's agile API serves no quick filters (Data Center has no quickfilter endpoint)")

// QuickFilter is a board's own saved JQL refinement.
type QuickFilter struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	JQL  string `json:"jql"`
}

// BoardCard is one issue on a board with the status ID that places it in a
// column. StatusID is not on Issue because nothing else that reads an issue
// needs the id rather than the name.
type BoardCard struct {
	Issue    Issue
	StatusID string
}

// BoardIssueQuery is what a board's issues are asked for with.
type BoardIssueQuery struct {
	Board  int64
	Sprint int64    // 0: the board's issues
	JQL    string   // "" for none
	Fields []string // extra field ids, read back through Issue.Extra
}

// BoardReader reads a tracker's agile boards.
//
// Optional, and asked for by type assertion, because boards are not
// universal: Jira Software has them, a Jira without the Software
// application does not, and GitLab's and GitHub's boards are label views
// with a different model. A tracker that has them also declares
// FeatureBoards, because the method can exist on an adapter whose
// deployment has not been measured -- a caller asks for both.
type BoardReader interface {
	// Boards lists a project's boards, at most limit, with the server's own
	// total. A project is required: an unscoped list is every board on the
	// server.
	Boards(ctx context.Context, project string, limit int) ([]Board, int, error)
	BoardConfig(ctx context.Context, board int64) (BoardConfig, error)
	ActiveSprints(ctx context.Context, board int64) ([]Sprint, error)
	QuickFilters(ctx context.Context, board int64) ([]QuickFilter, error)
	// BoardIssues reads a board's (or one sprint's) issues, at most limit,
	// with the server's own total.
	BoardIssues(ctx context.Context, q BoardIssueQuery, limit int) ([]BoardCard, int, error)
}

// BoardPlanner plans a board: its backlog, its coming sprints, and the order
// the team works in.
//
// Optional, and asked for by type assertion. No Feature declares it: the
// writes are built from Jira's documentation and have not been measured on a
// live server, and what they change is an order the whole team sees.
type BoardPlanner interface {
	// OpenSprints are the board's active and future sprints, in the server's
	// order.
	OpenSprints(ctx context.Context, board int64) ([]Sprint, error)
	// Backlog is what is on the board and in no open sprint, in rank order, at
	// most limit, with the server's own total.
	Backlog(ctx context.Context, q BoardIssueQuery, limit int) ([]BoardCard, int, error)
}

// BoardPlanWriter is BoardPlanner's writing half.
type BoardPlanWriter interface {
	BoardPlanner
	// Rank puts keys, in their order, directly before one issue or directly
	// after one. Exactly one of the two is given.
	Rank(ctx context.Context, keys []string, before, after string) error
	MoveToSprint(ctx context.Context, sprint int64, keys []string) error
	MoveToBacklog(ctx context.Context, keys []string) error
}
