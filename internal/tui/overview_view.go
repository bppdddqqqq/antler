package tui

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/bppdddqqqq/antler/internal/render"
)

// The Overview's drawing (Plan 3): four framed widgets -- Needs you, My PRs,
// My issues, CI -- each a pure function of the cache, laid out 2x2 from
// overviewGridMinWidth columns and stacked below it.
//
// A widget says its own loading, emptiness and failure. The Overview's keys
// land as background keys and never raise the banner (one organisation's
// refused credential must not cover another's rows), and describe() on a
// landed Overview reads "" -- so a widget that drew nothing while it waited,
// or nothing when its read failed, would leave the person no way to tell an
// empty day from a broken one.

// widgetKind is one of the Overview's widgets, in grid order.
type widgetKind int

const (
	widgetNeeds widgetKind = iota
	widgetPRs
	widgetIssues
	widgetCI
)

var widgetTitles = map[widgetKind]string{
	widgetNeeds:  "Needs you",
	widgetPRs:    "My PRs",
	widgetIssues: "My issues",
	widgetCI:     "CI",
}

// widgetEmpty is what a widget says when every organisation landed and none
// had anything for it: a sentence, so an empty day never reads as a widget
// that failed to draw.
var widgetEmpty = map[widgetKind]string{
	widgetNeeds:  "nothing needs you",
	widgetPRs:    "no open pull requests",
	widgetIssues: "no open issues",
	widgetCI:     "no failing or running builds",
}

// overviewGridMinWidth is the terminal width from which the widgets sit 2x2.
// Below it each half would be under 55 columns, and a PR row's id, approvals,
// CI state and title no longer fit beside each other.
const overviewGridMinWidth = 110

// widget is one widget as drawn: its rows (items, headings, notes and errors),
// how many of them are items, and what its title edge and last row say.
type widget struct {
	kind       widgetKind
	title      string
	rows       []listRow
	count      int
	countStyle string
	// uncounted says the widget has no items to count: it is still loading,
	// or every organisation's read failed. See countLabel.
	uncounted bool
	footer    string
	cols      []column
}

// countLabel is what the title edge says after the title: the count, or
// nothing while there is nothing to count. A 0 beside "loading..." or beside
// an error row would claim an empty day the widget cannot vouch for.
func (w widget) countLabel() string {
	if w.uncounted {
		return ""
	}
	return strconv.Itoa(w.count)
}

// fills reports whether organisation o has what widget k reads: the seam, and
// for the work widgets the role the seam's part needs. A widget no
// organisation fills is not drawn at all, and the grid closes up.
func (k widgetKind) fills(o Options) bool {
	switch k {
	case widgetNeeds:
		return o.OverviewNeeds != nil
	case widgetPRs:
		// A code host naming no repository is drawn too, with nothing
		// read: My PRs then says what to configure (see overviewWidget),
		// where leaving it out would hide the one role the organisation
		// has that the Overview cannot read.
		return o.Code != nil && (o.OverviewWork != nil || o.NoRepos != "")
	case widgetIssues:
		return o.OverviewWork != nil && o.Issues != nil
	case widgetCI:
		// The code host too: CI lists the builds of the person's pull
		// requests and of their repositories' main branches, and without a
		// code host internal/cli reads neither -- the widget would be drawn
		// empty with nothing to say why. A code host naming no repository
		// has neither either.
		return o.OverviewWork != nil && o.CIBuilds != nil && o.Code != nil && o.NoRepos == ""
	}
	return false
}

// key is the cache key widget k reads for organisation org.
func (k widgetKind) key(org string) cacheKey {
	if k == widgetNeeds {
		return overviewNeedsKey(org)
	}
	return overviewWorkKey(org)
}

// overviewKinds is every widget some organisation fills, in grid order.
func overviewKinds(root Options) []widgetKind {
	var out []widgetKind
	for _, k := range widgetOrder {
		for _, org := range overviewOrgs(root) {
			if o, ok := root.forOrg(org); ok && k.fills(o) {
				out = append(out, k)
				break
			}
		}
	}
	return out
}

// anyCIRole reports whether some organisation the Overview reads fills the CI
// role. Without one, My PRs has no CI column: a column that can only ever be
// blank says nothing.
func anyCIRole(root Options) bool {
	for _, org := range overviewOrgs(root) {
		if o, ok := root.forOrg(org); ok && o.CIBuilds != nil {
			return true
		}
	}
	return false
}

// needsWords is the word and style a Needs-you row leads with.
var needsWords = map[string][2]string{
	"review":   {"review", "attention"},
	"reply":    {"reply", "warn"},
	"assigned": {"new", "ok"},
}

// readFailed is the row an organisation's failed read becomes: which
// organisation, and the error in one line -- wrapped into the widget's spare
// rows when drawn, and whole behind `!` and `y` (errorView).
func readFailed(org string, err error) listRow {
	who := org
	if who == "" {
		who = "this organisation"
	}
	return listRow{Cells: []string{"@" + who + ": could not be read: " + render.Line(err.Error())}, Style: "error",
		Payload: errorView{err}}
}

// noReposRow is My PRs' row for an organisation whose code host names no
// repository: what is missing, and the command that configures one, which
// internal/cli chose (Options.NoRepos). The pull-request menu says the same
// at more length, with a way to copy it.
func noReposRow(org, command string) listRow {
	text := "no repository configured: " + render.Line(command)
	if org != "" {
		text = "@" + org + ": " + text
	}
	return listRow{Cells: []string{text}, Style: "warn"}
}

// atOrg is a label cell, with " @org" when the row is another organisation's.
func atOrg(label, org string) string {
	if org == "" {
		return label
	}
	return label + " @" + org
}

// overviewWidget draws widget k from the cache: the acting organisation's
// rows, then each other organisation's in overviewOrgs' order. timerOff is
// whether the refetch timer is off, for a running build's age.
func overviewWidget(c *cache, root Options, k widgetKind, timerOff bool) widget {
	w := widget{kind: k, title: widgetTitles[k]}
	ciRole := anyCIRole(root)
	switch k {
	case widgetNeeds:
		w.cols = []column{{Name: "reason", Width: 6}, {Name: "label", MinWidth: 8}, {Name: "title"}, {Name: "age"}}
	case widgetPRs:
		w.cols = []column{{Name: "id", MinWidth: 4}, {Name: "repo"}, {Name: "approvals"}}
		if ciRole {
			w.cols = append(w.cols, column{Name: "ci"})
		}
		w.cols = append(w.cols, column{Name: "title"})
	case widgetIssues:
		w.cols = []column{{Name: "key", MinWidth: 8}, {Name: "summary"}}
	case widgetCI:
		w.cols = []column{{Name: "status"}, {Name: "id", MinWidth: 4}, {Name: "subject"}, {Name: "when", Width: 11}}
	}

	// Whether the PRs span several repositories, across every organisation:
	// a repo column repeating one slug says nothing.
	var firstRepo string
	several := false
	if k == widgetPRs {
		for _, org := range overviewOrgs(root) {
			v, _, _ := c.get(overviewWorkKey(org))
			rep, _ := v.(OverviewWork)
			for _, p := range rep.PRs {
				if firstRepo == "" {
					firstRepo = p.Repo.String()
				}
				several = several || p.Repo.String() != firstRepo
			}
		}
	}

	var errs []listRow
	// said counts the rows saying why nothing was read -- a code host naming
	// no repository -- which, like a failed read, leave nothing to count.
	said := 0
	landed, pending := false, false
	// itemStyle is the worst style of an item row of My PRs or CI, which is
	// what their count's colour says: a failed read has its own red row.
	itemStyle := ""
	item := func(style string) {
		if style == "error" || (style == "warn" && itemStyle == "") {
			itemStyle = style
		}
	}
	noFeed, noMarks := "", false
	// stale is when the most recent refresh behind rows on show failed, as
	// the footer says it, "" when none did.
	stale, staleAge := "", time.Duration(0)
	for _, org := range overviewOrgs(root) {
		o, ok := root.forOrg(org)
		if !ok || !k.fills(o) {
			continue
		}
		if k == widgetPRs && o.NoRepos != "" {
			// Nothing was asked: internal/cli leaves a code host naming no
			// repository out of the Overview's reads, since every one of
			// them lists repositories. Said, rather than drawn as "no open
			// pull requests", an empty day this widget cannot vouch for.
			w.rows = append(w.rows, noReposRow(org, o.NoRepos))
			said++
			continue
		}
		key := k.key(org)
		v, age, ok := c.get(key)
		if !ok {
			pending = true
			continue
		}
		landed = true
		if err, failed := v.(error); failed {
			// Inline with the rows, where the organisation's rows would
			// have been: the rows before it are the acting organisation's.
			w.rows = append(w.rows, readFailed(org, err))
			errs = append(errs, w.rows[len(w.rows)-1])
			continue
		}
		// Rows kept from before a refresh that failed (G-S9): drawn as
		// they were, and the footer says so.
		if _, failedAgo, kept := c.failure(key); kept && (stale == "" || failedAgo < staleAge) {
			stale, staleAge = formatAge(failedAgo), failedAgo
			if org != "" {
				stale += " (@" + org + ")"
			}
		}
		switch k {
		case widgetNeeds:
			rep, _ := v.(NotificationReport)
			for _, n := range rep.Rows {
				if n.Needs == "" {
					continue
				}
				word := needsWords[n.Needs]
				if word[0] == "" {
					word = [2]string{render.Line(n.Needs), ""}
				}
				// Said as every pane says a moment: "167h ago" here sat
				// beside a detail's "6d ago" for the same kind of thing.
				ago := when(n.Since, c.clock())
				// A bound organisation's report may leave its rows' Org
				// empty (it is that organisation's own list), so the key's
				// organisation stands in: an empty Org here would label the
				// row, and open it, as the acting organisation's.
				rowOrg := org
				if n.Org != "" {
					rowOrg = n.Org
				}
				row := listRow{Cells: []string{word[0], atOrg(render.Line(n.Label), rowOrg), render.Line(n.Title), ago}, Style: word[1]}
				switch {
				case n.PR != nil:
					row.Payload = sectionPR{Org: rowOrg, Repo: n.Repo, PR: *n.PR}
				case n.IssueKey != "":
					row.Payload = issuePick{Org: rowOrg, Key: n.IssueKey}
				}
				w.rows = append(w.rows, row)
				w.count++
			}
			if rep.NoFeed && noFeed == "" {
				noFeed = "no activity feed here: replies are not shown"
				if org != "" {
					noFeed += " (@" + org + ")"
				}
			}
			noMarks = noMarks || rep.NoMarks
		case widgetPRs:
			rep, _ := v.(OverviewWork)
			if rep.PRsErr != "" {
				w.rows = append(w.rows, readFailed(org, errors.New(rep.PRsErr)))
				errs = append(errs, w.rows[len(w.rows)-1])
				continue
			}
			for _, p := range rep.PRs {
				repo := ""
				if several {
					repo = render.Line(p.Repo.Slug())
				}
				cells := []string{atOrg(fmt.Sprintf("#%d", p.PR.ID), org), repo, render.Line(p.Approvals)}
				if ciRole {
					cells = append(cells, render.Line(p.CI))
				}
				cells = append(cells, render.Line(p.PR.Title))
				style := ""
				switch {
				case p.CI == "failed" || p.NeedsWork:
					style = "error"
				case p.CI == "running":
					style = "warn"
				}
				w.rows = append(w.rows, listRow{Cells: cells, Style: style, Payload: sectionPR{Org: org, Repo: p.Repo, PR: p.PR}})
				w.count++
				item(style)
			}
		case widgetIssues:
			rep, _ := v.(OverviewWork)
			if rep.IssuesErr != "" {
				w.rows = append(w.rows, readFailed(org, errors.New(rep.IssuesErr)))
				errs = append(errs, w.rows[len(w.rows)-1])
				continue
			}
			// A heading each time the status changes, counting the run
			// under it: the order is internal/cli's, so a status is never
			// gathered from further down the list.
			for i := 0; i < len(rep.Issues); {
				j := i
				for j < len(rep.Issues) && rep.Issues[j].Status == rep.Issues[i].Status {
					j++
				}
				w.rows = append(w.rows, listRow{Cells: []string{fmt.Sprintf("%s (%d)", render.Line(rep.Issues[i].Status), j-i)}, Style: "heading"})
				for _, is := range rep.Issues[i:j] {
					w.rows = append(w.rows, listRow{Cells: []string{atOrg(render.Line(is.Key), org), render.Line(is.Summary)},
						Payload: issuePick{Org: org, Key: is.Key}})
					w.count++
				}
				i = j
			}
		case widgetCI:
			rep, _ := v.(OverviewWork)
			if rep.BuildsErr != "" {
				w.rows = append(w.rows, readFailed(org, errors.New(rep.BuildsErr)))
				errs = append(errs, w.rows[len(w.rows)-1])
				continue
			}
			for _, b := range rep.Builds {
				// ciRows' own rule for the status and its style, so a
				// build reads the same here as on the CI tab.
				status, style := render.Line(b.Status), ""
				switch {
				case b.Build.Running:
					style = "warn"
					if timerOff {
						status = "running · " + formatAge(age)
					}
				case b.Build.Result == "failure" || b.Build.Result == "unstable":
					style = "error"
				}
				p := b.CIBuild
				p.Org = org
				w.rows = append(w.rows, listRow{
					Cells:   []string{status, atOrg("#"+strconv.Itoa(b.Build.Number), org), render.Line(b.Subject), ciWhen(b.Build, c.clock())},
					Style:   style,
					Payload: p,
				})
				w.count++
				item(style)
			}
		}
	}

	switch {
	case w.count == 0 && len(errs) == 0 && said == 0 && (!landed || pending):
		// Nothing to show yet, and something still on its way: saying
		// "nothing needs you" now would be a claim the pending read may
		// contradict.
		w.rows = []listRow{{Cells: []string{"loading..."}, Style: "dim"}}
		w.uncounted = true
	case w.count == 0 && len(errs) == 0 && said == 0:
		w.rows = []listRow{{Cells: []string{widgetEmpty[k]}, Style: "dim"}}
	case w.count == 0:
		// Only failed reads, or nothing read: nothing was counted, so no
		// count is drawn.
		w.uncounted = true
	}

	switch {
	case stale != "":
		// First: whether what is drawn is current outranks a note about
		// what it leaves out.
		w.footer = "refresh failed " + stale
	case noFeed != "":
		w.footer = noFeed
	case noMarks:
		w.footer = "no seen marks yet: every issue counts as new"
	}

	switch {
	case w.count == 0:
		w.countStyle = "dim"
	case k == widgetNeeds:
		w.countStyle = "error"
	case k == widgetPRs || k == widgetCI:
		w.countStyle = itemStyle
	}
	return w
}

// overviewWidgets is every widget the Overview draws, in grid order
// (overviewKinds), each built once.
func (m *model) overviewWidgets() []widget {
	kinds := overviewKinds(m.opts)
	timerOff := m.opts.RefetchEvery <= 0
	out := make([]widget, 0, len(kinds))
	for _, k := range kinds {
		if m.widgetBuilt != nil {
			m.widgetBuilt(k)
		}
		out = append(out, overviewWidget(m.cache, m.opts, k, timerOff))
	}
	return out
}

// rect is a widget's place on the Overview's area.
type rect struct{ x, y, w, h int }

// overviewLayout places n widgets on a width x height area: two to a grid row
// from overviewGridMinWidth, an odd last one spanning the width, and one to a
// row below it. Rows share the height, the first ones taking the remainder.
func overviewLayout(n, width, height int) []rect {
	if n <= 0 {
		return nil
	}
	perRow := 1
	if width >= overviewGridMinWidth {
		perRow = 2
	}
	rows := (n + perRow - 1) / perRow
	out := make([]rect, 0, n)
	y := 0
	for r := 0; r < rows; r++ {
		h := height / rows
		if r < height%rows {
			h++
		}
		// Never zero: a widget with no rows at all would vanish rather than
		// keep its title edge. The view cuts what does not fit.
		h = maxInt(1, h)
		first := r * perRow
		inRow := n - first
		if inRow > perRow {
			inRow = perRow
		}
		if inRow == 1 {
			out = append(out, rect{x: 0, y: y, w: width, h: h})
		} else {
			out = append(out, rect{x: 0, y: y, w: width / 2, h: h}, rect{x: width / 2, y: y, w: width - width/2, h: h})
		}
		y += h
	}
	return out
}

// overviewFocus is the widget with focus: the one Tab last moved to, or the
// first one drawn when that one is not drawn (none was chosen yet, or no
// organisation fills it any more).
func (m *model) overviewFocus(kinds []widgetKind) widgetKind {
	if len(kinds) == 0 {
		return widgetNeeds
	}
	for _, k := range kinds {
		if k == m.ov.focus {
			return k
		}
	}
	return kinds[0]
}

// widgetBody is a widget's body: bodyRows rows of inner cells, from row top.
// A footer takes the last row when there are at least two; then, if the rows
// still do not fit, the last row left says how many are below the window.
// cursor is the row marked as the list marks its selected row -- -1, the
// title, marks none -- and an unfocused widget's rows fade as an unfocused
// list's do.
func (m *model) widgetBody(wd widget, top, cursor int, focused bool, bodyRows, inner int) []string {
	if bodyRows <= 0 {
		return nil
	}
	room := bodyRows
	footer := ""
	if wd.footer != "" && bodyRows >= 2 {
		footer, room = wd.footer, room-1
	}
	top = clampInt(top, 0, maxInt(0, len(wd.rows)-1))
	rows := wd.rows[top:]
	more := 0
	if len(rows) > room {
		more = len(rows) - (room - 1)
		rows = rows[:room-1]
		// A heading counts the rows under it, so one cut off from all of
		// them says nothing: it goes below the fold with them -- unless the
		// cursor is on it, which is a row the person moved to.
		if last := len(rows) - 1; last > 0 && rows[last].Style == "heading" && rows[last].Payload == nil && top+last != cursor {
			rows, more = rows[:last], more+1
		}
	}

	cols := resolveColumns(wd.cols, cellsOf(wd.rows))
	cols = fitFlexColumn(cols, inner-rowMarkerWidth)
	out := make([]string, 0, bodyRows)
	// An organisation's failed read wraps into the rows the widget does not
	// fill, as a list's does (G-S3): "could not be read: ANTLER_HTTP_" cut at
	// the edge said nothing a person could act on. Only the spare rows, so
	// no row the cursor can reach is pushed below the window.
	spare := 0
	if more == 0 {
		spare = room - len(rows)
	}
	for i, r := range rows {
		style := m.fade(m.style(r.Style), focused)
		body := renderCells(r.Cells, cols, inner-rowMarkerWidth)
		var wrapped []string
		if spare > 0 && isErrorRow(r) {
			wrapped = panelLines(body, inner-rowMarkerWidth, 1+spare)
			spare -= len(wrapped) - 1
			body, wrapped = wrapped[0], wrapped[1:]
		}
		if top+i != cursor || inner < rowMarkerWidth {
			out = append(out, style.Render(padTo("  "+body, inner)))
		} else {
			// The list's own marker, for the list's reason: the bar is the
			// highlight and the row keeps its colour, and an unfocused
			// widget's cursor is still findable but no longer claims the eye.
			out = append(out, m.selectedRow(body, style, inner, focused))
		}
		for _, l := range wrapped {
			out = append(out, style.Render(padTo("  "+l, inner)))
		}
	}
	if more > 0 {
		out = append(out, m.fade(m.style("dim"), focused).Render(padTo(fmt.Sprintf("  +%d more", more), inner)))
	}
	for len(out) < room {
		out = append(out, padTo("", inner))
	}
	if footer != "" {
		out = append(out, m.fade(m.style("dim"), focused).Render(padTo("  "+render.Line(footer), inner)))
	}
	return out
}

// fitFlexColumn narrows the widget's free-text column -- the title, the
// summary, the subject -- so the columns after it stay on screen. An
// automatic column is as wide as its widest cell, and a long title in the
// middle of a row would otherwise push the age or the time off the edge.
func fitFlexColumn(cols []column, width int) []column {
	flex := -1
	total, shown := 0, 0
	for i, c := range cols {
		if c.Hidden {
			continue
		}
		switch c.Name {
		case "title", "summary", "subject":
			flex = i
		}
		total += c.Width
		shown++
	}
	if shown > 1 {
		total += shown - 1
	}
	if flex < 0 || total <= width {
		return cols
	}
	cols[flex].Width = maxInt(minLastColumn, cols[flex].Width-(total-width))
	return cols
}

// overviewUnopened is the line the Overview says, under its header, about the
// roles some organisation it reads fills and could not open
// (Options.Unopened) -- "cannot open: the code host, issues @public" -- and
// the reasons behind it, each named, for `!`. "" and nil when every filled
// role opened.
//
// It was silent (P4-C's ruling 22): a widget that needs an unopened role is
// not drawn, and with nothing saying why a code host that would not open
// read as a day with no pull requests. Every role is named, the wiki too,
// though no widget reads it: this is the screen a session lands on.
func (m *model) overviewUnopened() (line string, reasons error) {
	var names, whys []string
	for _, org := range overviewOrgs(m.opts) {
		o, ok := m.opts.forOrg(org)
		if !ok {
			continue
		}
		for _, sys := range systems(o) {
			why := o.Unopened[sys.role]
			if why == "" {
				continue
			}
			name := systemWord(sys.name)
			name = strings.ToLower(name[:1]) + name[1:]
			if org != "" {
				name += " @" + org
			}
			names = append(names, name)
			whys = append(whys, name+": "+why)
		}
	}
	if len(names) == 0 {
		return "", nil
	}
	return "cannot open: " + strings.Join(names, ", "), errors.New(strings.Join(whys, "\n\n"))
}

// overviewHeader is the row under the tabs: the project, the time now, and
// how old the oldest SUCCESSFUL Overview read is -- the rows are as stale as
// it. A failure is not a refresh: the header used to say "refreshed just now"
// over widgets that all said "could not be read" (G-S9). Rows kept from
// before a refresh that failed say so here too, with the key that says why.
func (m *model) overviewHeader(width int) string {
	var parts []string
	if name := render.Line(m.opts.ProjectName); name != "" {
		parts = append(parts, name)
	}
	parts = append(parts, m.cache.clock().Format("15:04"))
	var oldest time.Duration
	landed, failed := false, false
	loads := overviewLoads(m.opts)
	keys := make([]cacheKey, 0, len(loads))
	for _, l := range loads {
		keys = append(keys, l.key)
		v, age, ok := m.cache.get(l.key)
		if !ok {
			continue
		}
		if _, isErr := v.(error); isErr {
			failed = true
			continue
		}
		if !landed || age > oldest {
			oldest = age
		}
		landed = true
	}
	switch {
	case landed:
		parts = append(parts, "refreshed "+formatAge(oldest))
	case failed:
		parts = append(parts, "read failed")
	case len(loads) > 0:
		// With no reads at all nothing is on its way, and "loading" would
		// say something is for as long as the board is open.
		parts = append(parts, "loading")
	}
	head := " " + strings.Join(parts, " · ")
	if note := m.staleNote(keys...); note != "" {
		head += " · " + strings.TrimPrefix(note, "; ")
	}
	return m.style("heading").Render(padTo(render.Fit(head, width), width))
}

// overviewView is View on the Overview: the tab row, the header, the widgets
// in what height is left, the overlay and the status row -- exactly the
// terminal's shape, as every frame is.
func (m *model) overviewView() string {
	width, total := m.frameWidth(), m.frameHeight()
	overlay := m.overlayRows(width)
	rows := make([]string, 0, total)
	if m.tabRows() > 0 {
		rows = append(rows, m.tabBarRow(width))
	}
	rows = append(rows, m.overviewHeader(width))
	if line, _ := m.overviewUnopened(); line != "" {
		rows = append(rows, m.style("warn").Render(padTo(render.Fit("  "+line, width), width)))
	}
	areaH := maxInt(0, total-len(rows)-len(overlay)-1)

	kinds := overviewKinds(m.opts)
	// Built once for the frame: the widgets drawn below, and the status row's
	// question whether any of them shows an error (overviewErrorOnShow).
	built := m.overviewWidgets()
	m.ovFrame = built
	defer func() { m.ovFrame = nil }()
	area := make([]string, areaH)
	if len(kinds) == 0 {
		if areaH > 0 {
			area[0] = m.style("dim").Render(padTo("  nothing to show: this organisation fills no role the overview reads", width))
		}
	} else {
		focus := m.overviewFocus(kinds)
		for i, r := range overviewLayout(len(kinds), width, areaH) {
			wd := built[i]
			bodyRows := r.h - m.frameRows()
			// The window is clamped here as well as on each key: View cannot
			// keep what it works out, and a resize or a refetch can leave
			// the stored one off the cursor until the next key.
			cursor := m.ovCursor(wd.kind, len(wd.rows))
			top := widgetTop(wd, cursor, m.ov.top[wd.kind], bodyRows)
			body := m.widgetBody(wd, top, cursor, wd.kind == focus, bodyRows, m.frameInner(r.w))
			lines := m.framedPaneCount(wd.title, wd.countLabel(), wd.countStyle, body, r.w, r.h, wd.kind == focus)
			for j, l := range lines {
				// The layout's rects run left to right within a grid row,
				// so appending builds each row in place.
				if y := r.y + j; y < areaH {
					area[y] += l
				}
			}
		}
	}
	for _, a := range area {
		rows = append(rows, fitStyled(a, width))
	}
	rows = append(rows, overlay...)
	rows = append(rows, m.statusRow(width))
	for len(rows) < total {
		rows = append(rows, padTo("", width))
	}
	if len(rows) > total {
		rows = rows[:total]
	}
	return strings.Join(rows, "\n")
}
