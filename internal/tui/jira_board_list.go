package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/pkg/markup"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// A board's List view (Plan 4, Task 5): the board's rows as an ordinary list,
// whose column headings fold, under a header row naming the board and its
// sprint, with a card's issue in the detail pane and its linked pull request
// above it. The pull request's CI is the one thing here that costs a request,
// and only for the card the cursor rests on: a board of fifty cards must not
// be fifty CI reads.

// jiraBoardHeader is a board's header row: its name, the sprint shown and
// when it ends, and whatever narrows or qualifies what the board draws.
// Every server value is made one line here and the whole made printable
// (oneLine) before it is returned, because the View measures it to fit it:
// an escape is zero cells to that measure and several once oneLine makes it
// visible, so a header cleaned only after fitting lost its ellipsis -- the
// carried tab-row defect tabText fixed, one row down.
func jiraBoardHeader(v JiraBoardView, narrow *assigneePick) string {
	out := " " + boardTitle(v.Board)
	switch {
	case v.NoSprint:
		out += " · no active sprint -- the backlog is not shown"
	case v.Sprint != "":
		out += " · " + render.Line(v.Sprint)
		if !v.SprintEnds.IsZero() {
			// In the offset the server gave, not UTC, because that is what
			// `antler board show` prints (internal/cli/board.go), and the tab
			// and the command must not disagree about the day a sprint ends;
			// UTC would move one ending just after a server's midnight back a
			// day. A date and never an age, because it is a deadline rather
			// than something that happened, in the one layout a date takes
			// in every pane (when).
			out += " ends " + v.SprintEnds.Format(dateLayout)
		}
	}
	if v.SprintsMore > 0 {
		out += fmt.Sprintf(" (+%d more active)", v.SprintsMore)
	}
	if v.Filter != "" {
		out += " · filter: " + render.Line(v.Filter)
	}
	if narrow != nil {
		out += " · " + narrowNameIn(v, *narrow)
	}
	if v.Unplaced > 0 {
		out += fmt.Sprintf(" · +%d not on a column", v.Unplaced)
	}
	if v.PRsErr != "" {
		out += " · PRs could not be read"
	}
	return oneLine(out)
}

// boardHeaderFn is a board screen's header: from the cached view once it has
// landed, and the board's name alone until then (or when the read failed,
// which the list pane already says).
func boardHeaderFn(c *cache, b boardSpec) func(int) string {
	return func(int) string {
		if v, _, ok := c.get(b.Key); ok {
			if view, ok := v.(JiraBoardView); ok {
				return jiraBoardHeader(view, b.Narrow)
			}
		}
		return " " + oneLine(boardTitle(b.Ref))
	}
}

// boardFoldMsg is Enter on a column heading: fold it, or unfold it. A message
// rather than the screen doing it, because the fold lives in model.jb and no
// screen closure may hold the model (see jiraBoardUI).
type boardFoldMsg struct {
	ui  string
	col int
}

// applyBoardFold toggles one heading's fold. The cursor stays on the heading:
// folding drops only rows BELOW it, so its index does not move.
func (m *model) applyBoardFold(msg boardFoldMsg) tea.Cmd {
	ui := m.jb[msg.ui]
	if ui == nil {
		ui = &jiraBoardUI{}
		m.jb[msg.ui] = ui
	}
	if ui.folded == nil {
		ui.folded = map[int]bool{}
	}
	if ui.folded[msg.col] {
		delete(ui.folded, msg.col)
	} else {
		ui.folded[msg.col] = true
	}
	return m.reload()
}

// enterBoardRow is Enter on a board's row: a heading folds, a card opens its
// issue with the card's pull request carried along, and an empty column's row
// does nothing.
func enterBoardRow(c *cache, opts Options, b boardSpec) func(any) tea.Cmd {
	ui := jiraBoardUIKey(opts.Org, b.Ref.ID)
	return func(payload any) tea.Cmd {
		switch p := payload.(type) {
		case jiraColumnHeading:
			return func() tea.Msg { return boardFoldMsg{ui: ui, col: p.Col} }
		case issuePick:
			if p.Key == "" {
				return nil
			}
			pr, _ := cardPR(c, b.Key, p.Key)
			return push(issueScreenFor(c, opts, p.Key, pr))
		}
		return nil
	}
}

// cardPR is the pull request a card links to, and how many more name it, as
// the cached board says. Nothing when the board is not cached or the card is
// not on it.
func cardPR(c *cache, k cacheKey, key string) (*JiraCardPR, int) {
	v, _, ok := c.get(k)
	if !ok {
		return nil, 0
	}
	view, ok := v.(JiraBoardView)
	if !ok {
		return nil, 0
	}
	for _, col := range view.Columns {
		for _, card := range col.Cards {
			if card.Issue.Key == key {
				return card.PR, card.PRMore
			}
		}
	}
	return nil, 0
}

// cardCI is a linked pull request's CI word as already known: the word a
// card's detail read (prCIKey), else the Overview's for the same pull
// request, else nothing. It never fetches -- that is what lets anything draw
// it per card.
func cardCI(c *cache, org string, p *JiraCardPR) string {
	if p == nil {
		return ""
	}
	if v, _, ok := c.get(prCIKey(org, p.Repo, p.PR.ID, p.PR.Source.Commit)); ok {
		if w, ok := v.(string); ok && w != "" {
			return w
		}
	}
	if v, _, ok := c.get(overviewWorkKey(org)); ok {
		if work, ok := v.(OverviewWork); ok {
			for _, o := range work.PRs {
				if o.Repo == p.Repo && o.PR.ID == p.PR.ID {
					return o.CI
				}
			}
		}
	}
	return ""
}

// jiraCardDetail is a board row's detail: a card's issue, as any issue list
// draws it, with its pull request above. A heading or an empty column's row
// has none.
func jiraCardDetail(c *cache, opts Options, k cacheKey) func(any, int) (detail, detailFetch) {
	issue := issueDetail(c, opts)
	return func(payload any, width int) (detail, detailFetch) {
		p, ok := payload.(issuePick)
		if !ok || p.Key == "" {
			return detail{}, nil
		}
		d, fetch := issue(payload, width)
		pr, more := cardPR(c, k, p.Key)
		return withPRBlock(c, opts, pr, more, d, fetch)
	}
}

// withPRBlock puts a linked pull request's block above an issue's detail,
// and adds the one read it may owe: the pull request's CI, when the seam
// exists and the word is not cached for its head commit. The board's own
// load never reads CI, so this is the only place a card's CI is fetched.
func withPRBlock(c *cache, opts Options, pr *JiraCardPR, more int, d detail, fetch detailFetch) (detail, detailFetch) {
	if pr == nil {
		return d, fetch
	}
	block := []markup.Row{{
		Text:  fmt.Sprintf("pull request: %s #%d %s", render.Line(pr.Repo.String()), pr.PR.ID, render.Line(pr.PR.Title)),
		Style: "heading",
	}}
	var facts []string
	if pr.Approvals != "" {
		facts = append(facts, render.Line(pr.Approvals))
	}
	if opts.PRCI != nil {
		k := prCIKey(opts.Org, pr.Repo, pr.PR.ID, pr.PR.Source.Commit)
		v, _, cached := c.get(k)
		word := cardCI(c, opts.Org, pr)
		switch {
		case word != "":
		case !cached:
			word = "loading"
		default:
			if _, failed := v.(error); failed {
				word = "could not be read"
			} else {
				word = "none"
			}
		}
		facts = append(facts, "CI "+render.Line(word))
		// A copy, not an append onto the issue detail's slice: that one is
		// built per call today, but aliasing it would let this key land in
		// whatever shares its backing array.
		d.keys = append(append([]cacheKey(nil), d.keys...), k)
		if !cached {
			ci, p := opts.PRCI, *pr
			fetch = append(fetch, detailLoad{key: k, run: func(ctx context.Context) tea.Msg {
				w, err := ci(ctx, p.Repo, p.PR)
				// quiet: a CI word that cannot be read costs that word, not
				// a banner over the card's issue, which did read.
				return loadedMsg{key: k, value: w, err: err, quiet: true}
			}})
		}
	}
	if len(facts) > 0 {
		block = append(block, markup.Row{Text: strings.Join(facts, " · ")})
	}
	if more > 0 {
		block = append(block, markup.Row{Text: fmt.Sprintf("+%d more pull requests name it", more), Style: "dim"})
	}
	block = append(block, markup.Row{})
	// The issue's half may still be loading, which is prose rather than
	// rows; it goes under the block as one row, so the pull request is
	// drawn as soon as the board knows it.
	switch {
	case d.Rows != nil:
		block = append(block, d.Rows...)
	case d.Text != "":
		block = append(block, markup.Row{Text: d.Text})
	}
	d.Rows, d.Text = block, ""
	return d, fetch
}

// landQuiet files a quiet read's answer: one whose failure costs only what it
// was for (a card's CI word), never the banner or the status line.
//
// The rest of the ordinary path still holds. A cancellation is dropped and
// never cached -- the cursor left mid-read, and caching it would pin "could
// not be read" on a card that never failed -- and it re-selects, for the
// reason the ordinary arm does. Any other failure is cached, so the detail
// draws it and nothing asks again until `r`. A 429 is the exception that
// heals, on the background section's terms: the same budget
// (scheduleSelfHeal), the status line left as it was, and a landed read
// clearing the budget.
func (m *model) landQuiet(msg loadedMsg) tea.Cmd {
	if m.pending != nil && m.pending.joined == msg.key.joined {
		m.pending = nil
	}
	if msg.err != nil {
		if errors.Is(msg.err, context.Canceled) {
			return m.selectCurrent()
		}
		// A card's CI word read before keeps its word, marked (G-S9).
		m.cache.fail(msg.key, msg.err)
		var heal tea.Cmd
		if _, throttled := transport.Throttled(msg.err); throttled {
			saved := m.status
			heal, _ = m.scheduleSelfHeal(msg.key, msg.err)
			m.status = saved
		}
		return tea.Batch(m.reload(), heal)
	}
	delete(m.throttleTries, msg.key)
	m.putLoaded(msg)
	return m.reload()
}

// describeBoard is the status line's count on a board: its cards, as the
// pane title and the tab count them (entityCount), not its rows, which
// include a heading per column and a row per empty one. A folded column's
// cards are counted: folding hides them from the list, but the board still
// holds them, and a count that dropped with every fold would say the board
// changed when only the view did.
func (m *model) describeBoard(s *Screen) (string, bool) {
	if s == nil || s.jiraBoard == nil {
		return "", false
	}
	v, age, ok := m.cache.get(m.listKey)
	if !ok {
		return "", false
	}
	n, known := entityCount(v)
	if _, isView := v.(JiraBoardView); !isView || !known {
		return "", false
	}
	cards := "cards"
	count := countText(n, m.cache.bound(m.listKey))
	if count == "1" {
		cards = "card"
	}
	// A board the timer refetched in place and could not read again keeps
	// its cards, and says so as a list does (G-S9).
	return fmt.Sprintf("%s %s, %s", count, cards, formatAge(age)) + m.staleNote(m.listKey), true
}
