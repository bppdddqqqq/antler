package client

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// A board is assembled here, from the pieces tracker.BoardReader answers, so
// every client draws the same one: the sprint chosen, the finished cards left
// out, and each card's column.

const (
	// BoardMineJQL is "which of my issues are open", asked of one board for
	// its newest. statusCategory rather than a status name: a workflow's own
	// Done statuses differ, the category does not.
	BoardMineJQL = "assignee = currentUser() AND statusCategory != Done ORDER BY updated DESC"
	// BoardsRanked caps how many boards --mine asks about, one request
	// each. A project with more boards than this is ranked on its first ones
	// and says so.
	BoardsRanked = 10
	// BoardCardLimit is how many cards `board show` reads, one request.
	BoardCardLimit = 200
	// BoardDoneWindowJQL is ANDed into every card read of `board show`: the
	// board's finished cards are shown only while they are fresh, as Jira's
	// own kanban "hide completed issues older than 2 weeks" does. A decision,
	// not a measurement -- but measured as needed: a kanban board on Jira's
	// default sub-query counted tens of thousands of cards, the first page of
	// them all finished. `total` then counts what the board shows. The --mine
	// activity read does not take it; it excludes Done already.
	BoardDoneWindowJQL = "statusCategory != Done OR updated >= -14d"
	// PointsField is the custom field story points are read from, by
	// name (rail 7); jira.fields.story_points overrides it.
	PointsField = "Story Points"
)

// UnknownQuickFilterError is a read asked to narrow by a quick filter the
// board does not have.
type UnknownQuickFilterError struct {
	Board int64
	// ID or Name is what was asked for.
	ID        int64
	Name      string
	Available []tracker.QuickFilter
}

func (e *UnknownQuickFilterError) Error() string {
	if e.Name != "" {
		return fmt.Sprintf("board %d has no quick filter named %q", e.Board, e.Name)
	}
	return fmt.Sprintf("board %d has no quick filter with id %d", e.Board, e.ID)
}

// LocatedBoards keeps the boards located in project. A board can sit on a
// filter spanning projects, so a listing asked for one project's boards may
// name another's. A server that locates none of its boards (an older one) is
// not trusted to have meant "none are here": every board then counts.
func LocatedBoards(project string, bs []tracker.Board) []tracker.Board {
	any := false
	for _, b := range bs {
		if b.ProjectKey != "" {
			any = true
			break
		}
	}
	if !any {
		return bs
	}
	var out []tracker.Board
	for _, b := range bs {
		if strings.EqualFold(b.ProjectKey, project) {
			out = append(out, b)
		}
	}
	return out
}

// BoardActivity is what one board holds of the caller's: how many open issues
// are assigned to them, and when the newest was touched.
type BoardActivity struct {
	Open   int       `json:"open"`
	Latest time.Time `json:"latest"`
}

type RankedBoard struct {
	tracker.Board
	BoardActivity
}

// parseBoardTime reads a Jira timestamp: its own layout first (no colon in the
// offset), then RFC 3339. Zero when unreadable, which ranks last.
func parseBoardTime(s string) time.Time {
	for _, layout := range []string{"2006-01-02T15:04:05.000-0700", time.RFC3339Nano} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

// BoardActivityOf asks the first BoardsRanked boards, one request each,
// for the newest of the caller's open issues. It stops at the first error or
// when ctx is done, handing back what it has with the reason: a caller under a
// deadline can still use the boards it reached.
func BoardActivityOf(ctx context.Context, br tracker.BoardReader, boards []tracker.Board) (map[int64]BoardActivity, error) {
	if len(boards) > BoardsRanked {
		boards = boards[:BoardsRanked]
	}
	act := make(map[int64]BoardActivity, len(boards))
	for _, b := range boards {
		if err := ctx.Err(); err != nil {
			return act, err
		}
		// Measured (2026-11-12, Data Center): the board's issue read honours the
		// JQL's ORDER BY updated DESC (its one card was the newest of the same
		// search's), and its total counts the JQL's matches on that board, so
		// one card is enough. `updated` is among the fields every board read
		// asks for already.
		cards, total, err := br.BoardIssues(ctx, tracker.BoardIssueQuery{Board: b.ID, JQL: BoardMineJQL}, 1)
		if err != nil {
			return act, err
		}
		a := BoardActivity{Open: total}
		if len(cards) > 0 {
			a.Latest = parseBoardTime(cards[0].Issue.Updated)
		}
		act[b.ID] = a
	}
	return act, nil
}

// RankBoards keeps the boards with something open, newest activity first, and
// breaks a tie by the lower id so the order never depends on the server's.
func RankBoards(boards []tracker.Board, act map[int64]BoardActivity) []RankedBoard {
	var out []RankedBoard
	for _, b := range boards {
		if a, ok := act[b.ID]; ok && a.Open > 0 {
			out = append(out, RankedBoard{b, a})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].Latest.Equal(out[j].Latest) {
			return out[i].Latest.After(out[j].Latest)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// BoardRead is what one `board show` asks for.
type BoardRead struct {
	Mine bool
	// QuickFilter is a filter's id, QuickFilterName its name (matched without
	// regard to case); either applies it, and an unknown one is refused.
	QuickFilter     int64
	QuickFilterName string
	// QuickFilters also hands back the board's whole list, for a picker.
	QuickFilters bool
	Limit        int
	// Now picks the running sprint; zero means time.Now().
	Now time.Time
	// PointsID resolves the story-points field's id, "" for none. nil reads
	// no points. It never fails a read: a board without points is a board.
	PointsID func(context.Context) string
}

// wantsFilters reports whether the read needs the board's quick filters: to
// hand them back, or to apply one.
func (r BoardRead) wantsFilters() bool {
	return r.QuickFilters || r.QuickFilter != 0 || r.QuickFilterName != ""
}

// BoardView is a board as its server's own page shows it, and
// `antler board show --json`.
type BoardView struct {
	Board        tracker.Board         `json:"board"`
	Sprint       *tracker.Sprint       `json:"sprint"`                // null on kanban and with no active sprint
	SprintsMore  int                   `json:"sprintsMore,omitempty"` // other active sprints
	NoSprint     bool                  `json:"noActiveSprint,omitempty"`
	Filter       *tracker.QuickFilter  `json:"quickFilter,omitempty"`
	Columns      []BoardViewColumn     `json:"columns"`
	Unplaced     []BoardViewCard       `json:"unplaced"`
	Total        int                   `json:"total"` // the server's count
	QuickFilters []tracker.QuickFilter `json:"quickFilters,omitempty"`
}

type BoardViewColumn struct {
	Name      string          `json:"name"`
	StatusIDs []string        `json:"statusIds"`
	Issues    []BoardViewCard `json:"issues"`
}

type BoardViewCard struct {
	Key      string        `json:"key"`
	Summary  string        `json:"summary"`
	Status   string        `json:"status"`
	Type     string        `json:"type"`
	Assignee *tracker.User `json:"assignee"`
	Points   string        `json:"points,omitempty"`
	Updated  string        `json:"updated"`
}

// ReadBoard assembles a board the way Jira draws it: its columns, then the
// cards of the active sprint (scrum) or of the board's own sub-query
// (kanban), each placed in the column holding its status id.
func ReadBoard(ctx context.Context, br tracker.BoardReader, id int64, r BoardRead) (BoardView, error) {
	cfg, err := br.BoardConfig(ctx, id)
	if err != nil {
		return BoardView{}, err
	}
	doc := BoardView{
		Board:    tracker.Board{ID: id, Name: cfg.Name, Type: cfg.Type},
		Columns:  make([]BoardViewColumn, len(cfg.Columns)),
		Unplaced: []BoardViewCard{},
	}
	for i, c := range cfg.Columns {
		doc.Columns[i] = BoardViewColumn{Name: c.Name, StatusIDs: append([]string{}, c.StatusIDs...), Issues: []BoardViewCard{}}
	}
	scrum := cfg.Type == "scrum"
	var sprintID int64
	if scrum {
		sprints, err := br.ActiveSprints(ctx, id)
		if err != nil {
			return BoardView{}, err
		}
		if len(sprints) == 0 {
			// The backlog is not a board's to show: reading the whole board here
			// would put every unfinished issue in the project on its columns.
			doc.NoSprint = true
			if r.wantsFilters() {
				if err := readBoardFilters(ctx, br, id, r, &doc); err != nil {
					return BoardView{}, err
				}
			}
			return doc, nil
		}
		now := r.Now
		if now.IsZero() {
			now = time.Now()
		}
		pick := sprints[PickSprint(sprints, now)]
		doc.Sprint, sprintID, doc.SprintsMore = &pick, pick.ID, len(sprints)-1
	}
	if r.wantsFilters() {
		if err := readBoardFilters(ctx, br, id, r, &doc); err != nil {
			return BoardView{}, err
		}
	}
	var parts []string
	if !scrum {
		parts = append(parts, cfg.SubQuery)
	}
	parts = append(parts, BoardDoneWindowJQL)
	if doc.Filter != nil {
		parts = append(parts, doc.Filter.JQL)
	}
	if r.Mine {
		parts = append(parts, "assignee = currentUser()")
	}
	q := tracker.BoardIssueQuery{Board: id, Sprint: sprintID, JQL: JQLAnd(parts...)}
	var pointsID string
	if r.PointsID != nil {
		pointsID = r.PointsID(ctx)
	}
	if pointsID != "" {
		q.Fields = []string{pointsID}
	}
	limit := r.Limit
	if limit <= 0 {
		limit = BoardCardLimit
	}
	cards, total, err := br.BoardIssues(ctx, q, limit)
	if err != nil {
		return BoardView{}, err
	}
	doc.Total = total
	// A card is placed by its status ID, never its name: two workflows can
	// share a name for different statuses, and a column holds ids.
	colOf := map[string]int{}
	for i, c := range doc.Columns {
		for _, sid := range c.StatusIDs {
			if _, dup := colOf[sid]; !dup {
				colOf[sid] = i
			}
		}
	}
	for _, c := range cards {
		d := BoardViewCard{
			Key: c.Issue.Key, Summary: c.Issue.Summary, Status: c.Issue.Status, Type: c.Issue.Type,
			Assignee: c.Issue.Assignee, Updated: c.Issue.Updated,
		}
		if pointsID != "" {
			d.Points = pointsText(c.Issue.Extra[pointsID])
		}
		if i, ok := colOf[c.StatusID]; ok {
			doc.Columns[i].Issues = append(doc.Columns[i].Issues, d)
		} else {
			doc.Unplaced = append(doc.Unplaced, d)
		}
	}
	return doc, nil
}

// PickSprint is the index of the sprint a board shows among its active ones:
// the one whose start..end holds now, else the one ending first, ties to the
// lower id; a sprint with no end date sorts after every dated one, and with
// no dates at all the server's first stands. Measured (2026-11-12, Data
// Center): a sprint weeks past its end can stay active beside the current
// one, so "ending first" alone showed the stale sprint.
func PickSprint(sprints []tracker.Sprint, now time.Time) int {
	running := func(s tracker.Sprint) bool {
		return !s.Start.IsZero() && !s.End.IsZero() && !now.Before(s.Start) && now.Before(s.End)
	}
	better := func(a, b tracker.Sprint) bool { // a beats b
		if ra, rb := running(a), running(b); ra != rb {
			return ra
		}
		if a.End.IsZero() != b.End.IsZero() {
			return !a.End.IsZero()
		}
		if !a.End.Equal(b.End) {
			return a.End.Before(b.End)
		}
		if a.End.IsZero() {
			return false // no dates on either: the server's order stands
		}
		return a.ID < b.ID
	}
	best := 0
	for i := 1; i < len(sprints); i++ {
		if better(sprints[i], sprints[best]) {
			best = i
		}
	}
	return best
}

// readBoardFilters reads the board's quick filters and applies the one asked
// for. Unknown is refused by name, listing what exists, before any issue read.
// A tracker with no quick filters at all (Jira Data Center, measured) refuses
// with tracker.ErrNoQuickFilters, which is passed on, wrapped, before any
// issue read: a filter that cannot be applied is never silently dropped.
func readBoardFilters(ctx context.Context, br tracker.BoardReader, id int64, r BoardRead, doc *BoardView) error {
	filters, err := br.QuickFilters(ctx, id)
	if err != nil {
		return fmt.Errorf("board %d: %w", id, err)
	}
	if r.QuickFilters {
		doc.QuickFilters = filters
	}
	switch {
	case r.QuickFilter != 0:
		for i := range filters {
			if filters[i].ID == r.QuickFilter {
				doc.Filter = &filters[i]
				return nil
			}
		}
		return &UnknownQuickFilterError{Board: id, ID: r.QuickFilter, Available: filters}
	case r.QuickFilterName != "":
		for i := range filters {
			if strings.EqualFold(filters[i].Name, r.QuickFilterName) {
				doc.Filter = &filters[i]
				return nil
			}
		}
		return &UnknownQuickFilterError{Board: id, Name: r.QuickFilterName, Available: filters}
	}
	return nil
}

// pointsText shows a story-points value as a person writes it. Jira sends a
// number as 5.0; "5.0 points" on every card is noise, and 0.5 must stay 0.5.
func pointsText(s string) string {
	if f, err := strconv.ParseFloat(strings.TrimSpace(s), 64); err == nil {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	return s
}
