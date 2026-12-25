package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/bppdddqqqq/antler/internal/jira"
	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/internal/tui"
	pkgclient "github.com/bppdddqqqq/antler/pkg/client"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// antler tui's Jira boards (Plan 4): the slot a project's issue list would
// have, filled before the program starts with up to three of the boards
// holding an open issue of yours, and the four seams a board tab, the Boards
// picker, the quick-filter picker and a card's CI word read through. Every
// one of them reads the way `antler board` does -- boardActivityOf and
// rankBoards for the slot, readBoard for a board -- so the tab and the
// command cannot disagree about a board.

// jiraBoardTabsMax is how many boards the slot holds. More would push the
// repository tabs off a narrow tab row; the rest are a Boards pick away.
const jiraBoardTabsMax = 3

// jiraBoardSlotDeadline bounds the whole slot -- every organisation the
// project binds shares it -- because it is read before the alt screen opens
// and the program must start whatever the board server does. A var only so a
// test can shorten it rather than wait five seconds.
var jiraBoardSlotDeadline = 5 * time.Second

// jiraBoardSlot is what an organisation's issue-list slot holds: board tabs
// in rank order, or none (the plain issue list), and a sentence for `?`.
type jiraBoardSlot struct {
	Tabs []tui.JiraBoardRef
	Note string
}

// tuiBoardReader is boardReaderOf's answer without its refusal: the TUI only
// asks whether an organisation has boards, and one that has none is simply
// handed no board seam -- its tab stays the issue list, and nothing is said.
func tuiBoardReader(issues tracker.Issues) tracker.BoardReader {
	if issues == nil {
		return nil
	}
	br, err := boardReaderOf(issues, config.Source{})
	if err != nil {
		return nil
	}
	return br
}

// jiraBoardSlotFor is the slot's read for one organisation, sent only when
// called. nil when the tracker has no boards or the issues role names no
// project, since a project's boards are what it ranks.
//
// It writes nothing to stderr: it runs before the alt screen, where a line
// would land on the primary screen (#139). What it has to say is its Note.
func (e *Env) jiraBoardSlotFor(issues tracker.Issues, project string) func(context.Context) jiraBoardSlot {
	br := tuiBoardReader(issues)
	if br == nil || project == "" {
		return nil
	}
	return func(ctx context.Context) jiraBoardSlot {
		failed := func(err error) jiraBoardSlot {
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				err = fmt.Errorf("no answer within %s", jiraBoardSlotDeadline)
			}
			return jiraBoardSlot{Note: fmt.Sprintf("note: antler could not read %s's boards: %s; showing its issue list instead.",
				project, render.Line(err.Error()))}
		}
		boards, _, err := br.Boards(ctx, project, boardListLimit)
		if err != nil {
			return failed(err)
		}
		// Measured (2026-11-12, Data Center): boards carry no location, so
		// boardLocated keeps every listed board.
		located := boardLocated(project, boards)
		act, err := boardActivityOf(ctx, br, located)
		// A deadline that passed mid-ranking leaves an order nobody chose:
		// the boards it never reached might have outranked the ones it did.
		if err != nil && ctx.Err() != nil {
			return failed(err)
		}
		// One board's activity failing costs that board and the ones after
		// it, not the ones already ranked (boardActivityOf's partial map).
		ranked := rankBoards(located, act)
		if len(ranked) == 0 {
			if err != nil {
				return failed(err)
			}
			return jiraBoardSlot{Note: fmt.Sprintf("note: no board in %s holds an open issue assigned to you; the 1 menu's Boards lists them.", project)}
		}
		var slot jiraBoardSlot
		for _, b := range ranked[:min(len(ranked), jiraBoardTabsMax)] {
			slot.Tabs = append(slot.Tabs, tui.JiraBoardRef{ID: b.ID, Name: boardTabName(b.Board), Type: b.Type})
		}
		if err != nil {
			slot.Note = fmt.Sprintf("note: antler could not read every one of %s's boards: %s; the board tabs are the ones it could rank.",
				project, render.Line(err.Error()))
		}
		return slot
	}
}

// boardTabName is a board's tab title: its name on one line -- a server's
// text, and tui.hide matches the label the tab row draws -- or "Board <id>"
// when that leaves nothing, since a tab with no title cannot be told apart,
// hidden by name, or seen at all.
func boardTabName(b tracker.Board) string {
	if n := strings.TrimSpace(render.Line(b.Name)); n != "" {
		return n
	}
	return fmt.Sprintf("Board %d", b.ID)
}

// boardPoints resolves the story-points field for every board load of one
// organisation through ONE Jira client. Building the client reads the
// credential (a vault read, a keychain subprocess, a decrypt), which a
// command does once but antler tui would do on every load and refresh. The
// Fields is kept rather than the id it answered, so a lookup that failed
// once is asked again on the next load without building the client again.
// The mutex covers the lookup too: Fields' loaded map is not safe for two
// board loads at once.
type boardPoints struct {
	e  *Env
	mu sync.Mutex
	f  *jira.Fields
}

func (p *boardPoints) id(ctx context.Context) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.f == nil {
		_, f, err := p.e.jiraClient()
		if err != nil {
			return "" // no points is still a board; retried next load
		}
		p.f = f
	}
	id, err := p.f.ID(ctx, boardPointsField)
	if err != nil {
		return ""
	}
	return id
}

// tuiJiraBoard is the board tab's read: the board as `antler board show`
// assembles it, then every repository's pull requests ONCE, shared by every
// card -- one list per repository per load, never one per card. A PR list
// that fails costs the links and says so in PRsErr; the board still lands.
func (e *Env) tuiJiraBoard(issues tracker.Issues, code forge.Code, repos []forge.RepoRef) func(context.Context, int64, int64) (tui.JiraBoardView, error) {
	br := tuiBoardReader(issues)
	if br == nil {
		return nil
	}
	points := &boardPoints{e: e}
	return func(ctx context.Context, board, quickFilter int64) (tui.JiraBoardView, error) {
		doc, err := e.readBoard(ctx, br, board, boardRead{QuickFilter: quickFilter, Limit: boardIssueLimit, PointsID: points.id})
		if err != nil {
			return tui.JiraBoardView{}, err
		}
		var listed []listedPR
		prsErr := ""
		if code != nil {
			for _, ref := range repos {
				prs, err := code.PRs(ctx, ref, forge.PRFilter{State: "all", Limit: issuePRLimit})
				if err != nil {
					// A half-read list links nothing: the open pull request
					// a card should link may be in the repository that
					// failed, and a merged one standing in for it would be a
					// wrong answer drawn as a right one.
					listed, prsErr = nil, err.Error()
					break
				}
				for _, p := range prs {
					listed = append(listed, listedPR{Repo: ref, PR: p})
				}
			}
		}
		// A cancelled load is not a board with no links: the TUI drops a
		// cancellation rather than caching it.
		if err := ctx.Err(); err != nil {
			return tui.JiraBoardView{}, err
		}
		v := jiraBoardViewFrom(doc, listed)
		v.PRsErr = prsErr
		return v, nil
	}
}

// jiraBoardViewFrom is a board as the TUI draws it: boardDoc's columns, each
// card with the pull request linked to it.
func jiraBoardViewFrom(doc boardDoc, listed []listedPR) tui.JiraBoardView {
	v := tui.JiraBoardView{
		Board:    tui.JiraBoardRef{ID: doc.Board.ID, Name: doc.Board.Name, Type: doc.Board.Type},
		NoSprint: doc.NoSprint,
		Unplaced: len(doc.Unplaced),
		Total:    doc.Total,
		Columns:  make([]tui.JiraColumn, len(doc.Columns)),
	}
	if s := doc.Sprint; s != nil {
		v.Sprint, v.SprintEnds, v.SprintsMore = s.Name, s.End, doc.SprintsMore
	}
	if doc.Filter != nil {
		v.Filter = doc.Filter.Name
	}
	for i, c := range doc.Columns {
		col := tui.JiraColumn{Name: c.Name, Cards: make([]tui.JiraCard, 0, len(c.Issues))}
		for _, d := range c.Issues {
			card := tui.JiraCard{
				Issue: tracker.Issue{Key: d.Key, Summary: d.Summary, Status: d.Status, Type: d.Type,
					Assignee: d.Assignee, Updated: d.Updated},
				Points: d.Points,
			}
			card.PR, card.PRMore = linkedPR(d.Key, listed)
			col.Cards = append(col.Cards, card)
		}
		v.Columns[i] = col
	}
	return v
}

// linkedPR is the pull request a card links to among those naming its key,
// by `issue --pr`'s rule (prMentionsIssue), and how many more name it.
// Decision 16: an open one before any other -- the work in flight -- and
// among equals the newest. Newest is the higher id within one repository,
// where ids count up, but the later Updated across two: each repository
// counts its own ids, so repo-two's #40 says nothing against repo-one's #9.
func linkedPR(key string, listed []listedPR) (*tui.JiraCardPR, int) {
	var best *listedPR
	n := 0
	for i := range listed {
		l := &listed[i]
		if !pkgclient.PRMentionsIssue(l.PR, key) {
			continue
		}
		n++
		if best == nil || newerLink(*l, *best) {
			best = l
		}
	}
	if best == nil {
		return nil, 0
	}
	approvals, _ := overviewApprovals(best.PR.Reviewers)
	return &tui.JiraCardPR{Repo: best.Repo, PR: best.PR, Approvals: approvals}, n - 1
}

// newerLink reports whether a beats b as a card's linked pull request.
func newerLink(a, b listedPR) bool {
	if ao, bo := a.PR.State == "open", b.PR.State == "open"; ao != bo {
		return ao
	}
	if a.Repo == b.Repo {
		return a.PR.ID > b.PR.ID
	}
	if !a.PR.Updated.Equal(b.PR.Updated) {
		return a.PR.Updated.After(b.PR.Updated)
	}
	return false // a tie across repositories keeps the first listed
}

// tuiJiraBoards is the Boards picker's list: the project's boards, located
// as `board list` locates them. nil without boards or a project.
func (e *Env) tuiJiraBoards(issues tracker.Issues, project string) func(context.Context) ([]tui.JiraBoardRef, error) {
	br := tuiBoardReader(issues)
	if br == nil || project == "" {
		return nil
	}
	return func(ctx context.Context) ([]tui.JiraBoardRef, error) {
		boards, _, err := br.Boards(ctx, project, boardListLimit)
		if err != nil {
			return nil, err
		}
		located := boardLocated(project, boards)
		out := make([]tui.JiraBoardRef, len(located))
		for i, b := range located {
			out[i] = tui.JiraBoardRef{ID: b.ID, Name: b.Name, Type: b.Type}
		}
		return out, nil
	}
}

// tuiJiraQuickFilters is one board's quick filters, for the F picker. nil
// without boards, and nil where boardQuickFiltersServed says the adapter can
// have none (jirav2, Data Center), so the TUI never offers an `F filter` hint
// that can only answer "none".
func (e *Env) tuiJiraQuickFilters(issues tracker.Issues) func(context.Context, int64) ([]tui.JiraQuickFilter, error) {
	br := tuiBoardReader(issues)
	if br == nil {
		return nil
	}
	if !boardQuickFiltersServed(issues) {
		return nil
	}
	return func(ctx context.Context, board int64) ([]tui.JiraQuickFilter, error) {
		fs, err := br.QuickFilters(ctx, board)
		if err != nil {
			return nil, err
		}
		out := make([]tui.JiraQuickFilter, len(fs))
		for i, f := range fs {
			out[i] = tui.JiraQuickFilter{ID: f.ID, Name: f.Name}
		}
		return out, nil
	}
}

// tuiPRCI is a card's pull request's CI word, the Overview's word for the
// build of its head (prHeadBuild, judged as `antler pr` judges it). "" for
// a repository the ci source does not join for pull requests, which is no CI
// link rather than a failure; "unavailable: <reason>" when CI could not answer,
// since the word is all a card shows of it. nil without a CI source.
func (e *Env) tuiPRCI(src *tuiCISource) func(context.Context, forge.RepoRef, forge.PullRequest) (string, error) {
	if src == nil {
		return nil
	}
	return func(ctx context.Context, repo forge.RepoRef, pr forge.PullRequest) (string, error) {
		repoArg := ciRepoArg(repo, listedSlug(listedPR{Repo: repo, PR: pr}))
		// Join, not PRJob: a server that keeps a pull request's builds in no
		// single job answers PRJob nil while the repository is joined.
		if j, err := src.rb.Join(repoArg); err != nil || !j.PullRequests {
			return "", nil
		}
		b := prHeadBuild(ctx, src.c, src.rb, repoArg, &pr)
		// A cancelled read is handed back as one, so the TUI drops it rather
		// than caching "unavailable" for a card nobody is looking at.
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if b != nil && b.State == "unavailable" {
			return "unavailable: " + b.Reason, nil
		}
		return overviewCIWord(b), nil
	}
}
