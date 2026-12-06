package tui

import (
	"sort"
	"strings"

	"github.com/bppdddqqqq/antler/internal/render"
)

// The status row's keys (G-S5). They were one of a few fixed strings, cut by
// the frame wherever the row ran out -- "j/", "Esc b", "0 men", a lone "E" at
// 80 columns -- with no word of `?`, no write key anywhere, and inside a
// modal still "q quit  j/k move" while q was being typed into the yes box.
// Now every key is a keyHint that is shown whole or not at all, dropped in
// the order its keep says, with `? help` kept first of all and a modal or a
// prompt offering its own keys instead of the list's.

// keyHint is one key the status row offers: the key as a person presses it,
// what it does, and how long it survives a row too short for every hint.
type keyHint struct {
	key, does string
	keep      int
}

func (h keyHint) text() string { return h.key + " " + h.does }

// How long a hint survives a short row: the lower, the later it is dropped.
// keepAlways is never dropped by the keys' own arithmetic -- `? help` on a
// screen, the way out of a modal -- so its room is set aside before the
// breadcrumb or any other key is given any.
const (
	keepAlways  = 0
	keepError   = 1 // `! error`, just after `? help` while an error is up
	keepWrite   = 2 // a screen's main write: the key least likely to be guessed
	keepOpen    = 3
	keepBack    = 4
	keepQuit    = 5
	keepPane    = 6
	keepTab     = 7
	keepRefresh = 8
	keepMove    = 9
	keepMore    = 10 // a screen's other keys: 0 menu, a board's b/f/F, its other writes
)

// crumbLeast is the narrowest breadcrumb worth drawing: "… › Comm…".
const crumbLeast = 10

// crumbFloor is how far the breadcrumb shrinks to make room for keys before
// a key is dropped: "… › " and its last screen, whole -- the one segment that
// says what is on show, the tab being on the bar above. Past it the keys go
// first; below it, it yields only to `? help` and the status, and its last
// segment is then cut on its right.
func crumbFloor(segs []string) int {
	switch len(segs) {
	case 0:
		return 0
	case 1:
		return render.Width(segs[0])
	}
	return render.Width("… › " + segs[len(segs)-1])
}

// statusKeys is what the status row offers here, in the order it is drawn.
func (m *model) statusKeys(status string) (hints []keyHint, sep string) {
	if m.modal != nil {
		return m.modalKeys(), " · "
	}
	if m.prompt != nil {
		// A prompt takes every key, so the list's would be a lie.
		return []keyHint{{"Enter", "ok", keepAlways}, {"Esc", "cancel", keepAlways}}, "  "
	}
	add := func(key, does string, keep int) { hints = append(hints, keyHint{key, does, keep}) }
	s := m.current()
	switch {
	case m.onOverview():
		// No Esc (it is the tab's bottom screen) and Tab moves between
		// widgets rather than panes.
		add("q", "quit", keepQuit)
		add("Tab", "widget", keepPane)
		add("j/k", "move", keepMove)
		add("Enter", "open", keepOpen)
		add("h/l", "tab", keepTab)
		add("r", "refresh", keepRefresh)
	case m.onBoardColumns():
		// The arrows and Tab move across columns here, and there is no pane
		// for Tab to switch to; f and F are the board's narrowing keys. Esc
		// goes back from a board pushed onto something (the Boards picker, a
		// narrowing, a quick filter) and does nothing on a tab's own; h/l
		// only where there are tabs to switch.
		add("q", "quit", keepQuit)
		add("←/→", "column", keepPane)
		add("j/k", "card", keepMove)
		add("Enter", "open", keepOpen)
		if !m.onBoardTabBottom() {
			add("Esc", "back", keepBack)
		}
		add("b", "list", keepMore)
		add("f", "person", keepMore)
		if m.boardHasQuickFilters(s) {
			add("F", "filter", keepMore)
		}
		if m.hasTabs() {
			add("h/l", "tab", keepTab)
		}
		add("r", "refresh", keepRefresh)
	case m.onDashboard():
		add("q", "quit", keepQuit)
		add("h/l", "tab", keepTab)
		add("Enter", "open", keepOpen)
		add("0", "menu", keepMore)
		add("r", "refresh", keepRefresh)
	default:
		add("q", "quit", keepQuit)
		add("j/k", "move", keepMove)
		add("Enter", "open", keepOpen)
		// A board in the List offers the way back to its Columns, right
		// after Enter.
		if s != nil && s.jiraBoard != nil {
			add("b", "columns", keepMore)
		}
		// A board tab's own screen is the bottom of its stack, where Esc
		// does nothing, as on a dashboard, and so is the landing menu with
		// no tabs: a hint for it reads as a key that is broken.
		if !m.onBoardTabBottom() && len(m.stack) > 1 {
			add("Esc", "back", keepBack)
		}
		add("Tab", "pane", keepPane)
		if m.hasTabs() {
			add("h/l", "tab", keepTab)
		}
		add("r", "refresh", keepRefresh)
	}
	// Enter is offered only where it opens something. A screen with no
	// onEnter -- a build's own screen, the help -- answers it with nothing,
	// and a hint for a key that does nothing reads as a key that is broken.
	// The Overview handles Enter itself and has no onEnter.
	if s != nil && s.onEnter == nil && !m.onOverview() {
		hints = dropKey(hints, "Enter")
	}
	hints = append(hints, m.writeKeys()...)
	help := keyHint{"?", "help", keepAlways}
	if s != nil && s.Name == "help" {
		help.does = "close"
	}
	hints = append(hints, help)
	// `! error` leads while an error is on show somewhere other than the row
	// under the cursor, or rows on show are kept past a failed refresh (see
	// bangShown): first among the keys, and the last of them to go but
	// `? help`.
	if m.bangShown(status) {
		hints = append([]keyHint{{"!", "error", keepError}}, hints...)
	}
	return hints, "  "
}

// writeKeys is the screen's own main writes, as its constructor named them
// (Screen.writes) -- none under --read-only, where no write runs, and none the
// code host cannot carry out (hostCannot), whose key is refused when pressed.
func (m *model) writeKeys() []keyHint {
	s := m.current()
	if s == nil || m.opts.ReadOnly || m.onOverview() {
		return nil
	}
	ro, ok := m.opts.forOrg(s.org)
	if !ok {
		return nil
	}
	var out []keyHint
	for i, w := range s.writes {
		if a := actionByKey(w.key); a != nil && hostCannot(ro.Code, a.Name) != "" {
			continue
		}
		w.keep = keepMore
		if i == 0 {
			w.keep = keepWrite
		}
		out = append(out, w)
	}
	return out
}

// actionByKey is the write the table binds to key, or nil.
func actionByKey(key string) *action {
	for i := range actions {
		if actions[i].Key == key {
			return &actions[i]
		}
	}
	return nil
}

func dropKey(hints []keyHint, key string) []keyHint {
	out := hints[:0:0]
	for _, h := range hints {
		if h.key != key {
			out = append(out, h)
		}
	}
	return out
}

// modalKeys is the open modal's own keys, only those that apply in its state
// -- never the list's, which a modal does not hear.
func (m *model) modalKeys() []keyHint {
	switch md := m.modal; md.state {
	case modalPreviewing:
		return []keyHint{{"Esc", "cancel", keepAlways}}
	case modalConfirm:
		send := keyHint{"y", "send", keepAlways}
		if needsTypedYes(md.spec.Action) {
			send.key = "Enter"
		}
		request := keyHint{"r", "request", keepError}
		if md.showRequest {
			request.does = "hide request"
		}
		return []keyHint{send, {"Esc", "cancel", keepAlways}, request}
	case modalRunning:
		// The request is on the wire: Esc closes the modal, never recalls it.
		return []keyHint{{"Esc", "close", keepAlways}}
	case modalDone:
		return []keyHint{{"any key", "close", keepAlways}}
	case modalFailed:
		var out []keyHint
		if md.spec.Reedit != nil {
			out = append(out, keyHint{"e", "reopen in editor", keepWrite})
		}
		return append(out, keyHint{"y", "copy", keepOpen}, keyHint{"!", "error", keepError},
			keyHint{"any other key", "close", keepAlways})
	}
	return nil
}

// fitStatusRow lays the row out in width cells: lead, the breadcrumb, the
// status, then the keys, three spaces between each.
//
// When it does not fit, what goes first is, in order: the breadcrumb down to
// its floor ("… › Comments"), then keys whole by their keep, highest first,
// then the breadcrumb below its floor, then the status, cut with "…" -- and
// last the keys kept always, which only a row narrower than the lead and
// `? help` together loses. The status outranks the breadcrumb because "read
// failed -- r to retry" and "copied <url>" are what a person acts on, and the
// crumb is orientation they can recover; the crumb's floor outranks the keys
// because it says what is on show, which nothing else on the row does.
//
// floor is how far the breadcrumb gives way before a key does (crumbFloor),
// and 0 under a modal or a prompt: the crumb is then where the screen behind
// it is, and the keys are the only way out of what is open.
func fitStatusRow(width int, lead string, segs []string, floor int, status string, hints []keyHint, sep string) string {
	kept := make([]bool, len(hints))
	for i := range kept {
		kept[i] = true
	}
	keys := func() string {
		var out []string
		for i, h := range hints {
			if kept[i] {
				out = append(out, h.text())
			}
		}
		return strings.Join(out, sep)
	}
	compose := func(crumb, status, keys string) string {
		var parts []string
		for _, p := range []string{crumb, status, keys} {
			if p != "" {
				parts = append(parts, p)
			}
		}
		return lead + strings.Join(parts, "   ")
	}
	// The room the breadcrumb has beside the status and the keys kept.
	crumbRoom := func() int { return width - render.Width(compose("", status, keys())) - 3 }
	floor = min(floor, render.Width(strings.Join(segs, crumbSep)))
	order := make([]int, 0, len(hints))
	for i, h := range hints {
		if h.keep != keepAlways {
			order = append(order, i)
		}
	}
	// Highest keep first; among equals, the one drawn last.
	sort.SliceStable(order, func(a, b int) bool {
		if hints[order[a]].keep != hints[order[b]].keep {
			return hints[order[a]].keep > hints[order[b]].keep
		}
		return order[a] > order[b]
	})
	for _, i := range order {
		if crumbRoom() >= floor {
			break
		}
		kept[i] = false
	}
	// A crumb with no room to say anything ("… › …") is left off rather
	// than drawn: what it costs is three cells nothing reads. One shorter
	// than that whole -- "antler" -- is drawn when it fits.
	least := crumbLeast
	if floor > 0 {
		least = min(floor, crumbLeast)
	}
	crumb := ""
	if room := crumbRoom(); room >= least {
		crumb = fitCrumb(segs, room)
	}
	if row := compose(crumb, status, keys()); render.Width(row) <= width {
		return row
	}
	// The status is longer than the row can give it beside the keys that
	// are always kept: it is cut, saying so, rather than those keys -- and
	// `! error` is kept with them, since the cut is what `!` undoes. It used
	// to go with every other key here, so a late failure cut before its
	// reason at 80 columns left no way to it on the row (P6-E).
	for i, h := range hints {
		kept[i] = h.keep == keepAlways || h.key == "!"
	}
	room := width - render.Width(compose("", "", keys())) - 3
	if room < 1 {
		for i, h := range hints {
			kept[i] = h.keep == keepAlways
		}
		room = width - render.Width(compose("", "", keys())) - 3
	}
	if room < 1 {
		return compose("", "", keys())
	}
	return compose("", render.Fit(status, room), keys())
}
