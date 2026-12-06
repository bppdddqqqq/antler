package tui

import (
	"context"
	"errors"
	"strconv"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// A board's pickers (Plan 4, Task 7): `f` narrows a board to one person,
// client-side; `F` reads it again under one of its quick filters; and the
// Boards row on the Issues menu reaches every board the organisation has.
// None of them writes, and neither does anything else on a board view: a
// card's own screen is where it is acted on.

// The status lines this file leaves.
const (
	boardForLooking      = "the board is for looking -- Enter a card to act on it"
	noQuickFiltersStatus = "F: this server has no quick filters"
	noQuickFilterSeam    = "F: this organisation's boards have no quick filters here"
	boardNotLanded       = "f: nobody to pick from yet -- wait for the board to land"
)

// quickFilterPick is a quick filter picker's row: ID 0 is "(none)".
type quickFilterPick struct {
	ID   int64
	Name string
}

// noQuickFilters is what a quick filter picker's key holds when the server
// serves none (tracker.ErrNoQuickFilters). It is an answer, not a failure:
// filed as one, it never reaches the error banner or an error row, and the
// model takes the picker off the stack when it lands (landNoQuickFilters).
type noQuickFilters struct{}

// pickBoardAssignee is `f` on a board, in either view: the people on the
// cached board's cards, and a pick that narrows the board to theirs. The
// pick REPLACES the picker, so Esc from the narrowed board is the whole
// board again, and it sends no request: the narrowed board reads the key the
// board is already cached under, and only filters its rows.
func (m *model) pickBoardAssignee(s *Screen) tea.Cmd {
	var issues []tracker.Issue
	if v, _, ok := m.cache.get(s.Key); ok {
		if view, ok := v.(JiraBoardView); ok {
			for _, col := range view.Columns {
				for _, card := range col.Cards {
					issues = append(issues, card.Issue)
				}
			}
		}
	}
	if len(assigneeRows(issues)) == 0 {
		m.status = boardNotLanded
		return nil
	}
	ro, ok := m.opts.forOrg(s.org)
	if !ok {
		m.refuseRow()
		return nil
	}
	parent := *s.jiraBoard
	c := m.cache
	picker := assigneesScreen(c, ro, issueScope{}, "", issues, "Assignees · "+boardTitle(parent.Ref))
	picker.onEnter = func(payload any) tea.Cmd {
		p, ok := payload.(assigneePick)
		if !ok {
			return nil
		}
		return replace(jiraBoardScreen(c, ro, boardSpec{Ref: parent.Ref, Key: parent.Key, Filter: parent.Filter, Narrow: &p}))
	}
	return push(picker)
}

// quickFilter is `F` on a board, in either view: its quick filter picker,
// unless this organisation can have none -- no seam, or a server that has
// already said it serves none -- which the status line says instead.
func (m *model) quickFilter(s *Screen) tea.Cmd {
	ro, ok := m.opts.forOrg(s.org)
	if !ok {
		m.refuseRow()
		return nil
	}
	if ro.JiraQuickFilters == nil {
		m.status = noQuickFilterSeam
		return nil
	}
	if m.noQF[s.org] {
		m.status = noQuickFiltersStatus
		return nil
	}
	return push(jiraQuickFiltersScreen(m.cache, ro, *s.jiraBoard))
}

// boardHasQuickFilters reports whether `F` can offer a picker on the board on
// s, so the status row offers F only where it can. Data Center can never
// have one (measured), but that is learned from the seam's answer, not
// assumed: the first F there says so, and from then on F is not offered on
// that organisation's boards.
func (m *model) boardHasQuickFilters(s *Screen) bool {
	ro, ok := m.opts.forOrg(s.org)
	return ok && ro.JiraQuickFilters != nil && !m.noQF[s.org]
}

// jiraQuickFiltersScreen is one board's quick filters, then (none). Enter
// replaces it with the board read under the filter picked, so Esc from that
// is the board it was picked on, unfiltered.
func jiraQuickFiltersScreen(c *cache, opts Options, b boardSpec) Screen {
	k := jiraQuickFiltersKey(opts.Org, b.Ref.ID)
	read := opts.JiraQuickFilters
	return Screen{
		org:   opts.Org,
		Name:  "jira-quick-filters",
		Title: "Quick filters · " + boardTitle(b.Ref),
		Key:   k,
		load: func() tea.Cmd {
			return func() tea.Msg {
				if read == nil {
					return loadedMsg{key: k, err: errors.New(noQuickFilterSeam)}
				}
				fs, err := read(context.Background(), b.Ref.ID)
				if errors.Is(err, tracker.ErrNoQuickFilters) {
					return loadedMsg{key: k, value: noQuickFilters{}, org: opts.Org}
				}
				if err != nil {
					return loadedMsg{key: k, err: err}
				}
				return loadedMsg{key: k, value: fs, org: opts.Org}
			}
		},
		rowsFn: func() []listRow {
			return cachedRows(c, k, func(v any) []listRow {
				if _, none := v.(noQuickFilters); none {
					return []listRow{{Cells: []string{"  this server has no quick filters"}, Style: "dim"}}
				}
				fs, _ := v.([]JiraQuickFilter)
				rows := []listRow{{Cells: []string{"  (none)"}, Payload: quickFilterPick{}}}
				for _, f := range fs {
					rows = append(rows, listRow{Cells: []string{"  " + render.Line(f.Name)}, Payload: quickFilterPick{ID: f.ID, Name: f.Name}})
				}
				return rows
			})
		},
		onEnter: func(payload any) tea.Cmd {
			p, ok := payload.(quickFilterPick)
			if !ok {
				return nil
			}
			// (none) on a board picked from unfiltered is that same board,
			// under the key it is already cached by, so it costs no read.
			key := jiraBoardKey(opts.Org, b.Ref.ID, p.ID)
			if p.ID == 0 && b.Filter == 0 {
				key = b.Key
			}
			return replace(jiraBoardScreen(c, opts, boardSpec{Ref: b.Ref, Key: key, Filter: p.ID}))
		},
	}
}

// landNoQuickFilters is the loadedMsg arm for a server with no quick
// filters: the answer is filed (a picker left on another tab's stack draws
// it as one dim row, not "loading" for good), the organisation is
// remembered as having none, and the picker is taken off the stack when it is
// the screen on show, with the status line saying why.
func (m *model) landNoQuickFilters(msg loadedMsg) tea.Cmd {
	if m.pending != nil && m.pending.joined == msg.key.joined {
		m.pending = nil
	}
	m.putLoaded(msg)
	if m.noQF == nil {
		m.noQF = map[string]bool{}
	}
	m.noQF[msg.org] = true
	if s := m.current(); s != nil && s.Key == msg.key && !m.onOverview() {
		cmd := m.pop()
		m.status = noQuickFiltersStatus
		return cmd
	}
	return m.reload()
}

// jiraBoardsScreen is the organisation's boards, for the Issues menu's
// Boards row. Enter opens one as a screen of its own.
func jiraBoardsScreen(c *cache, opts Options) Screen {
	k := jiraBoardsKey(opts.Org)
	read := opts.JiraBoards
	return Screen{
		org:     opts.Org,
		Name:    "jira-boards",
		Title:   "Boards · " + render.Line(opts.JiraProject),
		Key:     k,
		Columns: jiraBoardsColumns,
		load: func() tea.Cmd {
			return func() tea.Msg {
				if read == nil {
					return loadedMsg{key: k, err: errNoBoards}
				}
				bs, err := read(context.Background())
				if err != nil {
					return loadedMsg{key: k, err: err}
				}
				return loadedMsg{key: k, value: bs, org: opts.Org}
			}
		},
		rowsFn: func() []listRow {
			return cachedRows(c, k, func(v any) []listRow {
				bs, _ := v.([]JiraBoardRef)
				if len(bs) == 0 {
					return []listRow{{Cells: []string{"  no boards"}, Style: "dim"}}
				}
				rows := make([]listRow, 0, len(bs))
				for _, b := range bs {
					rows = append(rows, listRow{
						Cells:   []string{strconv.FormatInt(b.ID, 10), b.Type, b.Name},
						Payload: b,
					})
				}
				return rows
			})
		},
		onEnter: func(payload any) tea.Cmd {
			b, ok := payload.(JiraBoardRef)
			if !ok {
				return nil
			}
			return push(jiraBoardScreen(c, opts, boardSpec{Ref: b, Key: jiraBoardKey(opts.Org, b.ID, 0)}))
		},
	}
}

// jiraBoardsColumns is the Boards picker: id, type, name.
var jiraBoardsColumns = []column{
	{Name: "id", MinWidth: 6},
	{Name: "type", Width: 8},
	{Name: "name"},
}
