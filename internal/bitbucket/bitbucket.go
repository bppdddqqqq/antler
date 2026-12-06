// Package bitbucket holds the pure helpers the Bitbucket read commands share.
//
// Nothing here makes a request: the client lives in pkg/transport, and these
// are the shapes and rules that would otherwise be spelled out twice.
package bitbucket

import (
	"fmt"
	"net/url"
	"strconv"
)

// Base is the repository path every call hangs off.
func Base(project, repo string) string {
	return fmt.Sprintf("/rest/api/1.0/projects/%s/repos/%s", project, repo)
}

// AddUserPairs narrows a pull-request listing to an author, a reviewer, or
// both, as Bitbucket's indexed role.N/username.N pairs -- which it ANDs.
//
// Numbered from 1 in a fixed order, author first. An author alone is
// role.1=AUTHOR, the request --mine has always sent, so every recorded listing
// in the replay corpus stays reachable; a reviewer alone is role.1=REVIEWER,
// the spelling measured on its own. Every shape here was measured against a
// real server (#150, tests/fixtures/prfilter/cases.json). The adapter and
// --json-raw both build the request through this, because the escape hatch
// promises the same listing the command makes.
func AddUserPairs(q url.Values, author, reviewer string) {
	n := 0
	for _, p := range []struct{ role, login string }{{"AUTHOR", author}, {"REVIEWER", reviewer}} {
		if p.login == "" {
			continue
		}
		n++
		q.Set("role."+strconv.Itoa(n), p.role)
		q.Set("username."+strconv.Itoa(n), p.login)
	}
}

// URL is the browser link for a pull request.
func URL(host, project, repo string, id int64) string {
	return fmt.Sprintf("https://%s/projects/%s/repos/%s/pull-requests/%d", host, project, repo, id)
}

// State maps a user-facing state to the API state and a client-side draft
// filter. A draft is an OPEN pull request with a flag, not a state of its own,
// so the filter is applied here and the fetch limit therefore applies *before*
// it -- asking for ten drafts fetches ten open PRs and keeps the drafts.
type State struct {
	API   string
	Draft *bool // nil: no filtering. true: drafts only. false: exclude drafts.
}

func boolp(b bool) *bool { return &b }

// Closed is the pseudo-state meaning merged plus declined, which the API has no
// single name for.
const Closed = "__CLOSED__"

var states = map[string]State{
	"open":       {"OPEN", boolp(false)},
	"draft":      {"OPEN", boolp(true)},
	"draft+open": {"OPEN", nil},
	"open+draft": {"OPEN", nil},
	"all-open":   {"OPEN", nil},
	"merged":     {"MERGED", nil},
	"declined":   {"DECLINED", nil},
	"closed":     {Closed, nil},
	"all":        {"ALL", nil},
}

// LookupState resolves a user-facing state name.
func LookupState(name string) (State, bool) {
	s, ok := states[name]
	return s, ok
}

// StateNames are the accepted names, sorted, for the error message.
func StateNames() []string {
	out := make([]string, 0, len(states))
	for k := range states {
		out = append(out, k)
	}
	// sorted for a stable message
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// ApprovalSummary counts a pull request's reviewer statuses.
func ApprovalSummary(reviewers []any) (approved, needsWork, total int) {
	for _, raw := range reviewers {
		r, _ := raw.(map[string]any)
		switch r["status"] {
		case "APPROVED":
			approved++
		case "NEEDS_WORK":
			needsWork++
		}
		total++
	}
	return approved, needsWork, total
}

// ApprovalText is the one-line summary the listings print.
func ApprovalText(reviewers []any) string {
	approved, needs, total := ApprovalSummary(reviewers)
	if total == 0 {
		return "no reviewers"
	}
	out := fmt.Sprintf("%d/%d approved", approved, total)
	if needs > 0 {
		out += fmt.Sprintf(", %d needs-work", needs)
	}
	return out
}

// UserState is live / dead / unknown.
//
// A removed account keeps its login but loses its mail address, and Bitbucket
// then rejects it as "not a user" -- with a 409 that kills a whole PR create.
// "unknown" is a login the directory will not resolve, which is not proof it is
// dead: some accounts the pull-request API accepts are invisible to /users, so
// this is a warning and never a refusal.
func UserState(u map[string]any) string {
	if u == nil {
		return "unknown"
	}
	active, hasActive := u["active"].(bool)
	if hasActive && !active {
		return "dead"
	}
	if mail, _ := u["emailAddress"].(string); mail == "" {
		return "dead"
	}
	return "live"
}
