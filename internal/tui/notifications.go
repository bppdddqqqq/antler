package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/markup"
)

// A notifications section (#127) is `antler log`'s report on the dashboard: what
// changed since you last looked, and what has sat quiet too long.
//
// This package computes none of it. Which entities are in scope, which clock
// a row is judged on -- Bitbucket's updatedDate is not bumped by a comment or
// a verdict, so "last happened" reads the activity feed -- and which rows are
// waiting on whom are all internal/cli's, in notifRead, and arrive through
// Options.Notifications as rows ready to draw. A second copy of that logic
// here would be the second implementation this package promises never to
// become, and the one most likely to drift, because nothing on screen would
// say it had.
//
// It also cannot advance a seen mark, and that is the rail it rests on. The
// section's entire content IS the marks: if loading, drawing or scrolling it
// marked what it showed, one visit would empty `antler log` for good. It holds
// structurally -- this package cannot import internal/state
// (TestTheTUICannotAdvanceASeenMark) and notifRead writes nothing -- and
// internal/cli's TestANotificationsSectionLeavesTheStateFileAlone asserts the
// state file's bytes around a load. Opening a row behaves exactly as opening
// it from any other list: the same screens, which mark nothing either.

// Notification is one row of a notifications section: an entity in scope of
// `antler log`, and why it is on the list.
//
// Exactly one of IssueKey and PR is set. The PR carries its repository beside
// it because a notification covers every configured repository, and the row
// has to say which one -- guessing from Options.Repo would open the wrong
// pull request.
type Notification struct {
	// Reason is the badge `antler log` prints: NEW or UPD for a change since the
	// last look, WAIT for a pull request quiet on somebody else, YOU for one
	// quiet on you.
	Reason string
	Label  string
	Title  string
	// Why is what `antler log` prints under the row, one line per entry: the
	// status or approvals and how long ago it moved, or who owes the move and
	// for how long. Built by internal/cli, in that command's own words.
	Why      []string
	IssueKey string
	Repo     forge.RepoRef
	PR       *forge.PullRequest
	// Org is the bound organisation this row was read from, "" for the
	// acting one. Its PR and key are that organisation's, so the row is
	// seeded, opened and written through forOrg(Org) and never through the
	// root: two organisations can each have a PROJ/repo-one#823.
	Org string
	// Needs is why the Overview's Needs-you widget lists this row --
	// "review" (a pull request whose ball is yours), "reply" (activity on
	// one you authored since you last looked) or "assigned" (an issue newly
	// yours) -- and "" for a row that needs nothing of you. Decided in
	// internal/cli (notifNeeds); this package only draws and counts it.
	Needs string
	// Since is when the thing the row needs you for happened, for the
	// widget's age cell. Zero when internal/cli has no time for it.
	Since time.Time
}

// NotificationReport is one load of a notifications section.
type NotificationReport struct {
	Rows []Notification
	// NoMarks says the state holds no seen mark at all -- nothing has ever
	// been marked, or the file could not be read, which degrades to empty
	// ("bookkeeping never fails a read"). Every row is then NEW, which is the
	// true answer and also the one that most needs saying: a list of
	// everything in scope reads as a busy day otherwise.
	NoMarks bool
	// Notes are what the report would have printed to stderr: a watched
	// entity that could not be read, a state file that was ignored. The
	// program owns the alt screen, so stderr is not a place to say anything.
	Notes []string
	// NoFeed says this organisation's code host has no activity feed, so no
	// row can be a "reply": the Needs-you widget says so rather than letting
	// an empty list read as nobody having replied.
	NoFeed bool
}

var errNoNotifications = errors.New("this dashboard has no notifications reader, so a notifications section has nothing to list")

// notificationColumns is the reason badge, the entity, its title.
var notificationColumns = []column{
	{Name: "reason", Width: 4},
	{Name: "label", MinWidth: 8},
	{Name: "title"},
}

// reasonStyles colour a row by its reason, `antler log`'s own colours in this
// package's theme: new is green, updated and waiting on others yellow, waiting
// on you the one that asks for attention.
var reasonStyles = map[string]string{"NEW": "ok", "UPD": "warn", "WAIT": "warn", "YOU": "attention"}

// notificationRows draws a report. A row's payload is the payload the same
// entity carries on every other list -- sectionPR, issuePick -- so `o`, `y`,
// the write hints and Enter all treat it exactly as they treat it anywhere
// else, and nothing here needs its own arm in any of them.
//
// The rows that are not entities -- no marks yet, nothing to report, a note --
// are one short cell each, because the list pane is half the screen (width/2) and
// a sentence would be cut mid-word. Each carries its whole sentence as a
// notificationNote, which the detail pane shows when the cursor is on it; the
// cursor starts there, so the explanation is the first thing on screen.
func notificationRows(r NotificationReport) []listRow {
	var out []listRow
	note := func(cell, text string) {
		out = append(out, listRow{Cells: []string{"  " + cell}, Style: "dim", Payload: notificationNote{Text: text}})
	}
	if r.NoMarks && len(r.Rows) > 0 {
		note("no seen marks yet: all NEW", "Nothing has been marked seen yet -- or the state file could not be read, "+
			"which reads as empty -- so everything in scope is NEW. `antler log --seen` marks it all; opening one "+
			"with `antler issue` or `antler pr` in a terminal marks that one. Nothing in antler tui marks anything.")
	}
	for _, n := range r.Rows {
		row := listRow{Cells: []string{n.Reason, n.Label, n.Title}, Style: reasonStyles[n.Reason]}
		switch {
		case n.PR != nil:
			row.Payload = sectionPR{Org: n.Org, Repo: n.Repo, PR: *n.PR}
		case n.IssueKey != "":
			row.Payload = issuePick{Org: n.Org, Key: n.IssueKey}
		}
		out = append(out, row)
	}
	if len(r.Rows) == 0 {
		note("nothing new, nothing waiting", "Nothing in scope of `antler log` has changed since you last looked, "+
			"and nothing has sat quiet past its threshold.")
	}
	for _, n := range r.Notes {
		note("note: "+n, n)
	}
	return out
}

// notificationNote is a row of a notifications section that names no entity,
// carrying the sentence its one short cell had no room for.
type notificationNote struct{ Text string }

// loadNotificationSection is one call of Options.Notifications. Every pull
// request it lists seeds its own overview, as a code section's listing does,
// so resting the cursor on a row asks nothing more of the host -- under its
// own organisation's key, because another organisation's #823 is not ours.
func loadNotificationSection(opts Options, s config.Section, k cacheKey) tea.Msg {
	if opts.Notifications == nil {
		return loadedMsg{key: k, err: errNoNotifications}
	}
	rep, err := opts.Notifications(context.Background(), s.Limit)
	if err != nil {
		return loadedMsg{key: k, err: err}
	}
	var seed []seeded
	for _, n := range rep.Rows {
		if n.PR != nil {
			seed = append(seed, prSeeds(n.Org, n.Repo, []forge.PullRequest{*n.PR})...)
		}
	}
	return loadedMsg{key: k, value: rep, seed: seed, org: opts.Org}
}

// notificationDetail is the detail an entity has on any other list, headed by
// why it is on this one -- which is the one thing the other lists cannot say.
//
// The why is looked up in the cached report by the row's own payload rather
// than carried in it, because the payload has to be the ordinary sectionPR or
// issuePick for every other key to treat the row as it treats that entity
// anywhere else.
//
// Each row is rendered with its OWN organisation's Options, resolved per call
// because a row's organisation varies down the list; a row whose organisation
// this TUI holds nothing for says so rather than being read through the root.
func notificationDetail(c *cache, opts Options, k cacheKey) func(any, int) (detail, detailFetch) {
	return func(payload any, width int) (detail, detailFetch) {
		var d detail
		var fetch detailFetch
		org := orgOfPayload(payload)
		ro, ok := opts.forOrg(org)
		if !ok {
			return detail{Title: "note", Text: fmt.Sprintf(noOrgOptions, shownOrg(org), shownOrg(org))}, nil
		}
		switch p := payload.(type) {
		case sectionPR:
			id := fmt.Sprintf("%d", p.PR.ID)
			d, fetch = prDetail(c, ro, p.Repo, func(any) string { return id })(payload, width)
		case issuePick:
			d, fetch = issueDetail(c, ro)(payload, width)
		case notificationNote:
			return detail{Title: "note", Text: p.Text}, nil
		default:
			return detail{}, nil
		}
		v, _, _ := c.get(k)
		rep, _ := v.(NotificationReport)
		return withWhy(d, whyFor(rep, payload)), fetch
	}
}

// whyFor is the report's own lines for the row a payload names. The
// organisation is part of the match: the acting #823 and another
// organisation's #823 are two rows with two whys.
func whyFor(rep NotificationReport, payload any) []string {
	for _, n := range rep.Rows {
		switch p := payload.(type) {
		case sectionPR:
			if n.PR != nil && n.Org == p.Org && n.Repo == p.Repo && n.PR.ID == p.PR.ID {
				return append([]string{n.Reason}, n.Why...)
			}
		case issuePick:
			if n.Org == p.Org && n.IssueKey == p.Key {
				return append([]string{n.Reason}, n.Why...)
			}
		}
	}
	return nil
}

// withWhy puts the why above whatever the entity's own renderer produced, in
// the shape that renderer chose. A prewrapped detail is left alone: its spans
// index its rows, and a line inserted above them would aim every one at the
// wrong row. None of the two renderers used here produces one today.
func withWhy(d detail, why []string) detail {
	if len(why) == 0 || d.Prewrapped {
		return d
	}
	head := strings.Join(why, " · ")
	if d.Rows != nil {
		rows := []markup.Row{{Text: head, Style: "meta"}, {Text: ""}}
		d.Rows = append(rows, d.Rows...)
		return d
	}
	d.Text = head + "\n\n" + d.Text
	return d
}

// enterNotification opens the entity's own screen, the one Enter reaches from
// any other list -- which is what "opening it behaves exactly as it does
// today" comes to.
//
// The screen opened is the row's own organisation's, so everything done from
// it -- its reads, its keys, its writes -- is that organisation's too.
func enterNotification(c *cache, opts Options) func(any) tea.Cmd {
	return func(payload any) tea.Cmd {
		org := orgOfPayload(payload)
		ro, ok := opts.forOrg(org)
		if !ok {
			return say(fmt.Sprintf(noOrgOptions, shownOrg(org), shownOrg(org)))
		}
		switch p := payload.(type) {
		case sectionPR:
			return push(prScreen(c, ro, p.Repo, fmt.Sprintf("%d", p.PR.ID)))
		case issuePick:
			return enterIssue(c, ro)(payload)
		}
		return nil
	}
}
