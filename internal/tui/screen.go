package tui

import (
	"context"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/markup"
)

// detailLoad is one cache key a detail pane still needs, and the read that
// fills it. The read has not started: the model hands it a context when the
// cursor has rested long enough to be worth fetching, and cancels that
// context when the cursor leaves.
//
// The KEY travels with the read because the model, not the screen, is what
// knows whether that key is already being asked for. A read for a key that is
// in flight is never sent again: the detail pane's halves land separately and
// every landing reloads, so a screen that only said "here is a fetch" was
// re-sent for the half still out, once per unrelated result, on a row the
// cursor never left.
//
// Only the DETAIL fetch is cancellable. A Screen's own load runs to completion
// even when its screen is popped, because its result still warms the cache for
// a user who comes back -- cancelling it would make a bounce in and out cost
// two fetches where today it costs one. And the cancel reaches only a read
// still waiting its turn: pkg/transport lets one already sent run to
// completion, because by then the server has done the work.
type detailLoad struct {
	key cacheKey
	run func(context.Context) tea.Msg
}

// detailFetch is every read a row's detail still owes. Empty means nothing.
type detailFetch []detailLoad

// loadOne is the common case: one key, one read.
func loadOne(k cacheKey, run func(context.Context) tea.Msg) detailFetch {
	return detailFetch{{key: k, run: run}}
}

// Screen is one view in the tree.
//
// rowsFn is a FUNC, not a []listRow, and that is the load-bearing part. It is
// evaluated on every reload, so a screen constructed before its fetch landed
// fills in when the fetch lands. Computing rows once at construction leaves
// every list permanently empty on first visit, because the fetch that fills
// the cache always lands afterwards -- which is the bug this shape exists to
// prevent, recorded in CLAUDE.md as the Python TUI's rail 3.
type Screen struct {
	Name  string
	Title string
	// org is whose Options built this screen: "" for the acting
	// organisation, else an entry of Options.Orgs. See forOrg.
	org string
	// Key is the cache entry rowsFn reads. reload uses it to decide whether
	// a fetch is still owed.
	Key cacheKey
	// rowsFn renders the cache into rows. It must be cheap and must not
	// fetch: a miss is answered with a placeholder row, and load fills it.
	rowsFn func() []listRow
	// Columns is how a row's cells are laid out. Empty means the screen has
	// not been migrated: its rows carry one cell each and render verbatim.
	Columns []column
	// load is the fetch that fills Key. It is a Cmd because a Cmd runs off
	// the main loop and returns a message -- nothing off the loop may touch
	// the model, which is bubbletea's structural form of the Python rail
	// "only the main thread touches curses".
	load func() tea.Cmd
	// loads are the keys this screen reads besides Key, each with its read:
	// the Overview reads one key per seam per organisation and has no Key of
	// its own. reload asks for each one missing and not in flight, as it
	// asks for Key, and `r` drops them -- so the in-flight, 429 and refresh
	// rules hold for them without a second copy.
	loads detailFetch
	// countFn, when set, is what the list pane's title counts, for a screen
	// whose Key does not hold the thing it lists.
	countFn func() string
	// onSelect fires when the cursor lands on a row. It returns WHAT the
	// detail pane should show and whatever fetch that still needs, rather
	// than filling the pane itself: a screen closure runs while the model is
	// a value being updated, so it cannot reach the pane, and only View may
	// draw. It is handed the pane's width because a renderer that produces
	// spans has to wrap at that width itself -- see textPane.setLines.
	//
	// The fetch takes a CONTEXT because the model cancels it when the cursor
	// leaves this row. The closure must close over that context value and
	// never over *model: bubbletea passes the model by value through every
	// Update, so a closure holding a *model holds the address of whichever
	// copy built it -- live for one message and stale after.
	onSelect func(payload any, width int) (detail, detailFetch)
	// onEnter drills in. onCycle is `s`. onAction is a write key. Each
	// returns a Cmd because none of them may mutate the model: a screen that
	// wants to push returns pushMsg, one that wants to explain itself
	// returns statusMsg.
	onEnter  func(payload any) tea.Cmd
	onCycle  func() tea.Cmd
	onAction func(action string, ctx actionContext) tea.Cmd
	// previewOnly reports whether the pane beside a row is only a preview of
	// where Enter goes -- a pull request's Diff and Comments -- and so takes
	// no focus: every key that acts on the pane (c, V, y) belongs to the
	// screen Enter opens, where it knows which line or thread it is on, and
	// in the preview it would act on a summary. nil is never.
	previewOnly func(payload any) bool
	// scope and sort are what `f` needs to build an assignee picker that
	// lands somewhere sensible: the filters already in force, and the
	// ordering the list is under. Both are nil/empty on every screen that is
	// not an issue list, and `f` refuses there rather than inventing a
	// scope.
	//
	// scope is a POINTER so "this screen has no scope of its own" stays
	// distinguishable from "its scope is the zero one". A my-issues list and
	// a project list with no filters are different things, and the picker's
	// title has to say which it is looking at.
	scope *issueScope
	sort  string
	// jiraBoard is the board this screen shows, nil on every other screen.
	// It is how the model finds the board's own memory (model.jb) to apply
	// to the rows -- see boardRows.
	jiraBoard *boardSpec
	// boardAt is where this board screen's cursor last rested, by what it
	// rested on rather than by row index; see boardPlace. Per screen, not
	// per board in model.jb: the same board can be on two stacks at once,
	// each with a cursor of its own.
	boardAt *boardPlace
	// header is a row drawn between the tab row and the panes, or nil for
	// none: a board's name, sprint and filter, which belong to the whole
	// screen rather than to either pane.
	header func(width int) string
	// writes are the screen's main write keys, as the status row offers them
	// (G-S5): the first is the one it keeps longest. A key the code host
	// cannot honour, or any under --read-only, is left off when drawn.
	writes []keyHint
	// repo is the repository a pull-request list's rows are in, which a
	// forge.PullRequest row does not say -- for the command `y` copies
	// (rowCommand). nil on every other screen.
	repo *forge.RepoRef
	// hint is said after the row count every time the status line describes
	// this screen. A statusMsg alone does not last: the load a push starts
	// lands a moment later and describe() overwrites it, so an instruction
	// that is the reason the screen was opened -- "pick a branch, then C" --
	// would flash and vanish before anybody read it.
	hint string
}

// detail is what the right-hand pane shows for one row.
//
// Three shapes, because the panes have three: prose that the pane wraps, rows
// carrying a style each that the pane wraps, and lines a renderer has ALREADY
// wrapped because it also produced spans pointing at their row numbers.
// Re-wrapping that last kind would leave every span pointing at rows it does
// not own, which is a reply aimed at the wrong comment.
type detail struct {
	Title string
	// Text is prose. The pane wraps it and it has no nodes.
	Text string
	// Rows carry one style each and are wrapped by the pane.
	Rows []markup.Row
	// Lines are already wrapped, and Nodes index into them. Prewrapped says
	// so explicitly rather than being inferred from Nodes being non-empty: a
	// renderer can legitimately produce wrapped lines with nothing
	// anchorable in them (a diff file with no numbered lines), and inferring
	// would silently re-wrap exactly that case.
	Lines      []string
	Nodes      []node
	Styles     []string
	Prewrapped bool
	// keys are the cache entries this detail was drawn from, so `r` can drop
	// them and the frame can say how old the youngest is. A renderer that
	// reads no cache entry of its own (a help page, a diff) leaves it empty,
	// and then there is nothing to refresh and no age to show.
	keys []cacheKey
	// expires says those keys go stale by age rather than by the list
	// reporting a change: a pull request has no server "updated" the list
	// rows carry for its overview, so the clock is the only signal.
	expires bool
}

// applyTo puts a detail into the pane. The one place the three shapes are
// told apart, so no screen has to know which setter it wanted.
func (d detail) applyTo(p *textPane, width int) {
	p.Title = d.Title
	switch {
	case d.Prewrapped:
		p.setLines(d.Lines, d.Nodes, d.Styles)
	case d.Rows != nil:
		p.setMarkup(d.Rows, width)
	default:
		p.setText(d.Text, width)
	}
}

// actionContext is what a write key knows about where it was pressed: the row
// under the cursor, the node the detail pane is on, and the nodes a marked
// range covers.
//
// All three, because the three writes that need prose need different ones: a
// comment on a pull request needs only the row, an inline comment needs the
// node, and a ranged one needs the range. Passing the row alone is what made
// the Python version hand its screens an `app` to reach back into.
type actionContext struct {
	Row  any
	Node any
	// Range is the node refs a marked range covers, first to last in DIFF
	// order however the cursor travelled to mark it -- antler refuses an end
	// that comes before its start, and a user extending a range upwards has
	// not asked for something backwards.
	Range []any
}

// mark is where a parent screen's cursor was when the user drilled in, and
// which pane had focus. Focus is part of the position: it is one model-wide
// switch, so without it Esc handed back a list whose keys still drove the
// detail pane of the screen just left.
type mark struct {
	selected, top int
	focus         focus
}

// push drills into a screen, starting at its first row.
//
// Both halves matter. The child starts at row 0 because carrying the parent's
// index in only ever landed the cursor somewhere arbitrary -- select PR #5,
// Enter, and the clamp put you on a three-row screen's last row with a blank
// detail pane rather than on its first. The parent's position is stashed
// rather than discarded because coming back to a list where you left it is the
// whole point of a two-pane browser; pop restores it.
func (m *model) push(s Screen) tea.Cmd {
	if len(m.stack) > 0 {
		m.marks = append(m.marks, mark{m.list.Selected, m.list.Top, m.focus})
	}
	m.stack = append(m.stack, s)
	// A screen always opens on its rows; the detail pane is reached by Tab.
	m.focus = focusList
	m.list.Selected, m.list.Top = 0, 0
	// Forgotten, not cancelled, unlike pop: drilling in very often waits on
	// the SAME key the parent asked for -- a PR list's row and the PR
	// screen's overview share one -- so cancelling here would cancel the
	// fetch the new screen is about to want.
	m.pending = nil
	cmd := m.reload()
	// This screen's own status, as pop gives the parent its own (#234). It
	// used to change only when a load landed, so every menu -- which loads
	// nothing -- showed whatever the screen before it had left there.
	m.status = m.describe()
	return cmd
}

// pop returns to the parent, restoring where its cursor was.
func (m *model) pop() tea.Cmd {
	if len(m.stack) <= 1 {
		return nil
	}
	// Leaving a screen means the UI stops waiting on the detail it asked
	// for -- that is what Esc promises. The request itself carries on; a
	// bubbletea Cmd cannot be recalled, and its result is simply ignored.
	m.pending = nil
	m.stack = m.stack[:len(m.stack)-1]
	if n := len(m.marks); n > 0 {
		mk := m.marks[n-1]
		m.marks = m.marks[:n-1]
		m.list.Selected, m.list.Top = mk.selected, mk.top
		m.focus = mk.focus
		// The pane may have been hidden since the mark was made; focus on a
		// pane nobody can see is the defect togglePreview already refuses.
		if m.previewHidden && m.focus == focusText {
			m.focus = focusList
		}
	} else {
		m.list.Selected, m.list.Top = 0, 0
		m.focus = focusList
	}
	cmd := m.reload()
	// The parent's own status, not the child's: a screen's hint ("pick a
	// branch, then C") describes that screen, and left behind it points at
	// one no longer on show. pop's one caller, Esc, sets no status of its own.
	m.status = m.describe()
	m.sayBoardRefusal()
	return cmd
}

// replace swaps the top screen for another view of the same subject, which is
// what `s` does to a pull-request list.
//
// Not pop-then-push: pop would restore the parent's stashed cursor and push
// would stash a bogus one back, leaving marks describing a screen the user
// never visited.
func (m *model) replace(s Screen) tea.Cmd {
	if len(m.stack) == 0 {
		return m.push(s)
	}
	m.stack[len(m.stack)-1] = s
	m.list.Selected, m.list.Top = 0, 0
	m.focus = focusList
	m.pending = nil
	cmd := m.reload()
	m.status = m.describe()
	return cmd
}

func (m *model) current() *Screen {
	if len(m.stack) == 0 {
		return nil
	}
	return &m.stack[len(m.stack)-1]
}

// reload re-renders the top screen's rows and returns whatever fetch is still
// owed.
//
// rowsFn is called here, every time. See the type's comment: this is rail 3.
func (m *model) reload() tea.Cmd {
	s := m.current()
	if s == nil {
		return nil
	}
	m.list.Title = s.Title
	m.list.Columns = s.Columns
	m.listKey = s.Key
	if s.rowsFn != nil {
		m.list.Rows = m.boardRows(s, s.rowsFn())
	} else {
		m.list.Rows = nil
	}
	if n := len(m.list.Rows); m.list.Selected >= n {
		m.list.Selected = maxInt(0, n-1)
	}
	m.restoreBoardPlace(s)
	cmds := []tea.Cmd{m.selectCurrent(), m.armCIRedraw()}
	// Asked of the cache rather than of the rows: a screen whose rows are a
	// placeholder ("loading") has rows but no data, and one that legitimately
	// cached an empty list has data but no rows. Only the cache can tell
	// those apart, which is the same reason get reports ok separately.
	//
	// A key already in flight is not asked for twice. The dashboard is why:
	// a tab's load goes out when it is first shown, and R and the timer ask
	// for every shown tab at once, so switching to a tab whose answer has not
	// landed yet would otherwise send the same request again -- one duplicate
	// per tab a person walks through while such a burst is still arriving.
	if _, _, ok := m.cache.get(s.Key); !ok && s.load != nil {
		m.pending = &s.Key
		if !m.inflight[s.Key] {
			m.markInflight(s.Key)
			cmds = append(cmds, s.load())
		}
	}
	// The screen's other keys by the same rule. Their reads run to
	// completion like load's (see detailLoad): a screen's own data warms the
	// cache for a person who comes back, so nothing cancels it.
	for _, l := range s.loads {
		if _, _, ok := m.cache.get(l.key); ok {
			continue
		}
		if m.pending == nil {
			k := l.key
			m.pending = &k
		}
		if m.inflight[l.key] {
			continue
		}
		m.markInflight(l.key)
		run := l.run
		cmds = append(cmds, func() tea.Msg { return run(context.Background()) })
	}
	return tea.Batch(cmds...)
}

// markInflight records that a load for k has gone out and not landed. The
// loadedMsg arm clears it, whatever the result.
func (m *model) markInflight(k cacheKey) {
	if m.inflight == nil {
		// A model built by hand rather than by newModel.
		m.inflight = map[cacheKey]bool{}
	}
	m.inflight[k] = true
}

// selectCurrent fills the detail pane for whatever row the cursor is on.
//
// The screen says what to show; this puts it there. Keeping the two apart is
// what lets a renderer be a pure function of a cache entry and a width, which
// is the only reason the detail panes are testable without a terminal.
func (m *model) selectCurrent() tea.Cmd {
	m.clearStaleErr()
	// On a board drawn as Columns the cursor rests on a card, never a
	// heading, and its column's window follows it; see settleBoardCursor.
	m.settleBoardCursor()
	s := m.current()
	if s == nil || s.onSelect == nil {
		// Unconditional here: leaving a screen genuinely leaves every row on
		// it, so there is no selection left for a fetch to belong to.
		m.cancelSelect()
		m.textKeys = nil
		m.text.Title = ""
		m.text.setText("", m.textWidth())
		return nil
	}
	d, fetch := s.onSelect(m.list.current(), m.textWidth())
	// A pull request's detail has no "updated" to compare against, so it
	// expires by age. Dropping the keys and asking again is what lets the
	// ordinary miss path -- debounce, in-flight check, cancel -- do the fetch.
	// Not while the pane is hidden: that path owes no fetch (see below), so a
	// drop would only throw away a detail nobody asked to replace.
	if d.expires && !m.previewHidden && m.expireDetail(d.keys) {
		d, fetch = s.onSelect(m.list.current(), m.textWidth())
	}
	m.textKeys = d.keys
	m.showDetail(d)
	// Cancel only when the cursor has ACTUALLY moved, because selectCurrent
	// runs from reload() too and reload runs on every message that lands.
	//
	// Cancelling unconditionally would kill a fetch nobody walked away from,
	// and on the busiest pane in the tool that costs a request rather than
	// saving one: issueDetail asks for the issue and its comments as two
	// commands under one context, so whichever lands first reloads, cancels
	// its still-flying sibling and re-arms it -- three requests and an extra
	// debounce where today there are two. The pull-request and branch lists
	// amplify it, because their loads batch an identity lookup (and, on
	// branches, a PR annotation) whose results land as unrelated messages.
	//
	// The identity is the LIST KEY and the ROW INDEX, not the row payload:
	// `payload any` is not guaranteed comparable, and == on a dynamic type
	// holding a slice panics.
	if m.selectFor.list != m.listKey.joined || m.selectFor.row != m.list.Selected {
		m.cancelSelect()
	}
	// A hidden detail pane (#126) owes no fetch. The requests would buy a
	// detail nobody can see, spent against a host budget of a few a second,
	// and nothing is lost by not sending them: `p` showing the pane again
	// comes back through here and asks for the row the cursor is on THEN.
	// Placed after the cancel above, so a cursor leaving a row while the pane
	// is hidden still stops what was queued for it.
	//
	// A board drawn as Columns owes none for the same reason: it has no
	// detail pane, and a card's CI is never read per card (decision 16).
	if m.previewHidden || m.onBoardColumns() {
		m.pendingSelect = nil
		return nil
	}
	// What is already being asked for is not owed again. This is what makes
	// a reload on the same row free: the half of a pair still out, or a whole
	// fetch an unrelated result landed in the middle of, is in flight rather
	// than missing.
	fetch = m.notInFlight(fetch)
	if len(fetch) == 0 {
		m.pendingSelect = nil
		return nil
	}
	// Held back until the cursor rests. What is already cached has just been
	// drawn; this is only the FETCH, so a debounce costs nothing on a row
	// whose detail is already in hand and saves a request per row on every
	// row that is merely scrolled past.
	m.selectGen++
	m.pendingSelect = fetch
	gen := m.selectGen
	wait := selectDebounce
	if m.opts.selectDebounce != 0 {
		wait = m.opts.selectDebounce
	}
	return tea.Tick(wait, func(time.Time) tea.Msg {
		return selectSettledMsg{gen: gen}
	})
}

// showDetail puts d in the detail pane, unless the pane already shows exactly
// d for the row the cursor is on.
//
// That exception is the pane's scroll, node, range and search. selectCurrent
// runs after every movement key and on every result that lands, and applying
// a detail starts the pane again from its top -- so before this, j, G and
// Ctrl-D in the pane, a node move on the Diff, V and / all moved the pane and
// were put back in the same Update. Re-applying an IDENTICAL detail is a
// no-op instead, which is what makes those keys stick.
//
// Different content still starts at the top, even on the same row: the pane's
// row numbers -- Top, a node, a match -- are positions in the old lines, and a
// node carried into new ones could aim a reply at the wrong comment. The ROW
// is checked as well as the content, so another row whose detail happens to
// render the same is still new to the person moving onto it.
func (m *model) showDetail(d detail) {
	var next textPane
	d.applyTo(&next, m.textWidth())
	sameRow := m.textFor.list == m.listKey.joined && m.textFor.row == m.list.Selected
	m.textFor.list, m.textFor.row = m.listKey.joined, m.list.Selected
	if sameRow && m.text.sameContent(&next) {
		return
	}
	m.text = next
}

// notInFlight is fetch without the keys a read is already out for.
func (m *model) notInFlight(fetch detailFetch) detailFetch {
	var out detailFetch
	for _, l := range fetch {
		if !m.inflight[l.key] {
			out = append(out, l)
		}
	}
	return out
}

// cancelSelect stops the detail fetch the cursor has moved off.
//
// It is only ever the DETAIL fetch; see detailFetch for why a screen's own
// load is left alone.
func (m *model) cancelSelect() {
	if m.selectCancel != nil {
		m.selectCancel()
		m.selectCancel, m.selectCtx = nil, nil
	}
}

// textWidth is the detail pane's usable width. The two panes split the
// terminal down the middle, as they did under curses -- unless `p` has hidden
// the detail pane (#126), when it has no width at all. Zero is the answer
// every renderer already copes with, because it is what they are handed
// before the first WindowSizeMsg arrives.
func (m *model) textWidth() int {
	if m.width <= 0 || m.previewHidden {
		return 0
	}
	return m.width - m.width/2
}
