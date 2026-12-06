package cli

import (
	"context"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/render"
	pkgclient "github.com/bppdddqqqq/antler/pkg/client"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/tracker/jirav2"
)

// The board commands are reads, every one. A card is never moved, ranked or
// assigned from here, and nothing in this file holds a method that could: the
// interface it works through (tracker.BoardReader) has no writer.
//
// Every request shape behind them was measured on a live Data Center server;
// see pkg/tracker/jirav2/board.go and docs/architecture/rails.md.

const (
	// boardMineJQL is "which of my issues are open", asked of one board for
	// its newest. statusCategory rather than a status name: a workflow's own
	// Done statuses differ, the category does not.
	boardMineJQL = "assignee = currentUser() AND statusCategory != Done ORDER BY updated DESC"
	// jiraBoardsChecked caps how many boards --mine asks about, one request
	// each. A project with more boards than this is ranked on its first ones
	// and says so.
	jiraBoardsChecked = 10
	// boardListLimit is how many boards `board list` asks for.
	boardListLimit = 50
	// boardIssueLimit is how many cards `board show` reads, one request.
	boardIssueLimit = 200
	// boardDoneWindowJQL is ANDed into every card read of `board show`: the
	// board's finished cards are shown only while they are fresh, as Jira's
	// own kanban "hide completed issues older than 2 weeks" does. A decision,
	// not a measurement -- but measured as needed: a kanban board on Jira's
	// default sub-query counted tens of thousands of cards, the first page of
	// them all finished. `total` then counts what the board shows. The --mine
	// activity read does not take it; it excludes Done already.
	boardDoneWindowJQL = "statusCategory != Done OR updated >= -14d"
	// boardPointsField is the custom field story points are read from, by
	// name (rail 7); jira.fields.story_points overrides it.
	boardPointsField = "Story Points"
)

func boardGroupRegistration() registration {
	return groupRegistration("board", "read Jira boards: their columns, sprint and cards")
}

func boardListRegistration() registration {
	const help = "list a project's boards; --mine ranks those holding an open issue of yours, newest activity first"
	return registration{
		spec: Spec{
			Name: "list",
			Flags: []Flag{
				{Long: "--project", Kind: String, Help: "project key (default: the configured Jira project)"},
				{Long: "--mine", Kind: Bool, Help: "only boards holding an open issue assigned to you, most recently active first (checks the first 10 boards)"},
				{Long: "--limit", Kind: Int, DefInt: boardListLimit, Help: "at most N boards"},
			},
		},
		help:  help,
		group: "board",
		build: func(env *Env, spec Spec) *cobra.Command { return newSubcommand(env, spec, help, runBoardList) },
	}
}

func boardShowRegistration() registration {
	const help = "show a board: its columns with the cards in each, for the active sprint (scrum) or the whole board (kanban)"
	return registration{
		spec: Spec{
			Name: "show",
			Args: []Arg{{Name: "board", Help: "the board's numeric id, from `antler board list`"}},
			Flags: []Flag{
				{Long: "--mine", Kind: Bool, Help: "only cards assigned to you"},
				{Long: "--quick-filter", Kind: String, Help: "narrow by one of the board's quick filters, by name or id (Jira Data Center serves none, so there it is refused)"},
				{Long: "--limit", Kind: Int, DefInt: boardIssueLimit, Help: "at most N cards to read"},
			},
		},
		help:  help,
		group: "board",
		build: func(env *Env, spec Spec) *cobra.Command { return newSubcommand(env, spec, help, runBoardShow) },
	}
}

// boardReaderOf asks an issues adapter for the board interface AND the
// feature, in that order: the interface can exist on an adapter whose
// deployment nobody has measured, so the type alone is not an answer.
func boardReaderOf(issues tracker.Issues, src config.Source) (tracker.BoardReader, error) {
	br, ok := issues.(tracker.BoardReader)
	if !ok {
		return nil, fmt.Errorf("%s (%s) has no boards antler can read", src.Name, src.Kind)
	}
	if !issues.Capabilities().Can(tracker.FeatureBoards) {
		return nil, fmt.Errorf("%s: boards are read on Jira Data Center only; this source's deployment has not been measured", src.Name)
	}
	return br, nil
}

// boardQuickFiltersServed reports whether the adapter can have quick filters
// at all. jirav2 cannot: every deployment it declares boards on is Data
// Center, whose agile API serves none (measured 2026-11-12; its QuickFilters
// refuses with tracker.ErrNoQuickFilters before any request). Decided from
// the adapter, not by asking, so `board show --quick-filter` is refused before
// any request and antler tui is handed no quick-filter seam.
func boardQuickFiltersServed(issues tracker.Issues) bool {
	_, dc := issues.(*jirav2.Adapter)
	return !dc
}

// boardLocated keeps the boards located in project. A board can sit on a
// filter spanning projects, so a listing asked for one project's boards may
// name another's. A server that locates none of its boards (an older one) is
// not trusted to have meant "none are here": every board then counts.
func boardLocated(project string, bs []tracker.Board) []tracker.Board {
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

// boardActivity is what one board holds of the caller's: how many open issues
// are assigned to them, and when the newest was touched.
type boardActivity struct {
	Open   int       `json:"open"`
	Latest time.Time `json:"latest"`
}

type rankedBoard struct {
	tracker.Board
	boardActivity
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

// boardActivityOf asks the first jiraBoardsChecked boards, one request each,
// for the newest of the caller's open issues. It stops at the first error or
// when ctx is done, handing back what it has with the reason: a caller under a
// deadline can still use the boards it reached.
func boardActivityOf(ctx context.Context, br tracker.BoardReader, boards []tracker.Board) (map[int64]boardActivity, error) {
	if len(boards) > jiraBoardsChecked {
		boards = boards[:jiraBoardsChecked]
	}
	act := make(map[int64]boardActivity, len(boards))
	for _, b := range boards {
		if err := ctx.Err(); err != nil {
			return act, err
		}
		// Measured (2026-11-12, Data Center): the board's issue read honours the
		// JQL's ORDER BY updated DESC (its one card was the newest of the same
		// search's), and its total counts the JQL's matches on that board, so
		// one card is enough. `updated` is among the fields every board read
		// asks for already.
		cards, total, err := br.BoardIssues(ctx, tracker.BoardIssueQuery{Board: b.ID, JQL: boardMineJQL}, 1)
		if err != nil {
			return act, err
		}
		a := boardActivity{Open: total}
		if len(cards) > 0 {
			a.Latest = parseBoardTime(cards[0].Issue.Updated)
		}
		act[b.ID] = a
	}
	return act, nil
}

// rankBoards keeps the boards with something open, newest activity first, and
// breaks a tie by the lower id so the order never depends on the server's.
func rankBoards(boards []tracker.Board, act map[int64]boardActivity) []rankedBoard {
	var out []rankedBoard
	for _, b := range boards {
		if a, ok := act[b.ID]; ok && a.Open > 0 {
			out = append(out, rankedBoard{b, a})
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

// boardRead is what one `board show` asks for.
type boardRead struct {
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
	// PointsID resolves the story-points field's id ("" for none); nil means
	// boardPointsID, which builds the Jira client afresh -- right for one
	// command, wrong for antler tui, which reads boards on every load and
	// hands in a resolver holding one client per organisation.
	PointsID func(context.Context) string
}

// wantsFilters reports whether the read needs the board's quick filters: to
// hand them back, or to apply one.
func (r boardRead) wantsFilters() bool {
	return r.QuickFilters || r.QuickFilter != 0 || r.QuickFilterName != ""
}

// boardDoc is `board show --json`.
type boardDoc struct {
	Board        tracker.Board         `json:"board"`
	Sprint       *tracker.Sprint       `json:"sprint"`                // null on kanban and with no active sprint
	SprintsMore  int                   `json:"sprintsMore,omitempty"` // other active sprints
	NoSprint     bool                  `json:"noActiveSprint,omitempty"`
	Filter       *tracker.QuickFilter  `json:"quickFilter,omitempty"`
	Columns      []boardColumnDoc      `json:"columns"`
	Unplaced     []boardIssueDoc       `json:"unplaced"`
	Total        int                   `json:"total"` // the server's count
	QuickFilters []tracker.QuickFilter `json:"quickFilters,omitempty"`
}

type boardColumnDoc struct {
	Name      string          `json:"name"`
	StatusIDs []string        `json:"statusIds"`
	Issues    []boardIssueDoc `json:"issues"`
}

type boardIssueDoc struct {
	Key      string        `json:"key"`
	Summary  string        `json:"summary"`
	Status   string        `json:"status"`
	Type     string        `json:"type"`
	Assignee *tracker.User `json:"assignee"`
	Points   string        `json:"points,omitempty"`
	Updated  string        `json:"updated"`
}

// boardPointsID is the story-points field's id, "" on any error or absence:
// a board without points is still a board, so this never fails a read.
func (e *Env) boardPointsID(ctx context.Context) string {
	if e == nil || e.Cfg == nil {
		return ""
	}
	_, f, err := e.jiraClient()
	if err != nil {
		return ""
	}
	id, err := f.ID(ctx, boardPointsField)
	if err != nil {
		return ""
	}
	return id
}

func quickFilterNames(fs []tracker.QuickFilter) string {
	names := make([]string, len(fs))
	for i, f := range fs {
		names[i] = render.Line(f.Name)
	}
	if len(names) == 0 {
		return "(none)"
	}
	return strings.Join(names, ", ")
}

// readBoard assembles a board the way Jira draws it: its columns, then the
// cards of the active sprint (scrum) or of the board's own sub-query
// (kanban), each placed in the column holding its status id.
func (e *Env) readBoard(ctx context.Context, br tracker.BoardReader, id int64, r boardRead) (boardDoc, error) {
	cfg, err := br.BoardConfig(ctx, id)
	if err != nil {
		return boardDoc{}, err
	}
	doc := boardDoc{
		Board:    tracker.Board{ID: id, Name: cfg.Name, Type: cfg.Type},
		Columns:  make([]boardColumnDoc, len(cfg.Columns)),
		Unplaced: []boardIssueDoc{},
	}
	for i, c := range cfg.Columns {
		doc.Columns[i] = boardColumnDoc{Name: c.Name, StatusIDs: append([]string{}, c.StatusIDs...), Issues: []boardIssueDoc{}}
	}
	scrum := cfg.Type == "scrum"
	var sprintID int64
	if scrum {
		sprints, err := br.ActiveSprints(ctx, id)
		if err != nil {
			return boardDoc{}, err
		}
		if len(sprints) == 0 {
			// The backlog is not a board's to show: reading the whole board here
			// would put every unfinished issue in the project on its columns.
			doc.NoSprint = true
			if r.wantsFilters() {
				if err := e.readBoardFilters(ctx, br, id, r, &doc); err != nil {
					return boardDoc{}, err
				}
			}
			return doc, nil
		}
		now := r.Now
		if now.IsZero() {
			now = time.Now()
		}
		pick := sprints[pickSprint(sprints, now)]
		doc.Sprint, sprintID, doc.SprintsMore = &pick, pick.ID, len(sprints)-1
	}
	if r.wantsFilters() {
		if err := e.readBoardFilters(ctx, br, id, r, &doc); err != nil {
			return boardDoc{}, err
		}
	}
	var parts []string
	if !scrum {
		parts = append(parts, cfg.SubQuery)
	}
	parts = append(parts, boardDoneWindowJQL)
	if doc.Filter != nil {
		parts = append(parts, doc.Filter.JQL)
	}
	if r.Mine {
		parts = append(parts, "assignee = currentUser()")
	}
	q := tracker.BoardIssueQuery{Board: id, Sprint: sprintID, JQL: pkgclient.JQLAnd(parts...)}
	var pointsID string
	if r.PointsID != nil {
		pointsID = r.PointsID(ctx)
	} else {
		pointsID = e.boardPointsID(ctx)
	}
	if pointsID != "" {
		q.Fields = []string{pointsID}
	}
	limit := r.Limit
	if limit <= 0 {
		limit = boardIssueLimit
	}
	cards, total, err := br.BoardIssues(ctx, q, limit)
	if err != nil {
		return boardDoc{}, err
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
		d := boardIssueDoc{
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

// pickSprint is the index of the sprint a board shows among its active ones:
// the one whose start..end holds now, else the one ending first, ties to the
// lower id; a sprint with no end date sorts after every dated one, and with
// no dates at all the server's first stands. Measured (2026-11-12, Data
// Center): a sprint weeks past its end can stay active beside the current
// one, so "ending first" alone showed the stale sprint.
func pickSprint(sprints []tracker.Sprint, now time.Time) int {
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
func (e *Env) readBoardFilters(ctx context.Context, br tracker.BoardReader, id int64, r boardRead, doc *boardDoc) error {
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
		return fmt.Errorf("board %d has no quick filter with id %d; it has: %s", id, r.QuickFilter, quickFilterNames(filters))
	case r.QuickFilterName != "":
		for i := range filters {
			if strings.EqualFold(filters[i].Name, r.QuickFilterName) {
				doc.Filter = &filters[i]
				return nil
			}
		}
		return fmt.Errorf("board %d has no quick filter named %q; it has: %s", id, r.QuickFilterName, quickFilterNames(filters))
	}
	return nil
}

func runBoardList(env *Env, spec Spec, flags flagLookup, args []string) error {
	ctx := context.Background()
	mine := flags.Bool("mine")
	if mine {
		// The ranking is assembled from one request per board; there is no
		// single server document to hand back.
		if err := refuseRawForLookup(env, "board list --mine"); err != nil {
			return err
		}
	}
	project := env.jiraProject(flags.String("project"))
	if project == "" {
		return env.noProjectErr("listing boards")
	}
	issues, src, err := env.issues(config.RoleIssues)
	if err != nil {
		return err
	}
	br, err := boardReaderOf(issues, src)
	if err != nil {
		return err
	}
	limit := flags.Int("limit")
	if limit <= 0 {
		limit = boardListLimit
	}
	boards, total, err := br.Boards(ctx, project, limit)
	if err != nil {
		return err
	}
	out := env.Stdout
	asJSON, _ := env.jsonMode()
	if !mine {
		if done, err := emitModelOrRaw(env, issues, boards); done || err != nil {
			return err
		}
		for _, b := range boards {
			fmt.Fprintf(out, "%d  %s  %s%s\n", b.ID, render.Line(b.Type), boardProjectCell(b), render.Line(b.Name))
		}
		if total > len(boards) {
			fmt.Fprintln(out, matchLine(total, len(boards)))
		}
		return nil
	}
	located := boardLocated(project, boards)
	act, err := boardActivityOf(ctx, br, located)
	if err != nil {
		return err
	}
	ranked := rankBoards(located, act)
	if ranked == nil {
		ranked = []rankedBoard{}
	}
	if asJSON {
		_, err := render.Emit(out, ranked, true)
		return err
	}
	for _, b := range ranked {
		age := ""
		if !b.Latest.IsZero() {
			age = "  updated " + render.Ago(b.Latest.UnixMilli())
		}
		fmt.Fprintf(out, "%d  %s  %s%s  %d open%s\n", b.ID, render.Line(b.Type), boardProjectCell(b.Board), render.Line(b.Name), b.Open, age)
	}
	if len(ranked) == 0 {
		fmt.Fprintln(out, "no board holds an open issue assigned to you")
	}
	if len(located) > jiraBoardsChecked {
		fmt.Fprintf(out, "checked the first %d of %d boards\n", jiraBoardsChecked, len(located))
	} else if total > len(boards) {
		fmt.Fprintln(out, matchLine(total, len(boards)))
	}
	return nil
}

// boardProjectCell is a listing row's project column with its separator, or
// nothing. Measured (2026-11-12, Data Center): the board list carries no
// location, so on Data Center the column is always empty and is left out.
func boardProjectCell(b tracker.Board) string {
	if b.ProjectKey == "" {
		return ""
	}
	return render.Line(b.ProjectKey) + "  "
}

func runBoardShow(env *Env, spec Spec, flags flagLookup, args []string) error {
	if err := refuseRawForLookup(env, "board show"); err != nil {
		return err
	}
	id, err := strconv.ParseInt(strings.TrimSpace(args[0]), 10, 64)
	if err != nil || id <= 0 {
		return fmt.Errorf("a board id is a number, as `antler board list` prints it: %q is not one", args[0])
	}
	issues, src, err := env.issues(config.RoleIssues)
	if err != nil {
		return err
	}
	br, err := boardReaderOf(issues, src)
	if err != nil {
		return err
	}
	r := boardRead{Mine: flags.Bool("mine"), Limit: flags.Int("limit")}
	if qf := strings.TrimSpace(flags.String("quick-filter")); qf != "" {
		// Refused before any request, by the same check that hands antler
		// tui no quick-filter seam: readBoardFilters would refuse too, but
		// only after reading the board's configuration and its sprint.
		if !boardQuickFiltersServed(issues) {
			return fmt.Errorf("--quick-filter: %w", tracker.ErrNoQuickFilters)
		}
		if n, err := strconv.ParseInt(qf, 10, 64); err == nil {
			r.QuickFilter = n
		} else {
			r.QuickFilterName = qf
		}
	}
	doc, err := env.readBoard(context.Background(), br, id, r)
	if err != nil {
		return err
	}
	asJSON, _ := env.jsonMode()
	if done, err := render.Emit(env.Stdout, doc, asJSON); done || err != nil {
		return err
	}
	writeBoardText(env.Stdout, doc)
	return nil
}

// writeBoardText prints a board: a header, then each column with its cards.
// Every word the server chose goes through render.Line.
func writeBoardText(w io.Writer, d boardDoc) {
	head := " " + render.Line(d.Board.Name) + " · " + render.Line(d.Board.Type)
	switch {
	case d.Sprint != nil:
		head += " · " + render.Line(d.Sprint.Name)
		if !d.Sprint.End.IsZero() {
			head += " ends " + d.Sprint.End.Format("01-02")
		}
		if d.SprintsMore > 0 {
			head += fmt.Sprintf(" (+%d more active)", d.SprintsMore)
		}
	case d.NoSprint:
		head += " · no active sprint -- the backlog is not shown"
	}
	if d.Filter != nil {
		head += " · " + render.Line(d.Filter.Name)
	}
	fmt.Fprintln(w, head)
	shown := len(d.Unplaced)
	keyW, ptsW := 0, 0
	each := func(f func(boardIssueDoc)) {
		for _, c := range d.Columns {
			for _, i := range c.Issues {
				f(i)
			}
		}
	}
	each(func(i boardIssueDoc) {
		keyW = max(keyW, len(render.Line(i.Key)))
		ptsW = max(ptsW, len(render.Line(i.Points)))
	})
	for _, c := range d.Columns {
		fmt.Fprintf(w, "\n%s (%d)\n", render.Line(c.Name), len(c.Issues))
		shown += len(c.Issues)
		for _, i := range c.Issues {
			who := "unassigned"
			if i.Assignee != nil {
				who = render.Line(i.Assignee.DisplayName)
			}
			pts := ""
			if ptsW > 0 {
				pts = fmt.Sprintf("%-*s  ", ptsW, render.Line(i.Points))
			}
			fmt.Fprintf(w, "  %-*s  %s%s  %s\n", keyW, render.Line(i.Key), pts, who, render.Line(i.Summary))
		}
	}
	if n := len(d.Unplaced); n > 0 {
		fmt.Fprintf(w, "\n+%d not on a column\n", n)
	}
	fmt.Fprintf(w, "\n%s\n", matchLine(d.Total, shown))
}

// pointsText shows a story-points value as a person writes it. Jira sends a
// number as 5.0; "5.0 points" on every card is noise, and 0.5 must stay 0.5.
func pointsText(s string) string {
	if f, err := strconv.ParseFloat(strings.TrimSpace(s), 64); err == nil {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	return s
}
