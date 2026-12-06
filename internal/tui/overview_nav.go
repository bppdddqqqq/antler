package tui

import (
	"fmt"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bppdddqqqq/antler/internal/render"
)

// Moving around the Overview (Plan 3): Tab between its widgets, j/k within
// the focused one, Enter on a widget's title to open it full screen as an
// ordinary list, and Enter on a row to open that item's own screen.
//
// The Overview is for looking. Every key that would act on a row -- a write,
// a yank, a browser, a search -- says so instead, because a widget row is a
// glimpse cut to fit, and the place to act on it is the list Enter opens.

// overviewState is where the person is on the Overview: which widget has
// focus, and each widget's cursor and window. It lives on the model rather
// than in tabState and is never touched by push, pop or switchSection: the
// Overview is one screen whatever is stacked on it, so Esc from a widget's
// full-screen list -- or h/l away and back -- lands on the widget that was
// focused, on the row it was on.
type overviewState struct {
	focus widgetKind
	// cursor -1 is the widget's title, which is where every widget starts:
	// Enter there opens the widget, and no row is claimed before the person
	// has moved onto one.
	cursor, top map[widgetKind]int
}

// overviewForLooking is what every acting key says on the Overview.
const overviewForLooking = "the overview is for looking -- Enter a row to act on it"

// widgetOrder is every widget kind, in grid order.
var widgetOrder = []widgetKind{widgetNeeds, widgetPRs, widgetIssues, widgetCI}

// newOverviewState starts focus on the first widget drawn, every cursor on
// its title.
func newOverviewState(root Options) overviewState {
	st := overviewState{cursor: map[widgetKind]int{}, top: map[widgetKind]int{}}
	for _, k := range widgetOrder {
		st.cursor[k] = -1
	}
	if kinds := overviewKinds(root); len(kinds) > 0 {
		st.focus = kinds[0]
	}
	return st
}

// ovCursor is widget k's cursor, held inside the rows it has now: a refetch
// can shorten a widget under a cursor that was on its last row.
func (m *model) ovCursor(k widgetKind, rows int) int {
	c := -1
	if m.ov.cursor != nil {
		if v, ok := m.ov.cursor[k]; ok {
			c = v
		}
	}
	return clampInt(c, -1, rows-1)
}

// overviewRects is where each of kinds is drawn at the current size: the
// area overviewView leaves between the header and the status row.
func (m *model) overviewRects(kinds []widgetKind) []rect {
	width, total := m.frameWidth(), m.frameHeight()
	used := 1 + len(m.overlayRows(width)) + 1 // header, overlay, status
	if m.tabRows() > 0 {
		used++
	}
	if line, _ := m.overviewUnopened(); line != "" {
		used++
	}
	return overviewLayout(len(kinds), width, maxInt(0, total-used))
}

// widgetWindow is how many of wd's rows a cursor can be seen on in a body of
// bodyRows: the footer takes one, and when the rows do not fit, `+N more`
// takes another.
func widgetWindow(wd widget, bodyRows int) int {
	room := bodyRows
	if wd.footer != "" && bodyRows >= 2 {
		room--
	}
	if len(wd.rows) > room {
		room--
	}
	return room
}

// widgetTop is where widget wd's window starts so its cursor row is in it.
// The title (-1) scrolls the widget to its top.
func widgetTop(wd widget, cursor, top, bodyRows int) int {
	return clampScroll(maxInt(cursor, 0), top, widgetWindow(wd, bodyRows), len(wd.rows))
}

// overviewKey is a key on the Overview. false means "not mine": quit, h/l,
// the menus, r and R, Esc and ctrl+c mean what they mean everywhere, and
// handleKey goes on to them.
func (m *model) overviewKey(name string, msg tea.KeyMsg) (tea.Cmd, bool) {
	if m.ov.cursor == nil {
		// A model built by hand rather than by newModel.
		m.ov = newOverviewState(m.opts)
	}
	kinds := overviewKinds(m.opts)
	switch name {
	case "tab", "backtab":
		if len(kinds) == 0 {
			return nil, true
		}
		at, focus := 0, m.overviewFocus(kinds)
		for i, k := range kinds {
			if k == focus {
				at = i
			}
		}
		step := 1
		if name == "backtab" {
			step = -1
		}
		m.ov.focus = kinds[((at+step)%len(kinds)+len(kinds))%len(kinds)]
		return nil, true
	case "down", "up", "top", "bottom", "halfdown", "halfup":
		if len(kinds) > 0 {
			m.moveOverviewCursor(name, kinds)
		}
		return nil, true
	case "enter":
		if len(kinds) == 0 {
			return nil, true
		}
		return m.enterOverview(kinds), true
	case "yank":
		// `y` copies the error on show here as it does everywhere else -- a
		// late write's failure, a panel's -- since that is not acting on a
		// glimpsed row, which is what the Overview refuses. Refused, a late
		// failure could be copied only by opening it with `!` first.
		if m.errorOnShow() != nil {
			return nil, false
		}
		m.status = overviewForLooking
		return nil, true
	case "search", "next", "prev", "yank-url", "yank-id", "open", "range",
		"assignee", "preview", "state", "diff":
		m.status = overviewForLooking
		return nil, true
	case "":
		if actionFor(msg) != nil {
			m.status = overviewForLooking
			return nil, true
		}
	}
	return nil, false
}

// moveOverviewCursor is j/k, g/G and the half pages within the focused
// widget, then its window moved so the cursor row stays on screen.
func (m *model) moveOverviewCursor(name string, kinds []widgetKind) {
	k := m.overviewFocus(kinds)
	wd := overviewWidget(m.cache, m.opts, k, m.opts.RefetchEvery <= 0)
	bodyRows := 0
	for i, r := range m.overviewRects(kinds) {
		if kinds[i] == k {
			bodyRows = r.h - m.frameRows()
		}
	}
	half := maxInt(1, widgetWindow(wd, bodyRows)/2)
	c := m.ovCursor(k, len(wd.rows))
	switch name {
	case "down":
		c++
	case "up":
		c--
	case "top":
		c = -1
	case "bottom":
		c = len(wd.rows) - 1
	case "halfdown":
		c += half
	case "halfup":
		c -= half
	}
	c = clampInt(c, -1, len(wd.rows)-1)
	m.ov.cursor[k] = c
	m.ov.top[k] = widgetTop(wd, c, m.ov.top[k], bodyRows)
}

// clampOverview keeps every widget's window over its cursor at the current
// size. A resize across overviewGridMinWidth turns the grid into a stack, and
// a window that fitted a tall widget would leave the cursor under a short
// one's `+N more`.
func (m *model) clampOverview() {
	if m.ov.top == nil {
		return
	}
	kinds := overviewKinds(m.opts)
	timerOff := m.opts.RefetchEvery <= 0
	for i, r := range m.overviewRects(kinds) {
		k := kinds[i]
		wd := overviewWidget(m.cache, m.opts, k, timerOff)
		m.ov.top[k] = widgetTop(wd, m.ovCursor(k, len(wd.rows)), m.ov.top[k], r.h-m.frameRows())
	}
}

// enterOverview is Enter: on a title, a heading or a note, the focused widget
// full screen on that row; on an item, the item's own screen.
func (m *model) enterOverview(kinds []widgetKind) tea.Cmd {
	k := m.overviewFocus(kinds)
	wd := overviewWidget(m.cache, m.opts, k, m.opts.RefetchEvery <= 0)
	c := m.ovCursor(k, len(wd.rows))
	var payload any
	if c >= 0 {
		payload = wd.rows[c].Payload
	}
	switch payload.(type) {
	case nil, notificationNote, errorView:
		cmd := m.push(widgetScreen(m.cache, m.opts, k))
		// The full-screen list's rows begin with the widget's own, so the
		// cursor lands on the row it was on.
		if n := len(m.list.Rows); n > 0 {
			m.list.Selected = clampInt(c, 0, n-1)
		}
		return tea.Batch(cmd, m.selectCurrent())
	}
	return overviewEnter(m.cache, m.opts)(payload)
}

// widgetScreen is widget k full screen: every row the widget has, uncut,
// then its footer and the Needs reports' notes, as an ordinary list with the
// detail pane beside it. It reads the Overview's own keys, so `r` here
// refreshes the Overview too.
func widgetScreen(c *cache, root Options, k widgetKind) Screen {
	timerOff := root.RefetchEvery <= 0
	return Screen{
		// The root's, which is "", as the Overview's: each row carries its
		// own organisation.
		org:     root.Org,
		Name:    "widget",
		Title:   widgetTitles[k],
		loads:   overviewLoads(root),
		Columns: overviewWidget(c, root, k, timerOff).cols,
		rowsFn: func() []listRow {
			wd := overviewWidget(c, root, k, timerOff)
			rows := append([]listRow(nil), wd.rows...)
			note := func(text string) {
				rows = append(rows, listRow{Cells: []string{render.Line(text)}, Style: "dim", Payload: notificationNote{Text: text}})
			}
			if wd.footer != "" {
				note(wd.footer)
			}
			if k == widgetNeeds {
				for _, org := range overviewOrgs(root) {
					v, _, _ := c.get(overviewNeedsKey(org))
					rep, _ := v.(NotificationReport)
					for _, n := range rep.Notes {
						if org != "" {
							n += " (@" + org + ")"
						}
						note("note: " + n)
					}
				}
			}
			return rows
		},
		countFn: func() string {
			return overviewWidget(c, root, k, timerOff).countLabel()
		},
		onSelect: overviewSelect(c, root),
		onEnter:  overviewEnter(c, root),
		onAction: overviewAction(root),
	}
}

// overviewSelect is the detail of an Overview row, in the row's own
// organisation: an entity's ordinary detail, headed by why it needs the
// person when Needs you lists it.
func overviewSelect(c *cache, root Options) func(any, int) (detail, detailFetch) {
	return func(payload any, width int) (detail, detailFetch) {
		org := orgOfPayload(payload)
		ro, ok := root.forOrg(org)
		if !ok {
			return detail{Title: "note", Text: fmt.Sprintf(noOrgOptions, shownOrg(org), shownOrg(org))}, nil
		}
		switch p := payload.(type) {
		case sectionPR:
			id := fmt.Sprintf("%d", p.PR.ID)
			d, fetch := prDetail(c, ro, p.Repo, func(any) string { return id })(payload, width)
			return withWhy(d, needsWhy(c, root, payload)), fetch
		case issuePick:
			d, fetch := issueDetail(c, ro)(payload, width)
			return withWhy(d, needsWhy(c, root, payload)), fetch
		case CIBuild:
			return ciDetail(c, ro)(payload, width)
		case notificationNote:
			return detail{Title: "note", Text: p.Text}, nil
		case errorView:
			// The row is the error in one line; the pane has room for all
			// of it.
			return detail{Title: "Error", Text: p.err.Error()}, nil
		}
		return detail{}, nil
	}
}

// needsWhy is the Needs-you report's own reason and lines for the entity a
// payload names, or nil when Needs you does not list it. A row of a bound
// organisation's report may leave its Org empty, so the key's organisation
// stands in, as overviewWidget's does when it draws the row.
func needsWhy(c *cache, root Options, payload any) []string {
	for _, org := range overviewOrgs(root) {
		v, _, _ := c.get(overviewNeedsKey(org))
		rep, _ := v.(NotificationReport)
		for _, n := range rep.Rows {
			if n.Needs == "" {
				continue
			}
			rowOrg := org
			if n.Org != "" {
				rowOrg = n.Org
			}
			match := false
			switch p := payload.(type) {
			case sectionPR:
				match = n.PR != nil && rowOrg == p.Org && n.Repo == p.Repo && n.PR.ID == p.PR.ID
			case issuePick:
				match = n.IssueKey != "" && rowOrg == p.Org && n.IssueKey == p.Key
			}
			if match {
				return append([]string{n.Reason}, n.Why...)
			}
		}
	}
	return nil
}

// overviewEnter opens an Overview row's own screen, in the row's own
// organisation, exactly as Enter on it from any other list would.
func overviewEnter(c *cache, root Options) func(any) tea.Cmd {
	return func(payload any) tea.Cmd {
		org := orgOfPayload(payload)
		ro, ok := root.forOrg(org)
		if !ok {
			return say(fmt.Sprintf(noOrgOptions, shownOrg(org), shownOrg(org)))
		}
		switch p := payload.(type) {
		case sectionPR:
			return push(prScreen(c, ro, p.Repo, fmt.Sprintf("%d", p.PR.ID)))
		case issuePick:
			return enterIssue(c, ro)(payload)
		case CIBuild:
			return push(buildScreen(c, ro, p))
		}
		return nil
	}
}

// overviewAction is a write key on a widget's full-screen list: the
// notifications section's rule, since its rows are the same mix of
// organisations and kinds. A Rowless write is the acting organisation's; a
// write about the row is the row's organisation's, with the writes an issue
// list offers; a PR or build row has none bound here.
func overviewAction(root Options) func(string, actionContext) tea.Cmd {
	return func(name string, ctx actionContext) tea.Cmd {
		if isRowless(name) {
			return issueActionsFor(root, "")(name, ctx)
		}
		org := orgOfPayload(ctx.Row)
		ro, ok := root.forOrg(org)
		if !ok {
			return say(fmt.Sprintf(noOrgOptions, shownOrg(org), shownOrg(org)))
		}
		return issueActionsFor(ro, "")(name, ctx)
	}
}

// helpTextScreen is `?` (toggleHelp): one row, and the help beside it in the
// detail pane. Not helpScreen, which is already the name of help's "this
// screen" group. org is the screen it is opened from's, so a Rowless write
// pressed on it acts as it would have there.
func helpTextScreen(org, text string) Screen {
	return Screen{
		org:    org,
		Name:   "help",
		Title:  "Help",
		rowsFn: func() []listRow { return []listRow{{Cells: []string{"  ? or Esc closes the help"}, Style: "dim"}} },
		onSelect: func(any, int) (detail, detailFetch) {
			return detail{Title: "Help", Rows: helpRows(text)}, nil
		},
	}
}
