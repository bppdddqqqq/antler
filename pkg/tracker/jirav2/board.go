package jirav2

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// The board reads go to Jira Software's agile API, /rest/agile/1.0.
//
// Every request and every field read below was MEASURED on a live Jira Data
// Center server on 2026-11-12, read-only: the published shape is not evidence
// in this repo (Atlassian's own document lists a /search that answers 410), so
// each read was checked against what the server sent, and the recordings
// under tests/fixtures/replay/boards are that traffic, anonymised. Where the
// server disagreed with the published shape the code says so at the read, in
// a "Measured" comment; docs/architecture/rails.md lists every answer. Each
// read goes through JSONRaw, so LastRaw() is the last board response, as it
// is for every other read here.

// boardPath is one board's root. The paths here are spelled as literals,
// never through a package constant: internal/conformance reconstructs each
// request's template from the source, and an identifier it cannot read
// turns the whole path into a wildcard nobody can check.
func boardPath(board int64) string {
	return "/rest/agile/1.0/board/" + strconv.FormatInt(board, 10)
}

// wireBoardList is GET /rest/agile/1.0/board. Total is *int for the reason
// wireSearchPage's is: an absent total is not zero.
//
// Measured (2026-11-12, Data Center): a listing's items carry id, name, type
// and self, and NO location -- not one board of a project's listing had one,
// and the board configuration carries none either. Location is still read,
// because the published shape has it and a deployment that sends it is then
// filtered correctly; on Data Center ProjectKey stays "" and every board the
// server lists for projectKeyOrId counts as the project's.
type wireBoardList struct {
	Values []struct {
		ID       int64  `json:"id"`
		Name     string `json:"name"`
		Type     string `json:"type"`
		Location *struct {
			ProjectKey string `json:"projectKey"`
		} `json:"location"`
	} `json:"values"`
	Total *int `json:"total"`
}

// Boards lists one project's boards. A project is required, and refused
// before any request without one: the unscoped list is every board on the
// server, which is never what a caller asking about its project meant.
func (a *Adapter) Boards(ctx context.Context, project string, limit int) ([]tracker.Board, int, error) {
	if project == "" {
		return nil, 0, fmt.Errorf("a board list needs a project")
	}
	q := url.Values{
		"projectKeyOrId": {project},
		"maxResults":     {strconv.Itoa(limit)},
	}
	var w wireBoardList
	raw, _, err := a.c.JSONRaw(ctx, "/rest/agile/1.0/board", q, &w)
	if err != nil {
		return nil, 0, err
	}
	a.lastRaw = raw
	out := make([]tracker.Board, len(w.Values))
	for i, v := range w.Values {
		out[i] = tracker.Board{ID: v.ID, Name: v.Name, Type: v.Type}
		if v.Location != nil {
			out[i].ProjectKey = v.Location.ProjectKey
		}
	}
	return out, totalOr(w.Total, len(out)), nil
}

// totalOr is the server's total, or n when it sent none -- what Search
// reports on Data Center for the same absence.
func totalOr(total *int, n int) int {
	if total != nil {
		return *total
	}
	return n
}

// wireBoardConfig is GET /rest/agile/1.0/board/<id>/configuration. Measured
// (2026-11-12, Data Center): it carries the board's name and type, a status
// id is a JSON string, subQuery.query is present on the kanban board only,
// and a column can hold no status at all (a kanban board's Backlog column).
type wireBoardConfig struct {
	Name         string `json:"name"`
	Type         string `json:"type"`
	ColumnConfig struct {
		Columns []struct {
			Name     string `json:"name"`
			Statuses []struct {
				ID string `json:"id"`
			} `json:"statuses"`
		} `json:"columns"`
	} `json:"columnConfig"`
	SubQuery *struct {
		Query string `json:"query"`
	} `json:"subQuery"`
}

// BoardConfig reads a board's columns in the server's order, each with the
// status ids it holds, and a kanban board's sub-query.
func (a *Adapter) BoardConfig(ctx context.Context, board int64) (tracker.BoardConfig, error) {
	var w wireBoardConfig
	raw, _, err := a.c.JSONRaw(ctx, boardPath(board)+"/configuration", nil, &w)
	if err != nil {
		return tracker.BoardConfig{}, err
	}
	a.lastRaw = raw
	cfg := tracker.BoardConfig{Name: w.Name, Type: w.Type, Columns: make([]tracker.BoardColumn, len(w.ColumnConfig.Columns))}
	for i, c := range w.ColumnConfig.Columns {
		ids := make([]string, len(c.Statuses))
		for j, s := range c.Statuses {
			ids[j] = s.ID
		}
		cfg.Columns[i] = tracker.BoardColumn{Name: c.Name, StatusIDs: ids}
	}
	if w.SubQuery != nil {
		cfg.SubQuery = w.SubQuery.Query
	}
	return cfg, nil
}

type wireSprintList struct {
	Values []struct {
		ID        int64  `json:"id"`
		Name      string `json:"name"`
		State     string `json:"state"`
		StartDate string `json:"startDate"`
		EndDate   string `json:"endDate"`
	} `json:"values"`
}

// ActiveSprints reads a board's active sprints. A board can have more than
// one on a server with parallel sprints enabled, so this is a list.
func (a *Adapter) ActiveSprints(ctx context.Context, board int64) ([]tracker.Sprint, error) {
	return a.sprints(ctx, board, "active")
}

func (a *Adapter) sprints(ctx context.Context, board int64, state string) ([]tracker.Sprint, error) {
	var w wireSprintList
	raw, _, err := a.c.JSONRaw(ctx, boardPath(board)+"/sprint", url.Values{"state": {state}}, &w)
	if err != nil {
		return nil, err
	}
	a.lastRaw = raw
	out := make([]tracker.Sprint, len(w.Values))
	for i, v := range w.Values {
		out[i] = tracker.Sprint{
			ID: v.ID, Name: v.Name, State: v.State,
			Start: parseAgileTime(v.StartDate), End: parseAgileTime(v.EndDate),
		}
	}
	return out, nil
}

// parseAgileTime reads a sprint date. Measured (2026-11-12, Data Center):
// sprint dates are RFC 3339 with milliseconds and a colon in the offset
// (2006-01-02T15:04:05.000-07:00), unlike an issue's `updated`, which has no
// colon. RFC 3339 is tried first for that reason; Jira's issue layout stays
// as the fallback. An empty or unreadable date is zero, which tracker.Sprint
// documents as "absent": a sprint that cannot say when it ends still lists.
func parseAgileTime(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.000-0700"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

// QuickFilters is refused, by name and before any request. Measured
// (2026-11-12, Data Center): GET /rest/agile/1.0/board/<id>/quickfilter
// answered 404 for a board whose configuration and sprints had just answered
// 200, and the vendored jira-dc-11.json lists no such path -- the endpoint is
// Cloud's. Asking anyway would spend a request to learn a 404 that reads as
// "no such board". Boards are declared on Data Center only, so no deployment
// this adapter reads boards on has the endpoint.
func (a *Adapter) QuickFilters(context.Context, int64) ([]tracker.QuickFilter, error) {
	return nil, tracker.ErrNoQuickFilters
}

// BoardIssues reads a board's issues, or one sprint's, asking for the same
// fields a search does plus the caller's extra ids. Each issue is decoded as
// a search result is (wireIssue.toIssue, extraFieldText), and keeps its
// status id, which is what places it in a column.
//
// A JQL is refused when the tracker has not declared FeatureRawQuery, in
// Search's own words, for Search's reason: an ignored query answers a
// different question than the one asked.
func (a *Adapter) BoardIssues(ctx context.Context, q tracker.BoardIssueQuery, limit int) ([]tracker.BoardCard, int, error) {
	return a.boardCards(ctx, q, false, limit)
}

// boardCards reads one of a board's three issue lists -- all of it, one
// sprint's, the backlog's -- which take the same parameters and answer in the
// same shape.
func (a *Adapter) boardCards(ctx context.Context, q tracker.BoardIssueQuery, backlog bool, limit int) ([]tracker.BoardCard, int, error) {
	if q.JQL != "" && !a.Capabilities().Can(tracker.FeatureRawQuery) {
		return nil, 0, fmt.Errorf("this tracker cannot run a raw query")
	}
	// Each field once: a caller's extra field can already be one a search
	// asks for (the board-activity read once added `updated`, and the request
	// then carried it twice).
	fields := append([]string{}, searchFields...)
	for _, f := range q.Fields {
		if !slices.Contains(fields, f) {
			fields = append(fields, f)
		}
	}
	params := url.Values{
		"fields":     {strings.Join(fields, ",")},
		"maxResults": {strconv.Itoa(limit)},
	}
	if q.JQL != "" {
		params.Set("jql", q.JQL)
	}
	// A call site each rather than one path variable, so the conformance walk
	// sees every template.
	var w wireSearchPage
	var raw []byte
	var err error
	switch {
	case backlog:
		raw, _, err = a.c.JSONRaw(ctx, boardPath(q.Board)+"/backlog", params, &w)
	case q.Sprint != 0:
		raw, _, err = a.c.JSONRaw(ctx,
			boardPath(q.Board)+"/sprint/"+strconv.FormatInt(q.Sprint, 10)+"/issue", params, &w)
	default:
		raw, _, err = a.c.JSONRaw(ctx, boardPath(q.Board)+"/issue", params, &w)
	}
	if err != nil {
		return nil, 0, err
	}
	a.lastRaw = raw
	// The extra fields' values are any JSON shape, so they are read from a
	// generic decode of the same bytes, as Search does.
	var generic struct {
		Issues []map[string]any `json:"issues"`
	}
	if len(q.Fields) > 0 {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		if err := dec.Decode(&generic); err != nil {
			return nil, 0, err
		}
	}
	host := a.c.Host()
	out := make([]tracker.BoardCard, len(w.Issues))
	for i := range w.Issues {
		out[i] = tracker.BoardCard{Issue: *w.Issues[i].toIssue(host), StatusID: w.Issues[i].Fields.Status.ID}
		if len(q.Fields) > 0 && i < len(generic.Issues) {
			out[i].Issue.Extra = extraFieldText(generic.Issues[i], q.Fields)
		}
	}
	return out, totalOr(w.Total, len(out)), nil
}
