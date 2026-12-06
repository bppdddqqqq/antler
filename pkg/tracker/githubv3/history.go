package githubv3

import (
	"context"
	"net/url"
	"strconv"

	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// historyPage is the one page History asks for: GitHub's largest.
const historyPage = 100

// wireEvent is one entry of GET /repos/{o}/{r}/issues/{n}/events.
//
// Measured on 2026-10-12: labeled carries label.name, referenced and merged a
// commit_id, sub_issue_added and parent_issue_added the other issue. assigned,
// renamed and milestoned were not present on any issue measured and are
// decoded as GitHub documents them; an event whose fields are absent still
// lands, under its own name, because the stamp and the actor are the point.
type wireEvent struct {
	Event     string    `json:"event"`
	Actor     *wireUser `json:"actor"`
	CreatedAt string    `json:"created_at"`
	CommitID  string    `json:"commit_id"`
	Label     *struct {
		Name string `json:"name"`
	} `json:"label"`
	Assignee  *wireUser `json:"assignee"`
	Milestone *struct {
		Title string `json:"title"`
	} `json:"milestone"`
	Rename *struct {
		From string `json:"from"`
		To   string `json:"to"`
	} `json:"rename"`
	StateReason string    `json:"state_reason"`
	SubIssue    *wireRefd `json:"sub_issue"`
	ParentIssue *wireRefd `json:"parent_issue"`
}

type wireRefd struct {
	Number int64 `json:"number"`
}

// item is the one field an event moved. GitHub records one move per event,
// so a Change from here always carries exactly one item.
func (e *wireEvent) item() tracker.ChangeItem {
	switch e.Event {
	case "labeled", "unlabeled":
		it := tracker.ChangeItem{Field: "label"}
		if e.Label != nil {
			it = sides(it, e.Event == "labeled", e.Label.Name)
		}
		return it
	case "assigned", "unassigned":
		it := tracker.ChangeItem{Field: "assignee"}
		if e.Assignee != nil {
			it = sides(it, e.Event == "assigned", e.Assignee.Login)
		}
		return it
	case "milestoned", "demilestoned":
		it := tracker.ChangeItem{Field: "milestone"}
		if e.Milestone != nil {
			it = sides(it, e.Event == "milestoned", e.Milestone.Title)
		}
		return it
	case "renamed":
		it := tracker.ChangeItem{Field: "title"}
		if e.Rename != nil {
			it.From, it.To = e.Rename.From, e.Rename.To
		}
		return it
	case "closed", "reopened":
		to := "open"
		if e.Event == "closed" {
			to = "closed"
			if e.StateReason != "" {
				to += " (" + e.StateReason + ")"
			}
		}
		return tracker.ChangeItem{Field: "state", To: to}
	}
	it := tracker.ChangeItem{Field: e.Event}
	switch {
	case e.CommitID != "":
		it.To = e.CommitID
	case e.SubIssue != nil:
		it.To = "#" + strconv.FormatInt(e.SubIssue.Number, 10)
	case e.ParentIssue != nil:
		it.To = "#" + strconv.FormatInt(e.ParentIssue.Number, 10)
	}
	return it
}

// sides puts a value on the To side for an addition and the From side for a
// removal, so "unassigned x" reads as assignee: x -> (none).
func sides(it tracker.ChangeItem, added bool, v string) tracker.ChangeItem {
	if added {
		it.To = v
	} else {
		it.From = v
	}
	return it
}

// History lists an issue's events, oldest first, from ONE page of a hundred.
//
// One page rather than every page, for Comments' reason: how much of
// somebody's rate budget to spend is the caller's decision, not this
// adapter's. GitHub sends no count, so a full page reports TotalUnknown --
// there may be more -- and a short one is the whole history, which is the
// one case where len() is the count.
func (a *Adapter) History(ctx context.Context, key string) ([]tracker.Change, int, error) {
	ref, err := a.parseKey(key)
	if err != nil {
		return nil, 0, err
	}
	base, err := ref.base()
	if err != nil {
		return nil, 0, err
	}
	v := url.Values{"per_page": {strconv.Itoa(historyPage)}}
	var page []wireEvent
	raw, _, err := a.c.JSONRaw(ctx, base+"/issues/"+url.PathEscape(ref.Number)+"/events", v, &page)
	if err != nil {
		return nil, 0, err
	}
	a.lastRaw = raw
	out := make([]tracker.Change, 0, len(page))
	for i := range page {
		e := &page[i]
		c := tracker.Change{When: e.CreatedAt, Items: []tracker.ChangeItem{e.item()}}
		if u := e.Actor.toUser(a.source); u != nil {
			c.Author = *u
		}
		out = append(out, c)
	}
	if len(page) >= historyPage {
		return out, TotalUnknown, nil
	}
	return out, len(out), nil
}
