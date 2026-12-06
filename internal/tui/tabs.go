package tui

import tea "github.com/charmbracelet/bubbletea"

// tabState is one tab's own history, kept while another tab is on show: its
// screen stack, the marks under it, and where its cursor and focus were on the
// top screen. A tab is a browser tab -- drill into a pull request's comments on
// one, switch away, and coming back lands on those comments, on that row, in
// that pane.
//
// The ACTIVE tab's history is not here. It is m.stack, m.marks, m.list and
// m.focus, which push, pop and replace already keep, so nothing that walks the
// stack has to know tabs exist. m.tabs[m.activeTab] is stale while its tab is
// on show and is written only on the way out.
type tabState struct {
	stack         []Screen
	marks         []mark
	selected, top int
	focus         focus
}

// hasTabs reports whether there is a tab bar at all. With sections it is drawn
// at every depth, because every depth belongs to a tab.
func (m *model) hasTabs() bool {
	return len(m.opts.Sections) > 0
}

// markShown records that tab i has been on show. It grows the slice for a
// model built by hand rather than by newModel.
func (m *model) markShown(i int) {
	if len(m.shown) != len(m.opts.Sections) {
		m.shown = append(m.shown, make([]bool, len(m.opts.Sections)-len(m.shown))...)
	}
	if i >= 0 && i < len(m.shown) {
		m.shown[i] = true
	}
}

// switchSection is h and l: the previous or next tab, wrapping at either end as
// gh-dash does, from any depth. The tab left keeps its history; the tab arrived
// at gets its own back, or its dashboard when it has never been shown.
func (m *model) switchSection(delta int) tea.Cmd {
	if !m.hasTabs() || len(m.stack) == 0 {
		m.status = "h/l switch sections: there are no sections"
		return nil
	}
	n := len(m.opts.Sections)
	if len(m.tabs) != n {
		// A model built by hand rather than by newModel.
		m.tabs = make([]tabState, n)
	}
	next := ((m.activeTab+delta)%n + n) % n
	m.tabs[m.activeTab] = tabState{stack: m.stack, marks: m.marks,
		selected: m.list.Selected, top: m.list.Top, focus: m.focus}
	m.activeTab = next
	m.markShown(next)
	// The detail the cursor was resting on belongs to the tab just left. Its
	// fetch is cancelled as a cursor leaving the row cancels it, and the UI
	// stops waiting on that tab's list. throttleTries is NOT touched: a
	// switch is not a landed read and not a person pressing r, and only those
	// two give a throttled key its budget back.
	m.cancelSelect()
	m.pending = nil
	var cmd tea.Cmd
	if t := m.tabs[next]; len(t.stack) > 0 {
		m.stack, m.marks = t.stack, t.marks
		m.list.Selected, m.list.Top = t.selected, t.top
		m.focus = t.focus
		// The pane may have been hidden since this tab was left, and p is one
		// preference across every tab; focus on a pane nobody can see is the
		// defect togglePreview already refuses.
		if m.previewHidden && m.focus == focusText {
			m.focus = focusList
		}
		cmd = m.reload()
	} else {
		m.stack, m.marks = nil, nil
		cmd = m.push(dashboardScreen(m.cache, m.opts, next))
	}
	// The slot is cleared rather than left holding the stack now live in
	// m.stack: push appends to that slice, and a stale copy sharing its array
	// is a second record of the tab that would drift from the first.
	m.tabs[next] = tabState{}
	// The status line is about the screen on show, and a tab switch lands on
	// a screen whose answer may have arrived long ago -- nothing will land to
	// refresh it, so it is said here. Left alone it would go on describing
	// the previous tab: "2 rows" over a tab whose list is one error.
	v, _, ok := m.cache.get(m.listKey)
	switch _, failed := v.(error); {
	case m.onOverview():
		// No list key of its own: describe asks its loads.
		m.status = m.describe()
	case !ok:
		m.status = "loading"
	case failed:
		m.status = "read failed -- r to retry"
	default:
		m.status = m.describe()
	}
	m.sayBoardRefusal()
	return cmd
}

// onTabBottom reports whether the screen on show is the active tab's own
// first screen, its dashboard -- the one screen a timed refetch of that tab's
// section redraws under the cursor.
func (m *model) onTabBottom() bool {
	return m.hasTabs() && len(m.stack) == 1 && m.activeTab < len(m.opts.Sections) &&
		m.listKey.joined == sectionKey(m.opts.Sections[m.activeTab]).joined
}
