package tui

import (
	"context"
	"fmt"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/markup"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// ---------- an issue's history, a pull request's activity ----------

// Each is a row of its own on the single-issue and single-pull-request
// screens, and never part of a list's preview: the activity read is the
// WHOLE stream, every page of it, so a preview would spend that on every row
// the cursor rests on. A row is asked for only when somebody goes to it.
//
// Both readers are optional, asked for by type assertion as the CLI asks
// for them, and the row is offered only where the reader AND the CLI's
// formatter are present -- a row that could only ever refuse is noise.

// historyOf is the tracker's history reader, or nil when it keeps none or
// there is no formatter to draw it with.
func historyOf(opts Options) tracker.HistoryReader {
	if opts.HistoryLines == nil {
		return nil
	}
	h, _ := opts.Issues.(tracker.HistoryReader)
	return h
}

// feedOf is historyOf for the code host's activity feed.
func feedOf(opts Options) forge.ActivityFeed {
	if opts.ActivityLine == nil {
		return nil
	}
	f, _ := opts.Code.(forge.ActivityFeed)
	return f
}

func issueHistoryKey(org, issueKey string) cacheKey {
	return scopedKey(org, "jira", "history", issueKey)
}

func prActivityKey(org string, repo forge.RepoRef, id string) cacheKey {
	return scopedKey(org, "code", "activity", repo.String(), id)
}

// issueHistory is what the history key caches: the page, and the server's
// own count beside it, -1 when it did not say.
type issueHistory struct {
	changes []tracker.Change
	total   int
}

func issueHistoryDetail(c *cache, opts Options, issueKey string) (detail, detailFetch) {
	k := issueHistoryKey(opts.Org, issueKey)
	if v, _, ok := c.get(k); ok {
		if err, failed := v.(error); failed {
			return detail{Title: issueKey, Text: "error: " + err.Error()}, nil
		}
		h, _ := v.(issueHistory)
		return renderIssueHistory(issueKey, h, opts.HistoryLines), nil
	}
	hr := historyOf(opts)
	return detail{Title: issueKey, Text: "loading..."}, loadOne(k, func(ctx context.Context) tea.Msg {
		changes, total, err := hr.History(ctx, issueKey)
		if err != nil {
			return loadedMsg{key: k, err: err}
		}
		return loadedMsg{key: k, value: issueHistory{changes, total}}
	})
}

// renderIssueHistory draws the changes oldest first, as the command prints
// them. The title carries the count the command's header does, so a page of
// a longer history never reads as the whole of it.
func renderIssueHistory(issueKey string, h issueHistory, lines func(tracker.Change) []string) detail {
	title := fmt.Sprintf("%s  %d of %d changes", issueKey, len(h.changes), h.total)
	if h.total < 0 {
		title = fmt.Sprintf("%s  %d changes; more may exist", issueKey, len(h.changes))
	}
	if len(h.changes) == 0 {
		return detail{Title: title, Rows: []markup.Row{{Text: "(no history)", Style: "muted"}}}
	}
	var rows []markup.Row
	for i, ch := range h.changes {
		if i > 0 {
			rows = append(rows, markup.Row{})
		}
		for j, line := range lines(ch) {
			style := ""
			if j == 0 {
				style = "heading"
			}
			rows = append(rows, markup.Row{Text: line, Style: style})
		}
	}
	return detail{Title: title, Rows: rows}
}

func prActivityDetail(c *cache, opts Options, repo forge.RepoRef, id string) (detail, detailFetch) {
	k := prActivityKey(opts.Org, repo, id)
	title := "#" + id + "  activity"
	if v, _, ok := c.get(k); ok {
		if err, failed := v.(error); failed {
			return detail{Title: title, Text: "error: " + err.Error()}, nil
		}
		evs, _ := v.([]forge.Activity)
		if len(evs) == 0 {
			return detail{Title: title, Rows: []markup.Row{{Text: "(no events)", Style: "muted"}}}, nil
		}
		rows := make([]markup.Row, 0, len(evs))
		for _, ev := range evs {
			rows = append(rows, markup.Row{Text: opts.ActivityLine(ev)})
		}
		return detail{Title: fmt.Sprintf("%s  %d events", title, len(evs)), Rows: rows}, nil
	}
	feed := feedOf(opts)
	return detail{Title: title, Text: "loading..."}, loadOne(k, func(ctx context.Context) tea.Msg {
		// The zero time is "every event", which is what the command reads
		// when it is given no --since.
		evs, err := feed.Feed(ctx, repo, id, time.Time{})
		if err != nil {
			return loadedMsg{key: k, err: err}
		}
		return loadedMsg{key: k, value: evs}
	})
}
