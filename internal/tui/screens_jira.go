package tui

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/pkg/markup"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// The issue screens, over whichever tracker fills the issues role -- Jira,
// GitLab or GitHub; they render tracker.Issue and cannot tell which (#162).
// What they do NOT do is build a query: antler issues, antler mine and antler issue
// query already own that, including which form each tracker is sent, and two
// copies drift with a failure mode nobody sees, a list quietly showing the
// wrong issues. The queries arrive through Options.

// jiraListFields is what a list row needs. Asking for the whole issue per row
// would make a 50-issue page enormous for six values.
var jiraListFields = []string{"summary", "status", "issuetype", "assignee", "priority", "updated"}

// jiraIssueFields is what the detail pane needs, as the one comma-joined
// parameter Jira takes.
const jiraIssueFields = "summary,status,issuetype,priority,assignee,reporter,labels," +
	"components,fixVersions,description,issuelinks,subtasks,created,updated,parent"

const jiraSearchLimit = 50

var errNoJira = errors.New("no Jira source to read from")

// The payload shapes, as much of them as is read. Fields the screens do not
// show are left out rather than carried: an unread field is a promise nobody
// checks.
// issuePick is an issue list row: which issue it is. `a` reads it.
//
// Comments marks the single-issue screen's Comments row. It is a field on the
// pick rather than a menu type of its own so that `a`, `o`, `y` and `i` keep
// answering for the issue on both of that screen's rows, through the switches
// that already know an issuePick. History marks its History row, for the
// same reason.
type issuePick struct {
	// Org is set only on a notifications row, where rows of several
	// organisations share one screen; everywhere else the screen's own org
	// says whose the row is.
	Org      string
	Key      string
	Comments bool
	History  bool
}

// assigneePick is an assignee rollup row.
type assigneePick struct {
	Login      string
	Unassigned bool
}

// issueScope is what narrows an issue list.
//
// A record rather than three flat modes, because the filters COMPOSE: picking
// a developer off the current-sprint list has to stay inside the sprint, which
// three modes could not express without growing a fourth. Assignee and
// Unassigned are separate for the same reason they are separate in the query
// builder -- "nobody" is not a login.
type issueScope struct {
	Project    string
	Sprint     bool
	Assignee   string
	Unassigned bool
}

// title is the scope as a heading: every filter in force, and nothing that is
// not.
func (s issueScope) title() string {
	// No project is every project the configuration registers, which the
	// query builder resolves; the heading says so rather than going blank.
	project := s.Project
	if project == "" {
		project = "all projects"
	}
	parts := []string{project}
	if s.Sprint {
		parts = append(parts, "current sprint")
	}
	switch {
	case s.Assignee != "":
		parts = append(parts, s.Assignee)
	case s.Unassigned:
		parts = append(parts, "unassigned")
	}
	return strings.Join(parts, " · ")
}

// ---------- the menu ----------

// queryLanguageNames is what the menu calls each tracker's query language.
var queryLanguageNames = map[string]string{
	tracker.LanguageJQL:    "JQL",
	tracker.LanguageGLQL:   "GLQL",
	tracker.LanguageGitHub: "GitHub",
}

// jiraMenuScreen is the issues menu. Each row is offered only where the
// tracker can answer it: the sprint list on a tracker with sprints, the query
// prompt on one with a query language. A row that fails on Enter is worse
// than no row.
func jiraMenuScreen(c *cache, opts Options) Screen {
	caps := opts.IssueCaps
	rows := []listRow{
		{Cells: []string{"  My issues"}, Payload: menuRow{go_: "mine"}},
		{Cells: []string{"  Project issues"}, Payload: menuRow{go_: "project"}},
	}
	if caps.Can(tracker.FeatureSprint) {
		rows = append(rows, listRow{Cells: []string{"  Current sprint"}, Payload: menuRow{go_: "sprint"}})
	}
	if opts.JiraBoards != nil {
		rows = append(rows, listRow{Cells: []string{"  Boards"}, Payload: menuRow{go_: "boards"}})
	}
	lang := queryLanguageNames[caps.Language]
	if caps.Can(tracker.FeatureRawQuery) && lang != "" {
		rows = append(rows, listRow{Cells: []string{"  " + lang + " search"}, Payload: menuRow{go_: "jql"}})
	}
	rows = append(rows, listRow{Cells: []string{"  Open issue..."}, Payload: menuRow{go_: "open"}})
	return Screen{
		org:    opts.Org,
		Name:   "jira-menu",
		Title:  "Issues",
		rowsFn: func() []listRow { return rows },
		onEnter: func(payload any) tea.Cmd {
			r, ok := payload.(menuRow)
			if !ok {
				return nil
			}
			switch r.go_ {
			case "mine":
				return push(myIssuesScreen(c, opts))
			case "project", "sprint":
				scope := issueScope{Project: opts.JiraProject, Sprint: r.go_ == "sprint"}
				return push(issuesScreen(c, opts, scope, defaultJiraSort(opts)))
			case "boards":
				return push(jiraBoardsScreen(c, opts))
			case "jql":
				return ask(strings.ToLower(lang)+": ", func(query string) tea.Cmd {
					if query == "" {
						return nil
					}
					return push(jqlScreen(c, opts, lang, query))
				})
			case "open":
				return ask("issue: ", func(key string) tea.Cmd {
					if key = strings.TrimSpace(key); key == "" {
						return nil
					}
					return push(issueScreen(c, opts, key))
				})
			}
			return nil
		},
	}
}

// defaultJiraSort is the ordering a list opens under: the first the caller
// configured. Reading it from the handed-in table rather than naming one here
// is what keeps the TUI from disagreeing with `antler issues --sort`.
func defaultJiraSort(opts Options) string {
	if len(opts.JiraSorts) == 0 {
		return ""
	}
	return opts.JiraSorts[0]
}

// nextJiraSort is `s` on an issue list. A name the table does not hold
// restarts the cycle rather than sticking, and an empty table leaves the sort
// alone rather than dividing by zero.
func nextJiraSort(sorts []string, current string) string {
	if len(sorts) == 0 {
		return current
	}
	for i, s := range sorts {
		if s == current {
			return sorts[(i+1)%len(sorts)]
		}
	}
	return sorts[0]
}

// ---------- the issue lists ----------

// issueColumns is an issue list: the key, the column the list is SORTED by,
// then the summary in whatever room is left.
//
// The middle column is automatic -- sized to the widest value in THIS list --
// which is what the hand-rolled %-*s did. The list pane is about a third of
// the screen, so a list of short statuses must not spend that width on
// padding; every column here is taken from the summary.
//
// The key column carries a MinWidth rather than a Width: a project key past
// issue 999 must GROW past 13 rather than cut, since the key is the one cell
// a reader retypes into `antler issue <KEY>` or a browser -- the hand-rolled
// %-13s this replaced overflowed the same way, and cutting it with an
// ellipsis would make it unusable for the one thing it exists to be copied
// for.
var issueColumns = []column{
	{Name: "key", MinWidth: 13},
	{Name: "sort"},
	{Name: "summary"},
}

// issueRows is one row per issue: key, the sorted-by column, summary -- plus a
// style.
//
// An empty sort means "no sort column" and keeps the status column the
// unsortable lists (my issues, a JQL result) have always shown.
func issueRows(issues []tracker.Issue, sortName string, now time.Time) []listRow {
	out := make([]listRow, 0, len(issues))
	for _, issue := range issues {
		out = append(out, listRow{
			Cells:   []string{issue.Key, sortColumn(issue, sortName, now), issue.Summary},
			Payload: issuePick{Key: issue.Key},
			Style:   priorityStyle(issue),
		})
	}
	return out
}

// sortColumn is what the row's middle column shows, given what the list is
// ordered by.
//
// The column you are sorting by is the column you care about, by definition,
// and the header names the sort -- so a column that follows it is not a row
// that changes shape unpredictably. key and summary fall back to status: both
// are already on the row, and repeating one would spend the only spare column
// saying nothing.
//
// An updated time is said as every pane says a moment (whenStamp): it was the
// server's own string cut to its date, in the server's zone.
func sortColumn(iss tracker.Issue, sortName string, now time.Time) string {
	switch sortName {
	case "assignee":
		if iss.Assignee != nil && iss.Assignee.DisplayName != "" {
			return iss.Assignee.DisplayName
		}
		return "unassigned"
	case "priority":
		if iss.Priority != "" {
			return iss.Priority
		}
		return "-"
	case "updated":
		return whenStamp(iss.Updated, now)
	}
	return iss.Status
}

// priorityStyles are the priority names seen on a real server. Anything else
// is left unstyled rather than guessed: a wrong colour on a status row is a
// wrong signal, and instances name their priorities differently.
var priorityStyles = map[string]string{
	"highest": "warn", "high": "warn", "low": "muted", "lowest": "muted",
}

func priorityStyle(iss tracker.Issue) string {
	return priorityStyles[strings.ToLower(iss.Priority)]
}

// issuesScreen is a project's issues, narrowed by scope and ordered by sort.
//
// One screen behind the project list, the sprint list and one developer's
// list: they differ only in what the scope says, and three screens would drift
// on everything else.
//
// The sort's NAME is in the cache key, not its ORDER BY clause -- the key
// should read as the thing a person chose, and the clause is an implementation
// detail of the table that owns it.
func issuesScreen(c *cache, opts Options, scope issueScope, sortName string) Screen {
	unassigned := "0"
	if scope.Unassigned {
		unassigned = "1"
	}
	sprint := "0"
	if scope.Sprint {
		sprint = "1"
	}
	k := scopedKey(opts.Org, "jira", "issues", scope.Project, sprint, scope.Assignee, unassigned, sortName)
	return Screen{
		org:      opts.Org,
		Name:     "issues",
		Title:    fmt.Sprintf("%s  (%s)", scope.title(), sortName),
		Key:      k,
		Columns:  issueColumns,
		writes:   []keyHint{{key: "a", does: "assign me"}},
		rowsFn:   issueRowsFrom(c, k, sortName),
		onSelect: issueDetail(c, opts),
		onEnter:  enterIssue(c, opts),
		onCycle: func() tea.Cmd {
			// A fresh screen keyed on the new sort, so each ordering caches
			// separately and cycling back to one you have seen is instant.
			return replace(issuesScreen(c, opts, scope, nextJiraSort(opts.JiraSorts, sortName)))
		},
		onAction: issueActionsFor(opts, ""),
		load: func() tea.Cmd {
			return func() tea.Msg {
				if opts.IssuesQuery == nil {
					return loadedMsg{key: k, err: errNoJira}
				}
				query, err := opts.IssuesQuery(scope.Project, scope.Sprint,
					scope.Assignee, scope.Unassigned, sortName)
				if err != nil {
					return loadedMsg{key: k, err: err}
				}
				return searchInto(k, opts, query)
			}
		},
		scope: &scope,
		sort:  sortName,
	}
}

func myIssuesScreen(c *cache, opts Options) Screen {
	k := scopedKey(opts.Org, "jira", "mine")
	return Screen{
		org:      opts.Org,
		Name:     "my-issues",
		Title:    "My issues",
		Key:      k,
		Columns:  issueColumns,
		writes:   []keyHint{{key: "a", does: "assign me"}},
		rowsFn:   issueRowsFrom(c, k, ""),
		onSelect: issueDetail(c, opts),
		onEnter:  enterIssue(c, opts),
		onAction: issueActionsFor(opts, ""),
		load: func() tea.Cmd {
			return func() tea.Msg {
				if opts.MineQuery == nil {
					return loadedMsg{key: k, err: errNoJira}
				}
				query, err := opts.MineQuery()
				if err != nil {
					return loadedMsg{key: k, err: err}
				}
				return searchInto(k, opts, query)
			}
		},
	}
}

func jqlScreen(c *cache, opts Options, lang, query string) Screen {
	k := scopedKey(opts.Org, "jira", "jql", query)
	return Screen{
		org:      opts.Org,
		Name:     "jql",
		Title:    lang + ": " + render.Fit(query, 40),
		Key:      k,
		Columns:  issueColumns,
		writes:   []keyHint{{key: "a", does: "assign me"}},
		rowsFn:   issueRowsFrom(c, k, ""),
		onSelect: issueDetail(c, opts),
		onEnter:  enterIssue(c, opts),
		onAction: issueActionsFor(opts, ""),
		load: func() tea.Cmd {
			return func() tea.Msg { return searchInto(k, opts, tracker.Query{Raw: query}) }
		},
	}
}

// issueRowsFrom is the rows half every issue list shares.
func issueRowsFrom(c *cache, k cacheKey, sortName string) func() []listRow {
	return func() []listRow {
		return cachedRows(c, k, func(v any) []listRow {
			issues, _ := v.([]tracker.Issue)
			if len(issues) == 0 {
				return []listRow{{Cells: []string{"  no issues"}, Style: "dim"}}
			}
			return issueRows(issues, sortName, c.clock())
		})
	}
}

// searchInto runs one search and returns it as a landed message.
func searchInto(k cacheKey, opts Options, query tracker.Query) tea.Msg {
	if opts.Issues == nil {
		return loadedMsg{key: k, err: errNoJira}
	}
	issues, total, err := opts.Issues.Search(context.Background(), query, jiraSearchLimit)
	if err != nil {
		return loadedMsg{key: k, err: err}
	}
	return loadedMsg{key: k, value: issues, org: opts.Org, bound: searchBound(len(issues), jiraSearchLimit, total)}
}

func enterIssue(c *cache, opts Options) func(any) tea.Cmd {
	return func(payload any) tea.Cmd {
		p, ok := payload.(issuePick)
		if !ok || p.Key == "" {
			return nil
		}
		return push(issueScreen(c, opts, p.Key))
	}
}

// issueActionsFor is the writes available wherever an issue is the subject.
//
// Shared by the lists and the single-issue screen so they cannot drift on
// what an issue-level write looks like. `t` is deliberately absent: it has to
// read the ticket's available moves and their required fields before it can
// offer anything, so it stays an inert hint that hands the user the command.
//
// from is the issue whose own screen this is, or "" on a list: I there
// pre-fills Related, because creating from inside an issue is usually
// creating something about it, while I on a list is a plain new issue even
// though the row under the cursor names one.
func issueActionsFor(opts Options, from string) func(string, actionContext) tea.Cmd {
	return func(name string, ctx actionContext) tea.Cmd {
		if name == "create-issue" {
			return startIssueCreate(opts, from)
		}
		if name != "assign" {
			return nil
		}
		p, ok := ctx.Row.(issuePick)
		if !ok || p.Key == "" {
			return nil
		}
		return func() tea.Msg {
			return beginWriteMsg{spec: writeSpec{
				Action: "assign",
				Title:  "assign " + p.Key + " to me",
				Key:    p.Key,
				Org:    opts.Org,
			}}
		}
	}
}

// ---------- one issue ----------

// issueScreen is the ways into one issue, the way prScreen is into a pull
// request: the description, the comments on a screen of their own, and the
// history where the tracker keeps one. A list's detail pane still shows the
// first two together, because there it is a preview and one pane is all
// there is -- and never the history, which would be a request per row the
// cursor rests on.
//
// Every row is an issuePick, so the writes and `o`/`y`/`i` answer for the
// issue whichever row the cursor is on.
func issueScreen(c *cache, opts Options, issueKey string) Screen {
	return issueScreenFor(c, opts, issueKey, nil)
}

// issueScreenFor is issueScreen for an issue reached from a board's card,
// which knows the pull request linked to it: the Description row draws that
// pull request above the issue and reads its CI, as the card's detail does.
// pr is nil from anywhere else.
func issueScreenFor(c *cache, opts Options, issueKey string, pr *JiraCardPR) Screen {
	k := issueKeyFor(opts.Org, issueKey)
	rows := []listRow{
		{Cells: []string{"  Description"}, Payload: issuePick{Key: issueKey}},
		{Cells: []string{"  Comments"}, Payload: issuePick{Key: issueKey, Comments: true}},
	}
	if historyOf(opts) != nil {
		rows = append(rows, listRow{Cells: []string{"  History"}, Payload: issuePick{Key: issueKey, History: true}})
	}
	issueOnly := issueDetailWith(c, opts, func(h issueHalves) detail {
		return renderIssue(h.issue, nil, nil, c.clock())
	})
	description := func(payload any, width int) (detail, detailFetch) {
		d, fetch := issueOnly(payload, width)
		return withPRBlock(c, opts, pr, 0, d, fetch)
	}
	comments := issueDetailWith(c, opts, func(h issueHalves) detail {
		if h.commentsErr != nil {
			return detail{Title: issueKey, Rows: couldNotRead("Comments", h.commentsErr)}
		}
		return renderIssueComments(issueKey, h.comments, h.commentsBound, c.clock())
	})
	return Screen{
		org:    opts.Org,
		Name:   "issue",
		Title:  issueKey,
		Key:    k,
		writes: []keyHint{{key: "a", does: "assign me"}},
		rowsFn: func() []listRow { return rows },
		onSelect: func(payload any, width int) (detail, detailFetch) {
			if p, ok := payload.(issuePick); ok && p.History {
				return issueHistoryDetail(c, opts, issueKey)
			}
			if p, ok := payload.(issuePick); ok && p.Comments {
				return comments(payload, width)
			}
			return description(payload, width)
		},
		onEnter: func(payload any) tea.Cmd {
			if p, ok := payload.(issuePick); ok && p.Comments {
				return push(issueCommentsScreen(c, opts, issueKey))
			}
			return nil
		},
		onAction: issueActionsFor(opts, issueKey),
	}
}

func issueKeyFor(org, issueKey string) cacheKey {
	return scopedKey(org, "jira", "issue", issueKey)
}

func issueCommentsKey(org, issueKey string) cacheKey {
	return scopedKey(org, "jira", "comments", issueKey)
}

// issueDetail is the detail pane for whichever issue the cursor is on.
//
// It asks for the comments as well as the issue, and renders whatever has
// landed: the description shows as soon as the issue arrives rather than
// waiting on a second request that is only ever an extra.
func issueDetail(c *cache, opts Options) func(any, int) (detail, detailFetch) {
	return issueDetailWith(c, opts, func(h issueHalves) detail {
		d := renderIssue(h.issue, h.comments, h.commentsBound, c.clock())
		if h.commentsErr != nil && h.issue != nil {
			d.Rows = append(d.Rows, markup.Row{})
			d.Rows = append(d.Rows, couldNotRead("Comments", h.commentsErr)...)
		}
		return d
	})
}

// couldNotRead is a section saying a read failed and why, wrapped as prose,
// as a pull request's overview says it of its checks: a detail whose extra
// failed says so where the extra would be, rather than showing nothing.
func couldNotRead(name string, err error) []markup.Row {
	rows := []markup.Row{sectionHead(name+" could not be read", -1)}
	for _, line := range strings.Split(err.Error(), "\n") {
		rows = append(rows, markup.Row{Text: render.Line(line), Style: "error"})
	}
	return rows
}

// issueHalves is what the cache holds for one issue's detail: the issue and
// its comments, each of which may not have landed yet. The two halves arrive
// separately where the tracker cannot answer both in one request.
type issueHalves struct {
	issue        *tracker.Issue
	haveIssue    bool
	comments     []tracker.Comment
	haveComments bool
	// commentsErr is the comments read's failure, cached where there was
	// nothing to keep (I2).
	commentsErr error
	// commentsBound is what the read of the comments left out, if anything.
	commentsBound *listBound
}

// issueDetailWith is issueDetail with the rendering handed in, so the list's
// combined pane and the issue screen's two rows share one answer to what an
// issue's detail still needs fetching. draw runs once the half the row shows
// has landed: the comments on the Comments row, the issue on every other.
func issueDetailWith(c *cache, opts Options, draw func(issueHalves) detail) func(any, int) (detail, detailFetch) {
	return func(payload any, width int) (detail, detailFetch) {
		p, ok := payload.(issuePick)
		if !ok || p.Key == "" {
			return detail{}, nil
		}
		k, ck := issueKeyFor(opts.Org, p.Key), issueCommentsKey(opts.Org, p.Key)
		var h issueHalves
		cv, _, haveComments := c.get(ck)
		if haveComments {
			h.comments, _ = cv.([]tracker.Comment)
			h.commentsErr, _ = cv.(error)
			h.haveComments = true
			h.commentsBound = c.bound(ck)
		}
		iv, _, haveIssue := c.get(k)
		if haveIssue {
			h.issue, _ = iv.(*tracker.Issue)
			h.haveIssue = true
		}

		both, oneRequest := oneRequestDetail(opts.Issues)
		d := detail{Title: p.Key, Text: "loading..."}
		switch {
		case p.Comments && haveComments:
			d = draw(h)
		case p.Comments && haveIssue && oneRequest:
			// The issue landed and its comments did not: on the one-request
			// path that is a failed read, whose error the issue key holds and
			// the status bar already shows. "loading..." would never end. On
			// the two-request path the comments are still on their way.
			if err, failed := iv.(error); failed {
				d = detail{Title: p.Key, Text: "error: " + err.Error()}
			}
		case !p.Comments && haveIssue:
			d = draw(h)
		}
		d.keys = []cacheKey{k, ck}
		if haveIssue && haveComments {
			return d, nil
		}
		// One request where the tracker can answer both halves in one. The
		// comments come WITH the issue or not at all: the issue key is the
		// read's own, the comments are its seed, so a failed read leaves the
		// issue key holding the error and nothing here asks for the comments
		// alone -- that would be a second request for half an answer, and
		// the self-heal and `r` both re-ask for the whole by dropping the
		// issue key.
		if oneRequest {
			if haveIssue {
				return d, nil
			}
			return d, loadOne(k, func(ctx context.Context) tea.Msg {
				return loadIssueWithComments(ctx, k, ck, both, p.Key)
			})
		}
		// Both fetches travel under ONE context, because they are one row's
		// detail: the cursor leaving cancels the pair. They are two keys
		// rather than one fetch so that the half still out when the other
		// lands is known to be out, and is not asked for again.
		var fetch detailFetch
		if !haveComments {
			fetch = append(fetch, detailLoad{key: ck, run: func(ctx context.Context) tea.Msg {
				return loadIssueComments(ctx, ck, opts, p.Key)
			}})
		}
		if !haveIssue {
			fetch = append(fetch, detailLoad{key: k, run: func(ctx context.Context) tea.Msg {
				return loadIssue(ctx, k, opts, p.Key)
			}})
		}
		return d, fetch
	}
}

// oneRequestDetail is the tracker's one-request issue-and-comments read, when
// it both has one and declares it: the method can exist on an adapter whose
// deployment nobody measured (jirav2 serves Cloud too), and there the two
// requests it has always made stay two -- a comments failure then costs the
// comments, not the description.
func oneRequestDetail(r IssueReader) (tracker.IssueWithCommentsReader, bool) {
	both, ok := r.(tracker.IssueWithCommentsReader)
	if !ok {
		return nil, false
	}
	caps, ok := r.(interface{ Capabilities() tracker.Capabilities })
	if !ok || !caps.Capabilities().Can(tracker.FeatureIssueWithComments) {
		return nil, false
	}
	return both, true
}

// loadIssueWithComments is loadIssue and loadIssueComments as one read, the
// comments seeded under their own key so the renderer finds them where it
// always has.
func loadIssueWithComments(ctx context.Context, k, ck cacheKey, r tracker.IssueWithCommentsReader, issueKey string) tea.Msg {
	issue, comments, total, err := r.IssueWithComments(ctx, issueKey)
	if err != nil {
		return loadedMsg{key: k, err: err}
	}
	// The embedded page is the OLDEST comments (tracker's
	// IssueWithCommentsReader), so what it may have left out is the newer.
	b := &listBound{total: total}
	return loadedMsg{key: k, value: issue, seed: []seeded{{key: ck, value: comments, bound: b}}}
}

func loadIssue(ctx context.Context, k cacheKey, opts Options, issueKey string) tea.Msg {
	if opts.Issues == nil {
		return loadedMsg{key: k, err: errNoJira}
	}
	// No field list: which fields an issue needs is the adapter's business
	// now, and a second comma-joined string here would be a second answer to
	// it -- one that a Cloud adapter asking /rest/api/3 could not honour.
	issue, err := opts.Issues.Issue(ctx, issueKey, nil)
	if err != nil {
		return loadedMsg{key: k, err: err}
	}
	return loadedMsg{key: k, value: issue}
}

func loadIssueComments(ctx context.Context, k cacheKey, opts Options, issueKey string) tea.Msg {
	if opts.Issues == nil {
		return loadedMsg{key: k, err: errNoJira}
	}
	comments, total, err := opts.Issues.Comments(ctx, issueKey, jiraSearchLimit)
	if err != nil {
		// Quiet, as a pull request's checks are: the comments are an extra,
		// and a banner about them over a description that arrived fine would
		// be noise (#235). Quiet is not "there are none", which is what this
		// read used to cache for any failure -- a wrong answer with no error,
		// put over the last good comments on a refresh and marking nothing
		// (I2). landQuiet keeps and marks what was there, caches the error
		// where nothing was, drops a cancellation uncached and heals a 429.
		return loadedMsg{key: k, err: err, quiet: true}
	}
	return loadedMsg{key: k, value: comments, bound: commentsBound(len(comments), total)}
}

// commentsBound is the bound of an issue's comments as Issues.Comments reads
// them: the newest jiraSearchLimit, so the ones a total above them counts are
// the older ones.
func commentsBound(n, total int) *listBound {
	b := searchBound(n, jiraSearchLimit, total)
	b.olderMissing = true
	return b
}

// renderIssue is the issue detail as (text, style) rows, in the Overview's
// shape (detailstyle.go): its facts with their labels in one column, then
// titled sections -- where it used to read `type=Bug status=Open` under
// `--- description ---` (G-P6). now is the cache's clock, which says when it
// and its comments were written.
//
// Rows rather than a joined string because a description's headings carry a
// style and the pane needs it per row. The section headings are this
// renderer's own; every other style is the one markup.WikiToLines reports,
// which keeps "what is a heading" in a description a question with one
// answer -- the standing precedent for why this package does not decide that.
func renderIssue(issue *tracker.Issue, comments []tracker.Comment, b *listBound, now time.Time) detail {
	if issue == nil {
		return detail{}
	}
	rows := []markup.Row{{Text: fmt.Sprintf("%s  %s", issue.Key, render.Line(issue.Summary)), Style: "heading"}, {}}
	updated := ""
	if issue.Updated != "" {
		updated = whenStamp(issue.Updated, now)
	}
	rows = append(rows, fieldRows([]field{
		{"Type", issue.Type},
		{"Status", issue.Status},
		{"Priority", issue.Priority},
		{"Assignee", displayOr(issue.Assignee, "unassigned")},
		{"Reporter", displayOr(issue.Reporter, "")},
		{"Updated", updated},
	})...)
	if rel := relatedRows(issue.Links); len(rel) > 0 {
		rows = append(rows, markup.Row{}, sectionHead("Related", len(rel)))
		rows = append(rows, rel...)
	}
	rows = append(rows, markup.Row{}, sectionHead("Description", -1))
	// The rows come from the adapter already: tracker.Doc IS []markup.Row,
	// converted where the markup's dialect is known. This renderer used to
	// call markup.WikiToLines itself, which made it a second place that had to
	// know a Jira description is wiki markup rather than Markdown or ADF.
	if body := issue.Description.Rows; len(body) > 0 {
		rows = append(rows, body...)
	} else {
		rows = append(rows, markup.Row{Text: "(none)", Style: "dim"})
	}
	if len(comments) > 0 {
		rows = append(rows, markup.Row{}, sectionHead("Comments", len(comments)))
		rows = append(rows, boundedCommentRows(comments, b, now)...)
	}
	return detail{Title: issue.Key, Rows: rows}
}

// boundedCommentRows is commentRows with, where a capped read left comments
// out, a line saying how many at the end they are missing from: above the
// oldest shown for older ones, below the newest for newer ones.
func boundedCommentRows(comments []tracker.Comment, b *listBound, now time.Time) []markup.Row {
	rows := commentRows(comments, now)
	note := unloadedComments(len(comments), b)
	if note == "" {
		return rows
	}
	line := []markup.Row{{Text: note, Style: "dim"}, {}}
	if b.olderMissing {
		return append(line, rows...)
	}
	return append(rows, line[0])
}

// unloadedComments is how many of an issue's comments a capped read left out,
// and which -- "(70 older comments not loaded)" -- or "" when it left none.
func unloadedComments(n int, b *listBound) string {
	missing := b.unloaded(n)
	if missing == 0 {
		return ""
	}
	which, word := "newer", "comments"
	if b.olderMissing {
		which = "older"
	}
	if missing == 1 {
		word = "comment"
	}
	return fmt.Sprintf("(%d %s %s not loaded)", missing, which, word)
}

// commentRows is every comment under its own author line, in the order the
// tracker gave them. The list's combined pane and the issue screen's Comments
// row both draw it, so the two cannot come to disagree about a comment.
func commentRows(comments []tracker.Comment, now time.Time) []markup.Row {
	var rows []markup.Row
	for _, cm := range comments {
		rows = append(rows, commentHead(cm, now))
		rows = append(rows, cm.Body.Rows...)
		rows = append(rows, markup.Row{})
	}
	return rows
}

// commentHead is a comment's heading row: who, and when, said as the
// detail panes say a time.
func commentHead(cm tracker.Comment, now time.Time) markup.Row {
	return markup.Row{Text: render.Line(cm.Author.DisplayName) + " · " + whenStamp(cm.Created, now), Style: "heading"}
}

// commentStamp is a comment's time to the second, as the tracker wrote it.
func commentStamp(created string) string {
	if len(created) > 19 {
		return created[:19]
	}
	return created
}

// renderIssueComments is the issue screen's Comments row: every comment at
// once, which Enter splits into one row each.
func renderIssueComments(issueKey string, comments []tracker.Comment, b *listBound, now time.Time) detail {
	if len(comments) == 0 {
		return detail{Title: issueKey, Rows: []markup.Row{{Text: "(no comments)", Style: "dim"}}}
	}
	return detail{Title: fmt.Sprintf("%s  %s comments", issueKey, countText(len(comments), b)), Rows: boundedCommentRows(comments, b, now)}
}

// ---------- one issue's comments ----------

// issueCommentRow is a comments list row: which comment it is.
type issueCommentRow struct{ index int }

// issueCommentColumns is the comments list: when, who, then the opening line.
// When as every pane says a moment, which is at most a date's ten cells, and
// the author only as wide as the widest name: the pane is a third of the
// screen, and the whole body is one row away in the detail.
var issueCommentColumns = []column{
	{Name: "when", Width: 10},
	{Name: "author"},
	{Name: "comment"},
}

// issueCommentsScreen is one row per comment on an issue, and that comment
// alone in the detail pane -- the pull request's Comments screen for a
// tracker, whose comments are flat rather than threaded.
//
// It reads the key the issue's detail already filled, so arriving from the
// issue screen asks for nothing; its own load runs only on a miss or after
// `r`, and unlike the detail's it reports a failure rather than caching an
// empty list. Here the comments are what the user asked for, not an extra
// beside a description, and "(no comments)" over a refused read is a wrong
// answer with no error.
func issueCommentsScreen(c *cache, opts Options, issueKey string) Screen {
	ck := issueCommentsKey(opts.Org, issueKey)
	comments := func() []tracker.Comment {
		v, _, ok := c.get(ck)
		if !ok {
			return nil
		}
		cs, _ := v.([]tracker.Comment)
		return cs
	}
	return Screen{
		org:     opts.Org,
		Name:    "issue-comments",
		Title:   "Comments " + issueKey,
		Key:     ck,
		Columns: issueCommentColumns,
		writes:  []keyHint{{key: "a", does: "assign me"}},
		rowsFn: func() []listRow {
			return cachedRows(c, ck, func(any) []listRow {
				cs := comments()
				if len(cs) == 0 {
					return []listRow{{Cells: []string{"  (no comments)"}, Style: "dim"}}
				}
				rows := issueCommentRows(cs, c.clock())
				// Where the comments left out would be: before the oldest
				// shown, or after the newest.
				b := c.bound(ck)
				if note := unloadedComments(len(cs), b); note != "" {
					// Which read it was decides what to say of it: the
					// comments' own keeps the newest, the issue's
					// one-request read embeds the oldest page.
					why := fmt.Sprintf("antler tui reads an issue's newest %d comments", jiraSearchLimit)
					if !b.olderMissing {
						why = fmt.Sprintf("the issue's own read carried its oldest %d, and r reads the newest %d instead", len(cs), jiraSearchLimit)
					}
					row := listRow{Cells: []string{"", "", note}, Style: "dim", Payload: capNote{
						text: note + "\n\n" + why + "; `antler issue comments " + issueKey + " -n " +
							fmt.Sprint(b.total) + "` reads them all."}}
					if b.olderMissing {
						return append([]listRow{row}, rows...)
					}
					rows = append(rows, row)
				}
				return rows
			})
		},
		onSelect: func(payload any, _ int) (detail, detailFetch) {
			if n, ok := payload.(capNote); ok {
				return n.detail(), nil
			}
			r, ok := payload.(issueCommentRow)
			if !ok {
				return detail{}, nil
			}
			cs := comments()
			if r.index >= len(cs) {
				return detail{}, nil
			}
			return renderIssueComment(issueKey, r.index, cs, c.clock()), nil
		},
		// A comment row names no issue, so the screen's own key stands in
		// for it: `a` still assigns the issue these comments are on, and `I`
		// relates a new issue to it, because creating from inside an issue's
		// comments is creating from that issue.
		onAction: func(name string, ctx actionContext) tea.Cmd {
			ctx.Row = issuePick{Key: issueKey}
			return issueActionsFor(opts, issueKey)(name, ctx)
		},
		load: func() tea.Cmd {
			return func() tea.Msg {
				if opts.Issues == nil {
					return loadedMsg{key: ck, err: errNoJira}
				}
				cs, total, err := opts.Issues.Comments(context.Background(), issueKey, jiraSearchLimit)
				return loadedMsg{key: ck, value: cs, err: err, bound: commentsBound(len(cs), total)}
			}
		},
	}
}

// issueCommentRows is one row per comment, its body cut to the first line
// with any text on it -- the detail pane has the rest. Its time is said as
// every pane says a moment (whenStamp), as the comment's own head says it.
func issueCommentRows(comments []tracker.Comment, now time.Time) []listRow {
	out := make([]listRow, 0, len(comments))
	for i, cm := range comments {
		out = append(out, listRow{
			Cells:   []string{whenStamp(cm.Created, now), cm.Author.DisplayName, firstBodyLine(cm.Body.Rows)},
			Payload: issueCommentRow{index: i},
		})
	}
	return out
}

// firstBodyLine is the first row of a comment with any text on it.
func firstBodyLine(rows []markup.Row) string {
	for _, r := range rows {
		if t := strings.TrimSpace(r.Text); t != "" {
			return t
		}
	}
	return ""
}

// renderIssueComment is one comment, under the author line the combined view
// gives it, titled with where it sits among the rest.
func renderIssueComment(issueKey string, index int, comments []tracker.Comment, now time.Time) detail {
	cm := comments[index]
	rows := []markup.Row{commentHead(cm, now), {}}
	if len(cm.Body.Rows) == 0 {
		rows = append(rows, markup.Row{Text: "(empty)", Style: "dim"})
	} else {
		rows = append(rows, cm.Body.Rows...)
	}
	return detail{Title: fmt.Sprintf("%s  %d/%d", issueKey, index+1, len(comments)), Rows: rows}
}

func displayOr(u *tracker.User, fallback string) string {
	if u == nil || u.DisplayName == "" {
		return fallback
	}
	return u.DisplayName
}

// relatedRows is one row per SIDE of each issue link: an issue can both
// block and be blocked by others, and a link carries the wording for each
// direction.
// The adapter has already picked the side that is actually populated and the
// phrasing that goes with it -- a raw Jira issuelink carries both directions'
// wording and only one populated issue, and choosing between them is wire
// interpretation. This renderer therefore prints one row per link rather than
// two per link with one skipped. A summary too long for the pane continues
// under the summary column (markup.Row.Hang), not under the link's wording.
func relatedRows(links []tracker.IssueLink) []markup.Row {
	var out []markup.Row
	for _, l := range links {
		head := fmt.Sprintf("  %-16s %-13s ", render.Line(l.Label), render.Line(l.Key))
		out = append(out, markup.Row{Text: head + render.Line(l.Summary), Hang: render.Width(head)})
	}
	return out
}

// ---------- the assignee picker ----------

// assigneeColumns is the assignee roll-up: who, then how many.
var assigneeColumns = []column{
	{Name: "assignee", Width: 28},
	{Name: "issues"},
}

// assigneeRows is the distinct assignees of a fetched page, busiest first.
//
// Each row carries the LOGIN and never the key: the two differ on a real
// server and only the login round-trips as `assignee = "..."` in JQL. Carrying
// the wrong one gives a query that matches nothing, which reads on screen as
// "that person has no issues" rather than as a bug.
//
// Someone whose entry carries no login at all is dropped. A row that cannot
// build a query is worse than no row: it looks pickable and then returns
// nothing.
func assigneeRows(issues []tracker.Issue) []listRow {
	counts, names := map[string]int{}, map[string]string{}
	unassigned := 0
	for _, i := range issues {
		u := i.Assignee
		if u == nil {
			unassigned++
			continue
		}
		// ID, not DisplayName: tracker.User carries no separate login field
		// (#45), and ID is documented as the source-local identifier -- Data
		// Centre's name, Cloud's accountId. Both are what their own JQL wants
		// on the right-hand side of `assignee = `, which is why the rollup
		// keeps working across a deployment it was never written for.
		if u.ID == "" {
			continue
		}
		counts[u.ID]++
		if u.DisplayName != "" {
			names[u.ID] = u.DisplayName
		} else {
			names[u.ID] = u.ID
		}
	}
	logins := make([]string, 0, len(counts))
	for login := range counts {
		logins = append(logins, login)
	}
	sort.Slice(logins, func(a, b int) bool {
		if counts[logins[a]] != counts[logins[b]] {
			return counts[logins[a]] > counts[logins[b]]
		}
		return logins[a] < logins[b]
	})
	out := make([]listRow, 0, len(logins)+1)
	for _, login := range logins {
		out = append(out, listRow{
			Cells:   []string{names[login], strconv.Itoa(counts[login])},
			Payload: assigneePick{Login: login},
		})
	}
	if unassigned > 0 {
		out = append(out, listRow{
			Cells:   []string{"(unassigned)", strconv.Itoa(unassigned)},
			Payload: assigneePick{Unassigned: true},
		})
	}
	return out
}

// assigneesScreen picks one of the people in a fetched page and shows their
// issues.
//
// A screen rather than a modal: a list of things you drill into is exactly
// what a screen is, so this reuses the list pane, the cache and every
// navigation key. The write modal stays reserved for confirming writes.
//
// Its rows are computed once, from the page that was already on screen -- this
// screen fetches nothing of its own, so it has no cache key and nothing for
// `r` to refresh. That is the one legitimate exception to "rowsFn is evaluated
// on every reload": there is nothing to re-fetch, only a payload already in
// hand to re-roll-up.
//
// scope is always real -- the caller falls back to the configured project when
// the screen it came from has none -- because picking someone still has to land
// on a list that fetches correctly. title, in contrast, is honest about the
// difference: empty when the caller's screen genuinely has that scope, and a
// scope-free string when it was invented as a landing spot.
func assigneesScreen(c *cache, opts Options, scope issueScope, sortName string, issues []tracker.Issue, title string) Screen {
	rows := assigneeRows(issues)
	if title == "" {
		title = "Assignees · " + scope.title() + " · fetched page"
	}
	return Screen{
		org:     opts.Org,
		Name:    "assignees",
		Title:   title,
		Columns: assigneeColumns,
		rowsFn:  func() []listRow { return rows },
		onEnter: func(payload any) tea.Cmd {
			p, ok := payload.(assigneePick)
			if !ok {
				return nil
			}
			narrowed := scope
			narrowed.Assignee, narrowed.Unassigned = p.Login, p.Unassigned
			return push(issuesScreen(c, opts, narrowed, sortName))
		},
	}
}
