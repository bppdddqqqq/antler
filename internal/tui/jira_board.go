package tui

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// Jira boards (Plan 4): a board is a tab whose rows are its columns, each a
// heading and then its cards. This file is its data -- the role, the types the
// Options seams answer with, the keys and the load -- and the flattened rows
// both board views draw. The views are jira_board_list.go and
// jira_board_columns.go.
//
// "Board" already means the whole tab set in this package (planBoard,
// BoardNotes, the board-*.txt goldens), so Jira's boards are JiraBoard… here.
//
// The role is declared HERE and not in pkg/config, for the Overview's
// reason: a hand-written tui.sections cannot name it, because
// config.ValidateSections refuses "jira-board" with its unknown-role sentence,
// and the board id it needs is a field the decoder refuses. The only way to
// get a board tab is JiraBoardSection, from a board internal/cli read. It is
// exported so internal/cli can recognise a board tab it derived (planning
// keeps one without ValidateSections), never to mint one.
const RoleJiraBoard config.Role = "jira-board"

// JiraBoardRef names one board: its server id, its name and its type
// ("scrum", "kanban", or whatever the server says).
type JiraBoardRef struct {
	ID   int64
	Name string
	Type string
}

// JiraBoardView is one board as read, already judged in internal/cli: the
// sprint shown, the columns in the board's order with the cards each holds,
// and each card's linked pull request. Built there by the code `antler board
// show` runs, so the tab and the command cannot disagree about a board.
type JiraBoardView struct {
	Board       JiraBoardRef
	Sprint      string // "" on kanban or with no active sprint
	SprintEnds  time.Time
	SprintsMore int
	NoSprint    bool
	Filter      string // the quick filter's name, "" for none
	Columns     []JiraColumn
	// Unplaced is how many cards are in a status no column holds. They are
	// counted, never drawn: a card drawn in a column that does not hold its
	// status would say something about it the board does not.
	Unplaced int
	Total    int
	PRsErr   string // the PR lists' failure; costs the links, not the board
}

// JiraColumn is one column of a board and the cards in it, in board order.
type JiraColumn struct {
	Name  string
	Cards []JiraCard
}

// JiraCard is one issue on a board, its story points as the server gave them
// ("" for none), and the pull request linked to it, if any, with how many
// more name it.
type JiraCard struct {
	Issue  tracker.Issue
	Points string
	PR     *JiraCardPR
	PRMore int
}

// JiraCardPR is the pull request a card links to, with its approvals already
// worded by internal/cli, as the Overview's My PRs are.
type JiraCardPR struct {
	Repo      forge.RepoRef
	PR        forge.PullRequest
	Approvals string // "2/3 ✓", "" with no reviewers
}

// boardTitle is a board's name on one line, or "Board <id>" when that leaves
// nothing: internal/cli's boardTabName for a tab, here for a board the Boards
// picker opens and for the header row, since a nameless board's screen would
// otherwise say nothing of which board it is.
func boardTitle(b JiraBoardRef) string {
	if n := strings.TrimSpace(render.Line(b.Name)); n != "" {
		return n
	}
	return fmt.Sprintf("Board %d", b.ID)
}

// JiraQuickFilter is one of a board's quick filters.
type JiraQuickFilter struct {
	ID   int64
	Name string
}

// errNoBoards is a board tab on an organisation whose Options carry no board
// seam: internal/cli never builds one, so this is defence, said by name.
var errNoBoards = errors.New("this organisation's boards cannot be read here")

// JiraBoardSection is a board's tab, for internal/cli to put in the slot the
// project's issue list would have. It is the only way to mint the role.
func JiraBoardSection(b JiraBoardRef, from string) config.Section {
	return config.Section{Title: b.Name, Role: RoleJiraBoard, From: from, JiraBoard: b.ID}
}

// The keys. A board tab's own rows are under its sectionKey, like any tab's;
// these are the others, each scoped by organisation, since two organisations'
// Jira may both have a board 1.
//
// jiraBoardKey is a board pushed as a screen of its own (filtered by a quick
// filter, say), so it never shares an entry with the tab. qf 0 is no filter.
func jiraBoardKey(org string, id, qf int64) cacheKey {
	return scopedKey(org, "jira-board", strconv.FormatInt(id, 10), strconv.FormatInt(qf, 10))
}

// jiraBoardsKey is the organisation's boards, for the Boards picker.
func jiraBoardsKey(org string) cacheKey { return scopedKey(org, "jira-boards") }

// jiraQuickFiltersKey is one board's quick filters, for its picker.
func jiraQuickFiltersKey(org string, id int64) cacheKey {
	return scopedKey(org, "jira-quick-filters", strconv.FormatInt(id, 10))
}

// prCIKey is a pull request's CI word, written by a card's detail fetch. The
// head commit is in the key because CI is a verdict on a commit: a push makes
// the old word about a commit the PR no longer has, and keying on it retires
// that word without an expiry.
func prCIKey(org string, repo forge.RepoRef, id int64, head string) cacheKey {
	return scopedKey(org, "pr-ci", repo.String(), strconv.FormatInt(id, 10), head)
}

// boardSpec is everything a board screen needs to know about which board it
// shows and how: the board, the key its view is cached under (a tab's
// sectionKey, or jiraBoardKey for a pushed one), the quick filter it is read
// with (0 for none), and the person it is narrowed to, client-side (nil for
// everyone).
type boardSpec struct {
	Ref    JiraBoardRef
	Key    cacheKey
	Filter int64
	Narrow *assigneePick
}

// boardSpecOf is a board tab's spec. The section carries the board's id and
// name, not its type, which the view answers with when it lands.
func boardSpecOf(s config.Section) boardSpec {
	return boardSpec{Ref: JiraBoardRef{ID: s.JiraBoard, Name: s.Title}, Key: sectionKey(s)}
}

// boardView is which of a board's two views is drawn.
type boardView int

const (
	boardColumns boardView = iota
	boardList
)

// jiraBoardUI is what the person did to one board this session: whether they
// chose a view with `b` (and which), and which column headings they folded.
//
// It lives on the model (model.jb), keyed by organisation and board, and not
// in tabState or on a Screen: a fold must survive a pop, a tab switch and the
// board being pushed again from the Boards picker, and each of those builds
// or restores a Screen from scratch. No closure captures *model, so the model
// applies it to the rows (boardRows) rather than a rowsFn reading it.
//
// top is the Columns view's window per column: the first item each column
// draws, kept by settleBoardCursor so the cursor's card stays whole on
// screen, and kept per column so a column the cursor left stays scrolled
// where it was.
type jiraBoardUI struct {
	chosen bool
	view   boardView
	folded map[int]bool
	top    map[int]int
}

// jiraBoardUIKey is model.jb's key: two organisations' board 1 are two boards.
func jiraBoardUIKey(org string, id int64) string {
	return org + "\x00" + strconv.FormatInt(id, 10)
}

// jiraColumnHeading is a column's heading row: which column, its name, and
// how many cards it holds as drawn. jiraColumnEmpty is the one row of a column
// holding none. Both are payloads the views map back to a column.
type jiraColumnHeading struct {
	Col  int
	Name string
	N    int
}

type jiraColumnEmpty struct{ Col int }

// jiraCardColumns is a card row: the key, its points, who has it, its pull
// request, then the summary in whatever room is left. The key grows rather
// than cuts, for issueColumns' reason.
var jiraCardColumns = []column{
	{Name: "key", MinWidth: 8},
	{Name: "points", Width: 4},
	{Name: "assignee", Width: 14},
	{Name: "pr", Width: 12},
	{Name: "summary"},
}

// loadJiraBoard reads one board through the organisation's seam. It seeds
// nothing: a card's issue detail is the issue's own read, and the linked
// pull request's overview is fetched when a detail needs it.
func loadJiraBoard(opts Options, b boardSpec) tea.Cmd {
	read := opts.JiraBoard
	return func() tea.Msg {
		if read == nil {
			return loadedMsg{key: b.Key, err: errNoBoards}
		}
		v, err := read(context.Background(), b.Ref.ID, b.Filter)
		if err != nil {
			return loadedMsg{key: b.Key, err: err}
		}
		// The server's count of the board's cards, of which a read capped
		// at internal/cli's boardIssueLimit placed some on its columns.
		return loadedMsg{key: b.Key, value: v, org: opts.Org, bound: &listBound{total: v.Total}}
	}
}

// jiraBoardScreen is one board. Its rows are the cached view's, flattened;
// folding is applied by the model (boardRows). Its header row names the board
// and its sprint, a card's detail is its issue with its pull request above,
// and Enter folds a heading or opens a card. It has no write: a board is for
// looking, and a card's own screen is where it is acted on.
func jiraBoardScreen(c *cache, opts Options, b boardSpec) Screen {
	k := b.Key
	title := boardTitle(b.Ref)
	if b.Narrow != nil {
		title += " · " + narrowName(c, k, *b.Narrow)
	}
	return Screen{
		org:       opts.Org,
		Name:      "jira-board",
		Title:     title,
		Key:       k,
		Columns:   jiraCardColumns,
		load:      func() tea.Cmd { return loadJiraBoard(opts, b) },
		jiraBoard: &b,
		boardAt:   &boardPlace{},
		header:    boardHeaderFn(c, b),
		onSelect:  jiraCardDetail(c, opts, k),
		onEnter:   enterBoardRow(c, opts, b),
		rowsFn: func() []listRow {
			return cachedRows(c, k, func(v any) []listRow {
				view, _ := v.(JiraBoardView)
				return jiraBoardRows(view, b.Narrow)
			})
		},
	}
}

// narrowName is the person a board is narrowed to, by the display name a card
// of theirs carries, else their login.
func narrowName(c *cache, k cacheKey, p assigneePick) string {
	if p.Unassigned {
		return "unassigned"
	}
	if v, _, ok := c.get(k); ok {
		if view, ok := v.(JiraBoardView); ok {
			return narrowNameIn(view, p)
		}
	}
	return render.Line(p.Login)
}

// narrowNameIn is narrowName over a view already in hand, which is what the
// header row has.
func narrowNameIn(view JiraBoardView, p assigneePick) string {
	if p.Unassigned {
		return "unassigned"
	}
	for _, col := range view.Columns {
		for _, card := range col.Cards {
			if u := card.Issue.Assignee; u != nil && u.ID == p.Login && u.DisplayName != "" {
				return render.Line(u.DisplayName)
			}
		}
	}
	return render.Line(p.Login)
}

// jiraBoardRows is the board as one list: per column a heading, then its
// cards, or one dim row saying it holds none. Both views draw these rows, so
// the cursor is one cursor whichever is on show, and every row key that reads
// an issuePick works on a card unchanged.
//
// narrow keeps one person's cards (or the unassigned ones). A column left
// with none still has its heading and its empty row: a narrowed board is the
// same board, and its columns do not move.
func jiraBoardRows(v JiraBoardView, narrow *assigneePick) []listRow {
	if len(v.Columns) == 0 {
		return []listRow{{Cells: []string{"  this board has no columns"}, Style: "dim"}}
	}
	var out []listRow
	for i, col := range v.Columns {
		var cards []JiraCard
		for _, card := range col.Cards {
			if narrow == nil || cardIsFor(card, *narrow) {
				cards = append(cards, card)
			}
		}
		out = append(out, listRow{
			Cells:   []string{fmt.Sprintf("%s (%d)", render.Line(col.Name), len(cards))},
			Style:   "heading",
			Payload: jiraColumnHeading{Col: i, Name: col.Name, N: len(cards)},
		})
		if len(cards) == 0 {
			out = append(out, listRow{Cells: []string{"  nothing here"}, Style: "dim", Payload: jiraColumnEmpty{Col: i}})
			continue
		}
		for _, card := range cards {
			out = append(out, listRow{
				Cells:   jiraCardCells(card),
				Payload: issuePick{Key: card.Issue.Key},
				Style:   priorityStyle(card.Issue),
			})
		}
	}
	return out
}

// cardIsFor reports whether a card is the narrowed-to person's: by the
// assignee's id, which is what the assignee picker carries (see assigneeRows).
func cardIsFor(card JiraCard, p assigneePick) bool {
	u := card.Issue.Assignee
	if p.Unassigned {
		return u == nil
	}
	return u != nil && u.ID == p.Login
}

// jiraCardCells is a card's row in jiraCardColumns' order.
func jiraCardCells(card JiraCard) []string {
	who := "unassigned"
	if u := card.Issue.Assignee; u != nil && u.DisplayName != "" {
		who = u.DisplayName
	} else if u != nil {
		who = u.ID
	}
	pr := ""
	if card.PR != nil {
		pr = fmt.Sprintf("#%d", card.PR.PR.ID)
		if card.PRMore > 0 {
			pr += fmt.Sprintf(" +%d", card.PRMore)
		}
	}
	return []string{card.Issue.Key, card.Points, who, pr, card.Issue.Summary}
}

// boardCards is every card on a board's columns, which is what its tab
// counts: an unplaced card is not on the board as drawn.
func (v JiraBoardView) boardCards() int {
	n := 0
	for _, col := range v.Columns {
		n += len(col.Cards)
	}
	return n
}

// boardRows applies what the person did to a board to its rows: in the List
// view a folded heading keeps itself and drops every row under it. Any other
// screen's rows pass through untouched.
//
// It is the model's, not the rowsFn's, because the fold lives in model.jb and
// a rowsFn closing over *model would hold a stale copy (see Screen.onSelect).
func (m *model) boardRows(s *Screen, rows []listRow) []listRow {
	if s == nil || s.jiraBoard == nil {
		return rows
	}
	ui := m.jb[jiraBoardUIKey(s.org, s.jiraBoard.Ref.ID)]
	if ui == nil || len(ui.folded) == 0 {
		return rows
	}
	if v, _ := m.boardViewOf(s); v != boardList {
		return rows
	}
	out := make([]listRow, 0, len(rows))
	folded := false
	for _, r := range rows {
		if h, ok := r.Payload.(jiraColumnHeading); ok {
			folded = ui.folded[h.Col]
			out = append(out, r)
			continue
		}
		if !folded {
			out = append(out, r)
		}
	}
	return out
}
