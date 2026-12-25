package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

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
	// boardListLimit is how many boards `board list` asks for.
	boardListLimit = 50
)

// The board itself is assembled in pkg/client; these are its names here.
type (
	boardActivity  = pkgclient.BoardActivity
	rankedBoard    = pkgclient.RankedBoard
	boardRead      = pkgclient.BoardRead
	boardDoc       = pkgclient.BoardView
	boardColumnDoc = pkgclient.BoardViewColumn
	boardIssueDoc  = pkgclient.BoardViewCard
)

const (
	boardMineJQL       = pkgclient.BoardMineJQL
	jiraBoardsChecked  = pkgclient.BoardsRanked
	boardIssueLimit    = pkgclient.BoardCardLimit
	boardDoneWindowJQL = pkgclient.BoardDoneWindowJQL
	boardPointsField   = pkgclient.PointsField
)

var (
	boardLocated    = pkgclient.LocatedBoards
	boardActivityOf = pkgclient.BoardActivityOf
	rankBoards      = pkgclient.RankBoards
	pickSprint      = pkgclient.PickSprint
)

// readBoard is pkg/client's read with this configuration's story-points field,
// and its refusal of an unknown quick filter naming the ones there are.
func (e *Env) readBoard(ctx context.Context, br tracker.BoardReader, id int64, r boardRead) (boardDoc, error) {
	if r.PointsID == nil {
		r.PointsID = e.boardPointsID
	}
	doc, err := pkgclient.ReadBoard(ctx, br, id, r)
	var unknown *pkgclient.UnknownQuickFilterError
	if errors.As(err, &unknown) {
		return doc, fmt.Errorf("%w; it has: %s", err, quickFilterNames(unknown.Available))
	}
	return doc, err
}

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
