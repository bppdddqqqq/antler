package jirav2

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"

	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// searchFields is the field list every search response is asked for, kept
// byte-identical to what internal/cli asked for before this adapter existed:
// dev/parity.py's replay fixtures are keyed on the request, so a field list
// that drifted by even one entry would leave every recorded response
// unreachable.
var searchFields = []string{"summary", "status", "issuetype", "assignee", "priority", "updated"}

// wireSearchPage is the POST /rest/api/2/search response envelope. Each
// entry of Issues decodes into the same wireIssue Issue and Attachments use;
// asking for fewer fields here just leaves the rest at their zero value,
// which is what a search result should show -- no description, no links, no
// subtasks, because searchFields never asked for them.
//
// Total is *int for the reason wireCommentPage's own is: distinguishing "the
// server didn't report a total" from "it reported zero".
type wireSearchPage struct {
	Issues []wireIssue `json:"issues"`
	Total  *int        `json:"total"`
}

// Search posts q.Raw as JQL to /rest/api/2/search, one request -- matching
// the Python implementation's own search_jql. antler jql, antler issues and antler mine all reach
// this through it, each having already turned its own flags into a JQL
// string before calling in: pkg/client's IssuesJQL and MineJQL build it,
// because turning a flag into a clause is not something this adapter should
// know about.
//
// limit reaches the request as maxResults, never as a slice bound applied to
// the response afterwards -- see tracker.Issues.Search's own doc comment for
// why silently ignoring -n this way is the trap forge.Code.Diff's
// contextLines fell into before it was made a parameter.
//
// A raw query against a tracker that has not declared FeatureRawQuery is
// refused outright rather than sent anyway or silently ignored: an ignored
// query answers a different question than the one asked, and a query sent
// regardless would be indistinguishable from a tracker that actually
// understood it. Data Center always declares the feature (see New), so this
// only fires when a test clears it to exercise the refusal.
func (a *Adapter) Search(ctx context.Context, q tracker.Query, limit int) ([]tracker.Issue, int, error) {
	if q.Raw != "" && !a.Capabilities().Can(tracker.FeatureRawQuery) {
		return nil, 0, fmt.Errorf("this tracker cannot run a raw query")
	}
	// A copy: appending to the package's own list would grow it for every
	// later search.
	fields := append(append([]string{}, searchFields...), q.Fields...)
	body := map[string]any{
		"jql":        q.Raw,
		"maxResults": limit,
		"fields":     fields,
	}
	var w wireSearchPage
	raw, err := a.c.PostJSON(ctx, a.searchPath(), body, &w)
	if err != nil {
		return nil, 0, err
	}
	a.lastRaw = raw
	// The extra fields' values are any JSON shape, so they are read from a
	// generic decode of the same bytes, as fetchIssue does for one issue.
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
	out := make([]tracker.Issue, len(w.Issues))
	for i := range w.Issues {
		out[i] = *w.Issues[i].toIssue(host)
		if len(q.Fields) > 0 && i < len(generic.Issues) {
			out[i].Extra = extraFieldText(generic.Issues[i], q.Fields)
			out[i].ExtraIDs = extraFieldIDs(generic.Issues[i], q.Fields)
		}
	}
	// Cloud's replacement endpoint reports NO total: its response keys are
	// exactly {issues, nextPageToken, isLast}. Reporting len(out) there is a
	// number that looks right and is wrong exactly when the answer matters --
	// "20 matching; showing 20" when there are thousands -- so an absent total
	// is reported as unknown, the same convention GitLab's missing X-Total
	// already established.
	total := TotalUnknown
	if w.Total != nil {
		total = *w.Total
	} else if !a.isCloud() {
		// Data Center has always sent one; if it ever does not, len(out) is
		// what this has always reported and no caller expects otherwise.
		total = len(out)
	}
	return out, total, nil
}

// TotalUnknown is what Search reports when the server did not say how many
// issues match. The value and the reasoning are GitLab's, reused deliberately:
// a second spelling of "we do not know" would be a second thing every caller
// has to learn. See tracker/gitlabv4.TotalUnknown.
const TotalUnknown = -1

// searchPath is where JQL is posted, and it is NOT the same endpoint on both
// deployments.
//
// Measured (P0, 2026-09-21, two tenants): POST /rest/api/2/search answers
// **HTTP 410 Gone** on Cloud with a migration notice, and so does
// /rest/api/3/search -- this is not a version difference, the endpoint is
// gone. POST /rest/api/2/search/jql answers 200. Data Center still serves
// /search, so this is per-source rather than a path change for everybody.
//
// It is the one place "Cloud is Data Center with a different wire format" is
// false: everything that searches -- antler jql, issues, mine, log's watched
// refresh and the TUI's issue screens -- breaks without this.
func (a *Adapter) searchPath() string {
	if a.isCloud() {
		return "/rest/api/2/search/jql"
	}
	return "/rest/api/2/search"
}
