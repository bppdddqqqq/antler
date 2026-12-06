package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/wiki"
)

// The dashboard (#122): the screen antler tui lands on, one tab per section of
// Options.Sections, the active section's rows in the list pane.
//
// It layers on the tree rather than replacing it (D1). It is an ordinary
// Screen at the bottom of the stack, Enter on a row pushes the same screens a
// menu reaches, and 0/1/2/3 still open the menus -- on top of the dashboard,
// so Esc comes back to it.
//
// Switching sections is onCycle generalised, which is what the issue asked
// for: `h`/`l` REPLACE the dashboard with the same screen on the next section,
// so each section caches under its own key and switching back to one already
// fetched costs nothing. Which section is showing lives on the Screen rather
// than on the model. The stack already remembers the screen a person drilled
// in from, so a pop comes back to the right tab for free -- a model field
// would be a second copy of that fact, and the two could disagree after a pop.
// The model holds no dashboard state at all: the sections are Options', and
// the counts are the cache's.

// DroppedSection is a derived tab that is not on this dashboard,
// and the sentence explaining why -- internal/cli's planSections builds both,
// and this package only draws them.
type DroppedSection struct {
	Title string
	Note  string
}

// sectionPR is a pull-request row on a dashboard section. A section may cover
// several repositories and forge.PullRequest does not say which one it came
// from, so the row carries it: Enter, `o`, `y` and the write hints all need
// the repository, and guessing it from Options.Repo would name the wrong one.
type sectionPR struct {
	// Org is set only on a notifications row, where rows of several
	// organisations share one screen; everywhere else the screen's own org
	// says whose the row is.
	Org  string
	Repo forge.RepoRef
	PR   forge.PullRequest
}

// sectionKey is where a section's rows are cached. Tabs may now share a title
// (automatic tabs are named after what they read), so the title alone would
// have two tabs overwrite each other's rows; the organisation and a signature
// of what the section reads are in the key too. The role stays the SECOND
// segment so a PR write can sweep every code section's list without touching
// an issue section's (see invalidate, in write.go).
func sectionKey(s config.Section) cacheKey {
	return key("section", string(s.Role), s.From, s.Title, sectionSig(s))
}

// sectionSig is what a section reads, as text: two sections with the same
// title but a different limit or filter must not share a cache entry. %+v of
// the role blocks is stable because they hold only scalars and slices. A
// board tab is titled by the board's name, which two boards may share, so its
// id is part of what it reads.
func sectionSig(s config.Section) string {
	return fmt.Sprintf("%d|%+v|%+v|%+v|%d", s.Limit, s.Issues, s.Code, s.Wiki, s.JiraBoard)
}

// dashboardScreen is the dashboard showing section i.
//
// Every closure on it runs with the section's OWN organisation's Options: a
// section naming `from` reads, opens and writes through that organisation,
// and the screen remembers it in org so the model's row actions do too. The
// tab bar is the root's (the board is one board), so opts -- the root -- is
// what is passed in and sectionOptions picks the section's from it.
func dashboardScreen(c *cache, root Options, i int) Screen {
	s := root.Sections[i]
	if s.Role == roleOverview {
		return overviewScreen(c, root)
	}
	k := sectionKey(s)
	opts, ok := sectionOptions(root, s)
	if !ok {
		// internal/cli never hands over a board whose `from` has no entry
		// in Orgs, so this is defence: the tab says why it is empty, and
		// org names the section's organisation so rowOptions refuses its
		// rows rather than answering them for the root.
		return Screen{
			org:    s.From,
			Name:   "dashboard",
			Title:  s.Title,
			Key:    k,
			load:   sectionLoad(c, root, i),
			rowsFn: func() []listRow { return cachedRows(c, k, func(any) []listRow { return nil }) },
		}
	}
	if s.Role == RoleJiraBoard {
		return jiraBoardScreen(c, opts, boardSpecOf(s))
	}
	scr := Screen{
		org:   opts.Org,
		Name:  "dashboard",
		Title: s.Title,
		Key:   k,
		load:  sectionLoad(c, root, i),
	}
	switch s.Role {
	case config.RoleCode:
		scr.Columns = sectionPRColumns
		scr.rowsFn = func() []listRow {
			return cachedRows(c, k, func(v any) []listRow {
				prs, _ := v.([]sectionPR)
				me, _ := meFromCache(c, opts.Org)
				return sectionPRRows(prs, me)
			})
		}
		scr.onSelect = func(payload any, width int) (detail, detailFetch) {
			p, ok := payload.(sectionPR)
			if !ok {
				return detail{}, nil
			}
			id := fmt.Sprintf("%d", p.PR.ID)
			return prDetail(c, opts, p.Repo, func(any) string { return id })(payload, width)
		}
		scr.onEnter = func(payload any) tea.Cmd {
			p, ok := payload.(sectionPR)
			if !ok {
				return nil
			}
			return push(prScreen(c, opts, p.Repo, fmt.Sprintf("%d", p.PR.ID)))
		}
		// A section can cover several repositories, so the branches C opens
		// are the row's own repository's -- guessing from Options.Repo would
		// name the wrong one -- and with no row there is none to take.
		scr.onAction = func(name string, ctx actionContext) tea.Cmd {
			if name != "create" {
				return nil
			}
			p, ok := ctx.Row.(sectionPR)
			if !ok {
				return say("no pull request here to take the repository from -- open the repository's branches instead")
			}
			return pickBranchToCreate(c, opts, p.Repo)
		}
	case config.RoleIssues:
		scr.Columns = issueColumns
		scr.writes = []keyHint{{key: "a", does: "assign me"}}
		scr.rowsFn = issueRowsFrom(c, k, "")
		scr.onSelect = issueDetail(c, opts)
		scr.onEnter = enterIssue(c, opts)
		// The same writes an issue list offers, and for the same reason the
		// lists share one function: an issue-level write must not look
		// different depending on which list it was pressed on.
		scr.onAction = issueActionsFor(opts, "")
	case config.RoleWiki:
		scr.Columns = pageColumns
		scr.rowsFn = func() []listRow {
			return cachedRows(c, k, func(v any) []listRow {
				pages, _ := v.([]wiki.Page)
				return pageRows(pages)
			})
		}
		scr.onSelect = pageDetail(c, opts)
		scr.onEnter = enterPage(c, opts)
	case config.RoleNotifications:
		scr.Columns = notificationColumns
		scr.rowsFn = func() []listRow {
			return cachedRows(c, k, func(v any) []listRow {
				rep, _ := v.(NotificationReport)
				return notificationRows(rep)
			})
		}
		scr.onSelect = notificationDetail(c, opts, k)
		scr.onEnter = enterNotification(c, opts)
		// An issue row takes the writes an issue list offers, and a pull
		// request row the ones a code section's does -- which is none bound
		// here, the same as there. See notifications.go. A write about the
		// row is the ROW's organisation's: an assign on another
		// organisation's #7 must be stamped with it, never with the acting
		// one, whose tracker may have a #7 of its own. A Rowless write (I)
		// names no row, so it takes the screen's organisation, which here is
		// the acting one -- the organisation this run acts as, which is the
		// primary unless --for narrowed it (D3). On a `from` tab the screen's
		// is the `from` one.
		scr.onAction = func(name string, ctx actionContext) tea.Cmd {
			if isRowless(name) {
				return issueActionsFor(opts, "")(name, ctx)
			}
			org := orgOfPayload(ctx.Row)
			ro, ok := opts.forOrg(org)
			if !ok {
				return say(fmt.Sprintf(noOrgOptions, shownOrg(org), shownOrg(org)))
			}
			return issueActionsFor(ro, "")(name, ctx)
		}
	case config.RoleCI:
		// Read-only: no onAction, so a write key hands over nothing. The
		// detail pane is the build, and Enter opens it on a screen of its
		// own -- as from the Overview's CI widget, so Enter means one thing.
		// Whether the timer is off is read once here: it is fixed for the
		// run, and a closure must not reach back into the model for it.
		timerOff := opts.RefetchEvery <= 0
		scr.Columns = ciColumns
		scr.rowsFn = func() []listRow {
			return cachedRows(c, k, func(v any) []listRow {
				builds, _ := v.([]CIBuild)
				return ciRows(c, k, builds, timerOff)
			})
		}
		scr.onSelect = ciDetail(c, opts)
		scr.onEnter = func(payload any) tea.Cmd {
			b, ok := payload.(CIBuild)
			if !ok {
				return nil
			}
			return push(buildScreen(c, opts, b))
		}
	}
	return scr
}

// sectionPRColumns is prColumns with the repository added, because a section
// may cover several. It is automatic, so a section covering one repository --
// whose rows leave it empty -- does not spend a column saying so.
var sectionPRColumns = []column{
	{Name: "id", MinWidth: 6},
	{Name: "repo"},
	{Name: "state", Width: 8},
	{Name: "badge"},
	{Name: "title"},
}

// sectionPRRows is prRows with each row's repository, named only when the
// section spans more than one: a column repeating the same slug on every row
// says nothing.
func sectionPRRows(prs []sectionPR, me string) []listRow {
	if len(prs) == 0 {
		return []listRow{{Cells: []string{"  no pull requests"}, Style: "dim"}}
	}
	several := false
	for _, p := range prs {
		several = several || p.Repo != prs[0].Repo
	}
	out := make([]listRow, 0, len(prs))
	for _, p := range prs {
		text, styleN := badge(p.PR, me)
		state := p.PR.State
		if p.PR.Draft {
			state = "draft"
		}
		repo := ""
		if several {
			repo = p.Repo.Slug()
		}
		out = append(out, listRow{
			Cells:   []string{fmt.Sprintf("#%d", p.PR.ID), repo, state, text, p.PR.Title},
			Payload: p,
			Style:   styleN,
		})
	}
	return out
}

// sectionLoad is the fetch that fills section i's key.
//
// Every one of the three goes through the query path the existing screens and
// the equivalent antler command already use, and none is built here:
//
//   - code: prFilter, the same forge.PRFilter `antler pr list` builds, one call
//     per repository -- PRs addresses one, which is why walking them is this
//     loop's job rather than the filter's.
//   - issues: Options.SectionIssues, handed in by internal/cli, which builds
//     the query antler mine, antler issues or antler issue query would send and puts
//     it in the form this tracker reads, as the menu's own lists'
//     IssuesQuery/MineQuery do.
//   - wiki: sectionCQL, which is the space rule the spaces list already uses
//     and Options.CQL, `antler cql`'s own bare-words rule.
//   - notifications: Options.Notifications, `antler log`'s own report, built by
//     internal/cli and handed over as rows (see notifications.go).
//
// Code sections also want the viewer's login for their badges, which prsScreen
// batches the same way and for the same reason: a failed identity costs the
// badges and nothing else.
func sectionLoad(c *cache, root Options, i int) func() tea.Cmd {
	s := root.Sections[i]
	k := sectionKey(s)
	opts, ok := sectionOptions(root, s)
	return func() tea.Cmd {
		if !ok {
			return func() tea.Msg {
				return loadedMsg{key: k, err: fmt.Errorf(noOrgSection, s.Title, shownOrg(s.From), shownOrg(s.From))}
			}
		}
		var fetch tea.Cmd
		switch s.Role {
		case config.RoleCode:
			fetch = func() tea.Msg { return loadCodeSection(opts, s, k) }
			if _, _, ok := c.get(meKeyFor(opts.Org)); !ok {
				fetch = tea.Batch(loadMe(opts), fetch)
			}
		case config.RoleIssues:
			fetch = func() tea.Msg { return loadIssueSection(opts, s, k) }
		case config.RoleWiki:
			fetch = func() tea.Msg { return loadWikiSection(opts, s, k) }
		case config.RoleNotifications:
			fetch = func() tea.Msg { return loadNotificationSection(opts, s, k) }
		case config.RoleCI:
			fetch = func() tea.Msg { return loadCISection(opts, s, k) }
		case RoleJiraBoard:
			fetch = loadJiraBoard(opts, boardSpecOf(s))
		default:
			return nil
		}
		return fetch
	}
}

func loadCodeSection(opts Options, s config.Section, k cacheKey) tea.Msg {
	if opts.Code == nil {
		return loadedMsg{key: k, err: errNoCodeHost}
	}
	repos, err := sectionRepos(opts, s)
	if err != nil {
		return loadedMsg{key: k, err: err}
	}
	f := prFilter(s)
	if f.Limit == 0 {
		f.Limit = prFetchLimit
	}
	var out []sectionPR
	var seed []seeded
	// Whether ANY repository's listing stopped at the limit: the section's
	// count is then a floor, not a total.
	more := false
	for _, r := range repos {
		// One repository failing fails the section, as it fails `antler pr
		// list`: a tab counting only the repositories that answered would
		// understate exactly when something is wrong.
		prs, cut, err := listPRs(context.Background(), opts.Code, r, f)
		if err != nil {
			return loadedMsg{key: k, err: err}
		}
		more = more || cut
		for _, pr := range prs {
			out = append(out, sectionPR{Repo: r, PR: pr})
		}
		// Each row's overview, from the answer that listed it; see prSeeds.
		seed = append(seed, prSeeds(opts.Org, r, prs)...)
	}
	return loadedMsg{key: k, value: out, seed: seed, org: opts.Org, bound: &listBound{total: -1, more: more}}
}

// sectionRepos is the repositories a code section covers: the ones it names,
// resolved by the caller the way `--repo` is, or every configured one.
func sectionRepos(opts Options, s config.Section) ([]forge.RepoRef, error) {
	if len(s.Code.Repos) == 0 {
		if len(opts.Repos) == 0 {
			msg := "no repositories are configured for the code role, so this section has nothing to list"
			if opts.NoRepos != "" {
				msg += "; add one with: " + opts.NoRepos
			}
			return nil, errors.New(msg)
		}
		return opts.Repos, nil
	}
	if opts.RepoFor == nil {
		return nil, errors.New("this build cannot resolve a section's own repositories")
	}
	out := make([]forge.RepoRef, 0, len(s.Code.Repos))
	for _, name := range s.Code.Repos {
		r, err := opts.RepoFor(name)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

func loadIssueSection(opts Options, s config.Section, k cacheKey) tea.Msg {
	if opts.Issues == nil || opts.SectionIssues == nil {
		return loadedMsg{key: k, err: errNoJira}
	}
	q, err := opts.SectionIssues(s)
	if err != nil {
		return loadedMsg{key: k, err: err}
	}
	limit := s.Limit
	if limit == 0 {
		limit = jiraSearchLimit
	}
	issues, total, err := opts.Issues.Search(context.Background(), q, limit)
	if err != nil {
		return loadedMsg{key: k, err: err}
	}
	return loadedMsg{key: k, value: issues, org: opts.Org, bound: searchBound(len(issues), limit, total)}
}

func loadWikiSection(opts Options, s config.Section, k cacheKey) tea.Msg {
	if opts.Wiki == nil {
		return loadedMsg{key: k, err: errNoWiki}
	}
	q, err := sectionCQL(opts, s)
	if err != nil {
		return loadedMsg{key: k, err: err}
	}
	limit := s.Limit
	if limit == 0 {
		limit = wikiSearchLimit
	}
	pages, total, err := opts.Wiki.Search(context.Background(), wiki.Query{Raw: q}, limit)
	if err != nil {
		return loadedMsg{key: k, err: err}
	}
	return loadedMsg{key: k, value: pages, bound: searchBound(len(pages), limit, total)}
}

// sectionCQL is a wiki section's query. A space alone is what Enter on the
// spaces list asks for, spelled by the same spaceCQL; a cql alone goes through
// Options.CQL exactly as a typed search does; both together narrow the space
// by the query. A section stating neither has nothing to search, and says so
// on its own tab rather than sending an empty query. config.Section.Validate
// refuses such a section at load since #175, so this is the answer for a caller
// that builds Options by hand rather than one a configured dashboard can reach.
func sectionCQL(opts Options, s config.Section) (string, error) {
	q := s.Wiki.CQL
	if q != "" && opts.CQL != nil {
		q = opts.CQL(q)
	}
	switch {
	case s.Wiki.Space != "" && q != "":
		return spaceClause(s.Wiki.Space) + " AND (" + q + ")", nil
	case s.Wiki.Space != "":
		return spaceCQL(s.Wiki.Space), nil
	case q != "":
		return q, nil
	}
	return "", fmt.Errorf("tui section %q states neither %q nor %q, so there is nothing to search",
		s.Title, "wiki.space", "wiki.cql")
}

// shownSectionLoads is the fetch of every section whose tab has been shown.
// Tabs past the first are fetched when first shown (the automatic-tabs spec's
// startup-cost rule), which replaces D3's "a count nobody asked for is not a
// count": at launch only tab 0 is read, a tab never shown reads "…", and R
// and the refetch timer ask again only for tabs a person has looked at.
//
// One tea.Batch, so each lands as its own message and a failing section costs
// its own tab and nothing else -- prsScreen's reasoning for batching the
// identity lookup, one level up. The burst is bounded by pkg/transport's
// per-host limiter, not here. A key already in the cache or already in flight
// is skipped, and the viewer's login is asked for once per organisation with
// a shown code section rather than once per section.
//
// The closures close over a copy of Options and the section, never over the
// model: this runs on a model that bubbletea is about to copy.
func (m *model) shownSectionLoads() tea.Cmd {
	root := m.opts
	var cmds []tea.Cmd
	// The viewer's login once per organisation that has a code section, and
	// each from that organisation's own code host: a login is never a key on
	// its own (#45), so a foreign section's badges need the foreign one.
	asked := map[string]bool{}
	for i, s := range root.Sections {
		if s.Role != config.RoleCode || !m.isShown(i) {
			continue
		}
		opts, ok := sectionOptions(root, s)
		if !ok || asked[opts.Org] {
			continue
		}
		asked[opts.Org] = true
		if _, _, ok := m.cache.get(meKeyFor(opts.Org)); !ok {
			cmds = append(cmds, loadMe(opts))
		}
	}
	for i, s := range root.Sections {
		k := sectionKey(s)
		if !m.isShown(i) {
			continue
		}
		if s.Role == roleOverview {
			// The Overview has no section key: its reads are its loads,
			// one per seam per organisation, by the same in-flight rule.
			for _, l := range overviewLoads(root) {
				if _, _, ok := m.cache.get(l.key); ok || m.inflight[l.key] {
					continue
				}
				m.markInflight(l.key)
				run := l.run
				cmds = append(cmds, func() tea.Msg { return run(context.Background()) })
			}
			continue
		}
		if _, _, ok := m.cache.get(k); ok || m.inflight[k] {
			continue
		}
		m.markInflight(k)
		s := s
		opts, ok := sectionOptions(root, s)
		if !ok {
			// sectionLoad's own refusal, so the sentence has one source.
			cmds = append(cmds, sectionLoad(m.cache, root, i)())
			continue
		}
		switch s.Role {
		case config.RoleCode:
			cmds = append(cmds, func() tea.Msg { return loadCodeSection(opts, s, k) })
		case config.RoleIssues:
			cmds = append(cmds, func() tea.Msg { return loadIssueSection(opts, s, k) })
		case config.RoleWiki:
			cmds = append(cmds, func() tea.Msg { return loadWikiSection(opts, s, k) })
		case config.RoleNotifications:
			cmds = append(cmds, func() tea.Msg { return loadNotificationSection(opts, s, k) })
		case config.RoleCI:
			cmds = append(cmds, func() tea.Msg { return loadCISection(opts, s, k) })
		case RoleJiraBoard:
			cmds = append(cmds, loadJiraBoard(opts, boardSpecOf(s)))
		}
	}
	return tea.Batch(cmds...)
}

// isShown reports whether tab i has ever been on show.
func (m *model) isShown(i int) bool {
	return i < len(m.shown) && m.shown[i]
}

// sectionOptions is the Options section s reads with: the root's own for a
// section with no `from`, else the bound organisation's entry. false means
// this antler tui holds none for it, which the caller says rather than
// reading the section through the root.
func sectionOptions(root Options, s config.Section) (Options, bool) {
	return root.forOrg(s.From)
}

// onDashboard reports whether a tab's dashboard is the screen on show: where
// the status line offers h/l and `?` names the dropped sections. The tab bar
// is drawn at every depth -- see hasTabs.
func (m *model) onDashboard() bool {
	s := m.current()
	return s != nil && s.Name == "dashboard" && len(m.opts.Sections) > 0
}

// tabRows is how many rows the tab bar takes: one whenever there are tabs, at
// every depth, and none on the landing menu. listHeight subtracts it, and a
// listHeight that forgot it would push the status bar off the bottom --
// TestTheFrameCheckActuallyBites plants exactly that.
func (m *model) tabRows() int {
	if m.hasTabs() {
		return 1
	}
	return 0
}

// notFetched is what a tab's count says before its first fetch has landed:
// "…", things to come. It was "--", which read as a dash, a flag or a
// count of nothing rather than as "not here yet" (G-P2).
const notFetched = "…"

// sectionCount is what a tab says about its section, and the three answers
// must not look alike: "…" is not fetched yet, "(0)" is fetched and empty,
// "(!)" is a fetch that failed. cache.get's third return is what tells the
// first from the second -- a count read off the rows would report the
// placeholder "loading..." row as one. A capped read's count says so: "(50
// of 312)" or "(50+)", never "(50)" for a list of more (countText). A count
// kept from before a refresh that failed (G-S9) says that too: "(2!)", so a
// tab behind the one on show does not pass off an old count as today's.
func sectionCount(c *cache, s config.Section) string {
	v, _, ok := c.get(sectionKey(s))
	if !ok {
		return notFetched
	}
	if _, failed := v.(error); failed {
		return "(!)"
	}
	stale := ""
	if _, _, ok := c.failure(sectionKey(s)); ok {
		stale = "!"
	}
	if n, known := entityCount(v); known {
		return "(" + countText(n, c.bound(sectionKey(s))) + stale + ")"
	}
	return "(?" + stale + ")"
}

// entityCount is how many things a cached list value holds, for the tab bar
// and the list pane's title alike, so the two cannot disagree about one
// list. It counts the value, never the rows drawn from it: an empty list's
// "no issues" line, a failed read's error line and the notifications' notes
// are rows too, and a count including them would say something is there
// when nothing is. known is false for a value it has no rule for.
func entityCount(v any) (n int, known bool) {
	switch v := v.(type) {
	case []sectionPR:
		return len(v), true
	case []tracker.Issue:
		return len(v), true
	case []tracker.Comment:
		return len(v), true
	case []wiki.Page:
		return len(v), true
	case []wiki.Space:
		return len(v), true
	case []forge.PullRequest:
		return len(v), true
	case []forge.Repo:
		return len(v), true
	case []forge.Branch:
		return len(v), true
	case []forge.Comment:
		// One row per thread; its replies are inside it.
		return len(v), true
	case *forge.Diff:
		if v == nil {
			return 0, true
		}
		return len(v.Files), true
	case NotificationReport:
		return len(v.Rows), true
	case []CIBuild:
		return len(v), true
	case JiraBoardView:
		// The cards on its columns: one in a status no column holds is not
		// on the board as drawn, and the header counts it apart.
		return v.boardCards(), true
	}
	return 0, false
}

// tabBar is the row above the panes: every section with its
// count, the active one in brackets, then which shipped sections are not here.
//
// The brackets are characters rather than only a style, so the active tab is
// readable under NO_COLOR and in a golden, both of which strip styling.
//
// A bar wider than the terminal shows a window of whole tabs that holds the
// active one, scrolled from the LEFT only as far as that needs -- cutting
// from the right would hide the tab a person just switched to -- with "‹"
// where tabs are hidden before it and "›" where they are hidden after (G-P2).
// A tab is never drawn cut: the last one used to run off the right edge
// mid-word with nothing to say more were there.
//
// The dropped note is the one #139 held until there was somewhere to put it.
// The whole sentence does not fit on a tab row, so the row names the titles and
// `?` carries the sentences.
func (m *model) tabBar(width int) string {
	bar, _, _ := m.tabBarLayout(width)
	return bar
}

// tabBarRow is the tab bar as View draws it. In colour the active tab is a
// pill -- its label in accent, reversed, with the brackets turned back into
// the spaces every other tab has -- and the rest of the row is a heading. In
// mono it is tabBar unchanged, brackets and all, since a reversed pill with
// no colour is the brackets' job done worse.
//
// The pill is cut out of the finished row rather than built into it, so the
// cutting from the left and the padding to width stay tabBar's alone: it is
// only drawn when the row as tabBar laid it out starts with the active tab's
// whole label, and a row too narrow for that falls back to the plain one.
func (m *model) tabBarRow(width int) string {
	heading := m.style("heading")
	bar, head, active := m.tabBarLayout(width)
	if !m.pal.colour || active == "" {
		return heading.Render(bar)
	}
	head, active = oneLine(head), oneLine(active)
	if !strings.HasPrefix(bar, head+active) {
		return heading.Render(bar)
	}
	pill := " " + strings.TrimSuffix(strings.TrimPrefix(active, "["), "]") + " "
	rest := bar[len(head)+len(active):]
	return heading.Render(head) + m.style("accent").Reverse(true).Render(pill) + heading.Render(rest)
}

// tabBarLayout is tabBar's arithmetic: the finished row, the part of it before
// the active tab, and the active tab's own bracketed label ("" when no tab is
// active).
func (m *model) tabBarLayout(width int) (bar, head, activeLabel string) {
	secs := m.opts.Sections
	active := m.activeTab
	tabs := make([]string, len(secs))
	for i, s := range secs {
		// Every label is made one printable line BEFORE it is measured: a
		// board's tab is titled with the board's name, which is server text,
		// and an escape in it measured as zero cells wide would leave the
		// row's arithmetic short of what padTo then draws -- cutting the
		// active tab off the right, and the pill with it.
		title := tabText(s.Title)
		// A section read from another organisation says whose it is, so a
		// list of somebody else's rows never passes for the acting one's.
		rest := ""
		if s.From != "" {
			rest += " @" + tabText(s.From)
		}
		// An Overview with nothing to count has no count, not a blank one.
		if count := m.tabCount(s); count != "" {
			rest += " " + count
		}
		if i == active {
			// The active tab is the one tab that is never dropped, so it is
			// the one that must fit: a name too long for the row is cut
			// with an ellipsis, keeping its count and its brackets, rather
			// than run off the right edge (the lead cell, the brackets and
			// the rest are what it has to leave room for).
			if room := width - 1 - 2 - render.Width(rest); render.Width(title) > room {
				title = render.Fit(title, maxInt(1, room))
			}
			tabs[i] = "[" + title + rest + "]"
		} else {
			tabs[i] = " " + title + rest + " "
		}
	}
	// [start, end) is the window drawn. One cell leads it (" " or "‹"), and
	// a window that stops short of the last tab ends in " ›".
	fits := func(start, end int) bool {
		w := 1 + render.Width(strings.Join(tabs[start:end], " "))
		if end < len(tabs) {
			w += 2
		}
		return w <= width
	}
	start, end := 0, len(tabs)
	if len(tabs) > 0 && active < len(tabs) {
		for start < active && !fits(start, active+1) {
			start++
		}
		end = active + 1
		for end < len(tabs) && fits(start, end+1) {
			end++
		}
	}
	lead := " "
	if start > 0 {
		lead = "‹"
	}
	bar = lead + strings.Join(tabs[start:end], " ")
	if end < len(tabs) {
		bar += " ›"
	}
	if active >= start && active < len(tabs) {
		head = lead + strings.Join(tabs[start:active], " ")
		if active > start {
			head += " "
		}
		activeLabel = tabs[active]
	}
	// The dropped sections' names when they fit, a count when only that
	// fits, and nothing when not even that does: half a sentence cut off at
	// the margin ("not") says less than no sentence, and `?` has it whole.
	if len(m.opts.Dropped) > 0 {
		titles := droppedTitles(m.opts.Dropped)
		for _, suffix := range []string{
			"   not shown: " + strings.Join(titles, ", ") + " (? says why)",
			fmt.Sprintf("   +%d not shown (?)", len(titles)),
		} {
			if render.Width(bar+suffix) <= width {
				bar += suffix
				break
			}
		}
	}
	// The board notes are counted after them, by the same rule: whole or not
	// at all. Without it a note under `?` -- a hide entry naming no tab,
	// another organisation that could not be opened -- went unannounced once
	// the landing status line it was counted on had been replaced.
	if n := len(m.opts.BoardNotes); n > 0 {
		if suffix := fmt.Sprintf("   +%d notes (?)", n); render.Width(bar+suffix) <= width {
			bar += suffix
		}
	}
	return padTo(bar, width), head, activeLabel
}

// tabText is a server-supplied name as a tab draws it: one line, with every
// control character made visible, so it measures what it draws.
func tabText(s string) string { return oneLine(render.Line(s)) }

func droppedTitles(dropped []DroppedSection) []string {
	out := make([]string, 0, len(dropped))
	for _, d := range dropped {
		out = append(out, d.Title)
	}
	return out
}

// onLandingMenu reports whether the root menu is on show AS the landing
// screen -- which it is only when there are no sections. The notes of
// sections dropped on the way to that go under its `?` for want of a tab row;
// the menu reached with 0 from a dashboard is not it, because the dashboard's
// own `?` has them.
func (m *model) onLandingMenu() bool {
	s := m.current()
	return s != nil && s.Name == "root" && len(m.stack) == 1 && len(m.opts.Sections) == 0
}

// droppedHelp is what `?` adds on the dashboard when a shipped section was
// dropped: the full sentence planSections built for each, which the tab row
// only had room to name.
func (m *model) droppedHelp() string {
	if len(m.opts.Dropped) == 0 && len(m.opts.BoardNotes) == 0 {
		return ""
	}
	var b strings.Builder
	if len(m.opts.Dropped) > 0 {
		b.WriteString("Not on this dashboard:\n")
		for _, d := range m.opts.Dropped {
			b.WriteString(d.Note + "\n")
		}
		b.WriteString("\n")
	}
	if len(m.opts.BoardNotes) > 0 {
		b.WriteString("Board notes:\n")
		for _, n := range m.opts.BoardNotes {
			b.WriteString(n + "\n")
		}
		b.WriteString("\n")
	}
	return b.String()
}

// sectionLoadFor is the fetch that refills a section's key, or nil when k is
// not a section's. The 429 self-heal needs it: that tick drops a key and
// reloads, and reload only refetches the screen on show -- so a throttled
// section behind another tab would otherwise sit at "…" until visited.
func (m *model) sectionLoadFor(k cacheKey) tea.Cmd {
	if l, ok := m.overviewLoad(k); ok {
		if m.inflight[k] {
			return nil
		}
		m.markInflight(k)
		return func() tea.Msg { return l.run(context.Background()) }
	}
	for i, s := range m.opts.Sections {
		if sectionKey(s).joined == k.joined {
			// A read for it already out is not sent twice. The refetch timer
			// is what makes this reachable (#124): a heal scheduled before a
			// tick fires while the tick's own refetch of the key is in flight,
			// and its answer is the one the heal wanted.
			if m.inflight[k] {
				return nil
			}
			// Marked in flight like every other load, or visiting the tab
			// before this lands would ask for it a second time.
			m.markInflight(k)
			return sectionLoad(m.cache, m.opts, i)()
		}
	}
	return nil
}

// refetchSections is one tick of the refetch timer: the entry of every SHOWN
// tab's section is dropped and asked for again (#124).
//
// Dropping IS the mechanism, exactly as `r` and the 429 self-heal do it:
// reload's own miss check re-asks the section on show, and shownSectionLoads
// -- R's own sweep -- re-asks the rest, so there is still no second place that
// knows how to ask for a key.
//
// A shown CI tab's running builds have their details dropped too, read off
// the list just before it goes: a running build is the one detail that goes
// stale on its own, and following the tick is what keeps it current. The
// reload re-asks the one on show; any other is re-asked when next selected.
//
// Three rules, each easy to lose:
//
//   - A key still in flight is not asked for again. Its answer is already
//     coming and is as fresh as the one this tick would ask for. Nothing here
//     checks that: reload, shownSectionLoads and sectionLoadFor all skip a key
//     in flight -- the rule that stops a tab visited mid-burst asking twice,
//     and a 429 heal landing on a tick's refetch -- and a key in
//     flight is never cached, so dropping it is a no-op. A slow host therefore
//     costs a tick that asks for nothing for that key, never a second request,
//     which is why the next tick need not wait for this one's answers.
//   - throttleTries is NOT touched. The two things that clear a key's budget
//     are a read that landed and a person pressing r or R. A timer is neither,
//     and clearing the budget on every tick would give a host that never stops
//     answering 429 two fresh self-heals per tick, forever. Left alone, a key
//     that has spent its budget costs one request per tick and no more.
//   - m.err and m.status change only when the section on show is one being
//     refetched. A tick fires whatever is on top, and a PR screen drilled into
//     from the dashboard must not have its banner wiped or its status line
//     overwritten for lists it is not showing.
//
// The section on show also remembers where the cursor was. Dropping its entry
// puts the "loading" row in its place, which clamps the cursor to the top, and
// a timer nobody pressed must not leave a person's next keystroke -- an Enter,
// or a write key -- aimed at a different row from the one they were on. The
// mark is taken only on the active tab's own dashboard, with nothing on top of
// it, and names that tab: the loadedMsg arm restores it only there, so a
// cursor position is never put back into another tab's list.
//
// The Overview and a Jira board tab are the exceptions to dropping: each is
// asked for again in place, through sectionLoadFor, and the last answer stays
// on show until the new one replaces it. A mark could not cover the Overview
// -- it is read by the Overview itself and by a widget's full-screen list
// stacked on it, whose rows come from several keys landing one by one -- and
// keeping the old answer is what leaves both cursors where they were with
// nothing to restore. A board could not be covered by one either: its view is
// decided from its answer, so a dropped board drawn as Columns fell back to
// the List's "loading" row until the read landed, and a key pressed in that
// gap acted on the loading row rather than the card. Its cursor is kept by
// card (restoreBoardPlace) when the answer lands. `r` still drops a board,
// as it does the Overview's reports: that is a person asking.
func (m *model) refetchSections() tea.Cmd {
	onShow := false
	var inPlace []tea.Cmd
	for i, s := range m.opts.Sections {
		if !m.isShown(i) {
			// Nothing was fetched for it, so there is nothing to refresh.
			continue
		}
		if s.Role == roleOverview {
			// The running builds' details go, read off each work report, as
			// a CI tab's are off its list. The reports themselves stay (see
			// above) and every organisation's two are asked for again; one
			// still in flight is not, by sectionLoadFor's own rule.
			for _, org := range overviewOrgs(m.opts) {
				if v, _, ok := m.cache.get(overviewWorkKey(org)); ok {
					if w, isWork := v.(OverviewWork); isWork {
						m.dropRunning(org, w.ciBuilds())
					}
				}
			}
			for _, l := range overviewLoads(m.opts) {
				inPlace = append(inPlace, m.sectionLoadFor(l.key))
			}
			onShow = onShow || m.onOverview()
			continue
		}
		k := sectionKey(s)
		onShow = onShow || k.joined == m.listKey.joined
		if s.Role == RoleJiraBoard {
			// Kept, and asked for again; one still in flight is not.
			inPlace = append(inPlace, m.sectionLoadFor(k))
			continue
		}
		if s.Role == config.RoleCI {
			// Read off the list before it is dropped: which builds were
			// running is the list's to say.
			if opts, ok := sectionOptions(m.opts, s); ok {
				m.dropRunningBuilds(opts.Org, k)
			}
		}
		m.cache.drop(k)
	}
	if onShow {
		m.err, m.status = nil, "refreshing"
	}
	// No mark on a board tab: nothing of it was dropped, so the cursor never
	// moved, and a row index restored over a board whose cards moved would
	// fight restoreBoardPlace, which keeps it by card.
	if m.onTabBottom() && !m.onBoardTabBottom() {
		m.refetchKey, m.refetchTab = m.listKey, m.activeTab
		m.refetchMark = mark{selected: m.list.Selected, top: m.list.Top}
	}
	// reload first: it marks the section on show in flight, so the sweep after
	// it skips that one rather than asking for it a second time.
	cmd := m.reload()
	return tea.Batch(append(inPlace, cmd, m.shownSectionLoads())...)
}

// isBackgroundSection reports whether k is a section's key that is NOT the one
// on show. A result for one lands in the cache and its tab's count, and must
// not reach the error banner or the status line: those are about the screen a
// person is looking at, and a failing section costs its own tab and nothing
// else (D3).
func (m *model) isBackgroundSection(k cacheKey) bool {
	// An Overview key always is, even with the Overview on show: a failing
	// one costs the widget it feeds, which says so, and never the banner.
	if m.isOverviewKey(k) {
		return true
	}
	if k.joined == m.listKey.joined {
		return false
	}
	for _, s := range m.opts.Sections {
		if sectionKey(s).joined == k.joined {
			return true
		}
	}
	return false
}
