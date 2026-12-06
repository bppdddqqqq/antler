package tui

import (
	"fmt"
	"github.com/bppdddqqqq/antler/pkg/tracker"
	"os/exec"
	"runtime"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

// The keys that act on what is already on screen rather than on a server:
// search, yank, open in a browser, mark a range, roll a list up by assignee.

// searchMsg is a query coming back from the prompt.
type searchMsg struct{ query string }

// applySearch stores a query as the active search and jumps to it.
//
// An empty query cancels rather than becoming the active search: "" is in
// every row, so treating it as a real query would silently turn `/` followed
// by Enter into "select the next row", which is not a search matching
// anything.
func (m *model) applySearch(query string) {
	if query == "" {
		m.status = "search cancelled"
		return
	}
	m.searchQuery = query
	if m.searchingPane() {
		rows := m.text.find(query, m.listHeight())
		if len(rows) == 0 {
			m.status = fmt.Sprintf("no match for %q in this pane", query)
			return
		}
		m.status = fmt.Sprintf("%d match%s for %q", len(rows), plural(len(rows)), query)
		return
	}
	m.jumpToMatch(1)
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "es"
}

// searchingPane is whether `/` targets the detail pane instead of the list.
//
// Resolved by focus, the same way `c` picks between commenting on the pull
// request, replying to a thread and anchoring to a diff line: the pane you are
// looking at is the one you mean to search.
func (m *model) searchingPane() bool {
	return m.focus == focusText && len(m.text.Lines) > 0
}

// searchStep is `n` and `N`.
func (m *model) searchStep(direction int) {
	if m.searchQuery == "" {
		m.status = "no active search -- press / first"
		return
	}
	if m.searchingPane() {
		if _, ok := m.text.nextMatch(direction, m.listHeight()); !ok {
			m.status = fmt.Sprintf("no match for %q in this pane", m.searchQuery)
		}
		return
	}
	m.jumpToMatch(direction)
}

// jumpToMatch moves the list selection to the next or previous matching row.
//
// It matches list labels only -- the detail pane's text is a separate search,
// picked by focus. It wraps at both ends and always starts one step past the
// current row, so a match on the current row does not count as "found" until
// every other row has been tried: that is what makes n and N cycle through
// repeated matches rather than sticking on the first.
func (m *model) jumpToMatch(direction int) {
	total := len(m.list.Rows)
	if total == 0 {
		m.status = fmt.Sprintf("no match for %q", m.searchQuery)
		return
	}
	needle := strings.ToLower(m.searchQuery)
	for step := 1; step <= total; step++ {
		i := ((m.list.Selected+direction*step)%total + total) % total
		if strings.Contains(strings.ToLower(m.list.Rows[i].text()), needle) {
			m.list.Selected = i
			m.list.Top = clampScroll(i, m.list.Top, m.listHeight(), total)
			m.status = "/" + m.searchQuery
			return
		}
	}
	m.status = fmt.Sprintf("no match for %q", m.searchQuery)
}

// yank is `y`: the marked range if one is showing, else the command the
// status line is handing over, else the error on show, else the antler command
// that reads the row -- which is what the help has always said `y` copies.
//
// The range wins because it is the more specific thing the user is pointing
// at: they marked those lines, and the status line is whatever happened to be
// said last. A command the status line hands over -- a write key's hint, the
// one a "no repository" screen puts there on Enter -- was asked for more
// recently than the row was pointed at.
func (m *model) yank() tea.Cmd {
	if _, _, ok := m.visibleRange(); ok {
		n := len(m.text.rangeNodeIndices())
		unit := "lines"
		if n == 1 {
			unit = "line"
		}
		return m.copy(m.text.rangeText(), fmt.Sprintf("copied %d %s", n, unit))
	}
	text := m.status
	// Either hint wraps the runnable command in its own wording -- strip it,
	// or `y` copies an unpasteable "no write here:  antler pr approve ..."
	// verbatim instead of the command inside it. Derived from the same
	// constants the hints are built from, so the two cannot drift.
	for _, tpl := range []string{writeHint, readOnlyHint, readHint} {
		prefix, suffix := hintParts(tpl)
		if prefix != "" && strings.Contains(text, prefix) {
			text = strings.SplitN(text, prefix, 2)[1]
			if suffix != "" {
				text = strings.SplitN(text, suffix, 2)[0]
			}
			return m.copy(strings.TrimSpace(text), "copied: "+strings.TrimSpace(text))
		}
	}
	// An error on show is what a person means to copy -- into a ticket, a
	// chat -- and the status line beside it says only "read failed" (G-S3).
	// All of it, every line; a hint, said more recently, wins above.
	if err := m.errorOnShow(); err != nil {
		return m.copy(err.Error(), "copied the error")
	}
	// A command the status line is showing as it is -- the configuration
	// command a screen with nothing to list puts there on Enter.
	if strings.HasPrefix(text, "antler ") {
		return m.copy(text, "copied: "+text)
	}
	// The row's own command. This used to copy the status line whatever it
	// said, so `y` on a list copied "12 rows, just now" while the help
	// promised the antler command.
	cmd, refused := m.rowCommand()
	if refused {
		return nil
	}
	if cmd == "" {
		m.status = "nothing to copy here -- y copies a row's antler command"
		return nil
	}
	return m.copy(cmd, "copied: "+cmd)
}

// rowCommand is the antler command that reads what the cursor is on, as a
// person would type it in this clone: the row's own repository, and --for
// where the row is another organisation's (withFor, as every handed-over
// command does). "" for a row no command reads; refused when the row's
// organisation is one this TUI holds nothing for, which says so on the
// status line, as urlForCurrentRow does.
func (m *model) rowCommand() (cmd string, refused bool) {
	ro, ok := m.rowOptions()
	if !ok {
		m.refuseRow()
		return "", true
	}
	pr := func(sub string, id int64, repo forge.RepoRef) string {
		if sub != "" {
			sub += " "
		}
		return fmt.Sprintf("antler pr %s%d --repo %s", sub, id, repo.String())
	}
	switch v := m.list.current().(type) {
	case forge.PullRequest:
		if s := m.current(); s != nil && s.repo != nil {
			cmd = pr("", v.ID, *s.repo)
		}
	case sectionPR:
		cmd = pr("", v.PR.ID, v.Repo)
	case issuePick:
		cmd = "antler issue " + v.Key
	case pagePick:
		cmd = "antler page " + v.ID
		if v.Space != "" {
			cmd += " --space " + v.Space
		}
	case menuRow:
		// A pull request's own screen: each row is one of its reads.
		id, ok := m.menuPRID(v)
		n, err := strconv.ParseInt(id, 10, 64)
		if !ok || err != nil {
			break
		}
		switch v.go_ {
		case "overview":
			cmd = pr("", n, v.repo)
		case "diff", "comments", "activity":
			cmd = pr(v.go_, n, v.repo)
		}
	}
	if cmd == "" {
		return "", false
	}
	return withFor(cmd, handOverFor(ro)), false
}

// yankURL is `Y` -- gh-dash's copy-the-URL, beside `y`'s copy-the-command.
//
// It copies what `o` would OPEN, from the one function that answers that
// question, so the two cannot come to disagree about which row's URL this is
// -- and a row that matches no shape says so rather than copying something
// plausible.
func (m *model) yankURL() tea.Cmd {
	url, refused := m.urlForCurrentRow()
	if refused {
		return nil
	}
	if url == "" {
		m.status = "nothing to copy here"
		return nil
	}
	return m.copy(url, "copied "+url)
}

// yankID is `i`: the row's bare identifier -- a pull request's number, an
// issue's key, a page's id -- for pasting into a commit message, a chat or
// another `antler` command, where the URL `Y` copies is the wrong shape.
func (m *model) yankID() tea.Cmd {
	id := m.idForCurrentRow()
	if id == "" {
		m.status = "nothing to copy here"
		return nil
	}
	return m.copy(id, "copied "+id)
}

// idForCurrentRow answers for the same rows urlForCurrentRow does, and in the
// same order, so `i` and `Y` cannot disagree about which entity a row is.
// They can differ on whether to answer: on a pull request's own menu `i` has
// the id from the screen title, while `Y` needs the cached detail to know the
// URL, and says "nothing to copy" until it lands.
func (m *model) idForCurrentRow() string {
	switch v := m.list.current().(type) {
	case forge.PullRequest:
		return strconv.FormatInt(v.ID, 10)
	case sectionPR:
		return strconv.FormatInt(v.PR.ID, 10)
	case issuePick:
		return v.Key
	case pagePick:
		return v.ID
	case menuRow:
		id, _ := m.menuPRID(v)
		return id
	}
	return ""
}

// menuPRID is the pull request a pull request's own screen was opened on. Its
// rows name none, so the id is read off the screen title, which the screen
// that pushed it built as "<repo> #<id>".
func (m *model) menuPRID(v menuRow) (string, bool) {
	s := m.current()
	if s == nil || !strings.HasPrefix(s.Title, v.repo.String()+" #") {
		return "", false
	}
	return strings.TrimPrefix(s.Title, v.repo.String()+" #"), true
}

// hintParts splits a hint template around its %s, so yank can strip whatever
// wording the hint puts either side of the command.
func hintParts(tpl string) (prefix, suffix string) {
	i := strings.Index(tpl, "%s")
	if i < 0 {
		return "", ""
	}
	return tpl[:i], tpl[i+2:]
}

// copy hands text to the clipboard (clipboard.go), reporting okHint and what
// carried it, and returns what an OSC 52 copy needs to let go of the frame.
//
// A copy that fails must not take the whole TUI down, so a failure is a
// status line and nothing more -- though with the terminal as the last
// resort, only a seam can fail one now. The hint is the caller's because a
// copied range must not echo its own text into a one-row status bar: it
// would show the first line and silently swallow the rest.
func (m *model) copy(text, okHint string) tea.Cmd {
	fn := m.opts.copyFn
	if fn == nil {
		fn = systemClipboard().copy
	}
	via, err := fn(text)
	if err != nil {
		m.status = "could not reach the clipboard"
		return nil
	}
	m.status = okHint + " (via " + via + ")"
	if via == viaTerminal {
		return m.sendOSC52(text)
	}
	return nil
}

// openInBrowser opens the current row's counterpart on the real server,
// read-only.
//
// Guessing wrong here would send the browser to the wrong ticket, pull request
// or page, so a row that matches none of the shapes says so rather than
// opening anything.
func (m *model) openInBrowser() {
	url, refused := m.urlForCurrentRow()
	if refused {
		return
	}
	if url == "" {
		m.status = "nothing to open here"
		return
	}
	fn := m.opts.openFn
	if fn == nil {
		fn = openURL
	}
	if err := fn(url); err != nil {
		m.status = "could not open a browser"
		return
	}
	m.status = "opened " + url
}

// urlForCurrentRow is what `o` would open, or "".
//
// A pull request carries its own URL, built by the adapter that knows its
// server's shape -- so this asks the model rather than assembling one, and
// reads correctly against a GitLab source for free. The other two are handed
// in by the caller, because which host answers is pkg/config's question.
//
// The issue and page URLs are the ROW's organisation's: another
// organisation's PROJ-1 is not the acting one's, and the acting host's URL
// for it would open a different ticket. A row whose organisation this TUI
// holds nothing for answers "" with the noOrgOptions refusal on the status
// line (ruling 19); refused reports that, so a caller does not overwrite it.
func (m *model) urlForCurrentRow() (url string, refused bool) {
	ro, ok := m.rowOptions()
	if !ok {
		m.refuseRow()
		return "", true
	}
	switch v := m.list.current().(type) {
	case forge.PullRequest:
		return v.URL, false
	case sectionPR:
		return v.PR.URL, false
	case issuePick:
		if ro.URLForIssue == nil {
			return "", false
		}
		return ro.URLForIssue(v.Key), false
	case pagePick:
		if ro.URLForPage == nil {
			return "", false
		}
		return ro.URLForPage(v.Space, v.ID), false
	case menuRow:
		// A pull request's own screens: the row names no pull request, but
		// the screen was opened on one and its detail is cached.
		if id, ok := m.menuPRID(v); ok {
			if pr, _, ok := m.cache.get(prKey(ro.Org, v.repo, id)); ok {
				if p, _ := pr.(*forge.PullRequest); p != nil {
					return p.URL, false
				}
			}
		}
	}
	return "", false
}

func openURL(url string) error {
	if runtime.GOOS == "darwin" {
		return exec.Command("open", url).Run()
	}
	return exec.Command("xdg-open", url).Run()
}

// openDiff is `d` -- gh-dash's key for a pull request's diff.
//
// It opens the Diff the screen is ALREADY offering, by handing that row's
// payload to the screen's own onEnter: the same path Enter takes, so there is
// no second answer to "which pull request is this" and no second place that
// knows how to build a diff screen. A screen with no Diff row says so; giving
// `d` a repo and an id of its own would be the model guessing at what the
// screen owns.
func (m *model) openDiff() tea.Cmd {
	s := m.current()
	if s == nil || s.onEnter == nil {
		m.status = "d: nothing to open here"
		return nil
	}
	for _, row := range m.list.Rows {
		if r, ok := row.Payload.(menuRow); ok && r.go_ == "diff" {
			return s.onEnter(row.Payload)
		}
	}
	m.status = "d: no Diff on this screen -- open a pull request, or go back to its menu"
	return nil
}

// visibleRange is the pane's marked range, but only while it is actually on
// screen: the pane highlights a range for the focused pane only, so one left
// behind by a Tab is invisible.
func (m *model) visibleRange() (first, end int, ok bool) {
	if m.focus != focusText {
		return 0, 0, false
	}
	return m.text.rangeRows()
}

// toggleRange is `V` -- mark a span of diff lines, or clear the marked one.
//
// Three refusals, each with a reason. The list declining is not a gap: a range
// is a pane concept and there is nothing over there to anchor to. It is scoped
// to the diff because only a diff line's node carries the source text `y`
// copies -- a comment thread's node carries an id, so ranging there would
// highlight rows and then yank an empty string, which reads as working while
// doing nothing. And a pane with no nodes yet has nothing to mark.
func (m *model) toggleRange() {
	if m.focus != focusText {
		m.status = "V: a range is a pane thing -- Tab into the diff first"
		return
	}
	if s := m.current(); s == nil || s.Name != "diff" {
		m.status = "V: ranges are for diff lines"
		return
	}
	if !m.text.hasNodes() {
		m.status = "V: no diff lines to range over here"
		return
	}
	if m.text.toggleRange() {
		m.status = "range started -- j/k extend, y copies, Esc clears"
		return
	}
	m.status = "range cleared"
}

// pickAssignee is `f` -- roll the issues on screen up into the people they
// belong to.
//
// Only the fetched page is known, which the picker's own title says: a picker
// that silently omitted a colleague would be worse than one that admits its
// scope.
func (m *model) pickAssignee() tea.Cmd {
	s := m.current()
	if s != nil && s.jiraBoard != nil && !m.onOverview() {
		return m.pickBoardAssignee(s)
	}
	if s == nil || !isIssueList(s.Name) {
		m.status = "f: pick an assignee from an issue list"
		return nil
	}
	var issues []tracker.Issue
	if v, _, ok := m.cache.get(s.Key); ok {
		issues, _ = v.([]tracker.Issue)
	}
	if len(assigneeRows(issues)) == 0 {
		m.status = "f: nobody to pick from yet -- wait for the issues to land"
		return nil
	}
	// A screen with no scope of its own falls back to the configured project
	// so the destination still fetches correctly -- but its TITLE says the
	// scope is only the fetched page, because claiming a project this list
	// never had would be a lie about what you are looking at.
	// The list's own organisation's: the picker it pushes reads that
	// organisation's tracker, and the fallback project is that
	// organisation's, never the acting one's (ruling 19).
	ro, ok := m.rowOptions()
	if !ok {
		m.refuseRow()
		return nil
	}
	scope, title := issueScope{Project: ro.JiraProject}, "Assignees · fetched page"
	sortName := defaultJiraSort(ro)
	if s.scope != nil {
		scope, title = *s.scope, ""
		if s.sort != "" {
			sortName = s.sort
		}
	}
	return push(assigneesScreen(m.cache, ro, scope, sortName, issues, title))
}

// isIssueList is the screens whose rows are issues, and which `f` can
// therefore roll up.
//
// One rule rather than a carve-out per screen: on my issues it rolls up to a
// single person, which is useless but not wrong, and a rule with an exception
// in it is worse than one that is occasionally pointless.
func isIssueList(name string) bool {
	switch name {
	case "issues", "my-issues", "jql":
		return true
	}
	return false
}
