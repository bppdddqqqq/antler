package jirav2

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// Search returns (issues, total, error) rather than the brief's own
// (issues, error): Comments hit the identical "len() is not the total" gap
// one task earlier and was extended the same way for the same reason -- see
// tracker.Issues.Search's own doc comment. printIssues (internal/cli's
// shared jql/issues/mine renderer) prints the server's own total separately
// from how many issues fit on the page, and a two-value Search cannot carry
// it without internal/cli decoding the response a second time -- exactly
// what this abstraction exists to prevent.
func TestSearchPostsTheRawJQLAndTheLimit(t *testing.T) {
	a, bodies := bodyHarness(t, `{"issues":[{"key":"ABC-1","fields":{"summary":"It broke"}}]}`)
	iss, total, err := a.Search(context.Background(), tracker.Query{Raw: "project = ABC"}, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(iss) != 1 || iss[0].Key != "ABC-1" {
		t.Fatalf("issues = %+v", iss)
	}
	// No "total" in the canned body: falling back to len(issues), the same
	// rule Comments uses, so a source that omits the field is still usable.
	if total != 1 {
		t.Fatalf("total = %d, want 1 (fallback to len(issues))", total)
	}
	var sent struct {
		JQL        string `json:"jql"`
		MaxResults int    `json:"maxResults"`
	}
	if err := json.Unmarshal((*bodies)[0], &sent); err != nil {
		t.Fatal(err)
	}
	if sent.JQL != "project = ABC" {
		t.Fatalf("jql = %q", sent.JQL)
	}
	// The limit reaches the request. Slicing the response instead would
	// silently ignore every -n but the server's own page size.
	if sent.MaxResults != 5 {
		t.Fatalf("maxResults = %d, want 5", sent.MaxResults)
	}
}

// The server's own total is reported separately from len(issues) whenever it
// is present, even when a page was cut short by limit -- the exact case that
// would otherwise understate a busy project's real match count.
func TestSearchReportsTheServersOwnTotalNotLenOfThePage(t *testing.T) {
	a, _ := bodyHarness(t, `{"total":214,"issues":[{"key":"ABC-1","fields":{}}]}`)
	iss, total, err := a.Search(context.Background(), tracker.Query{Raw: "project = ABC"}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(iss) != 1 {
		t.Fatalf("issues = %+v", iss)
	}
	if total != 214 {
		t.Fatalf("total = %d, want 214", total)
	}
}

// A tracker that cannot honour Raw must say so rather than ignoring it: an
// ignored query answers a different question than the one asked.
func TestSearchRefusesRawWhenTheFeatureIsNotDeclared(t *testing.T) {
	a, _ := bodyHarness(t, `{"issues":[]}`)
	a.features = nil // simulate a tracker without FeatureRawQuery
	if _, _, err := a.Search(context.Background(), tracker.Query{Raw: "project = ABC"}, 5); err == nil {
		t.Fatal("a raw query against a tracker that cannot run one must be refused")
	}
}

// A custom field asked for by a query is requested with the base fields and
// rendered into each issue's Extra, as Issue does for one issue: a report over
// a story-point field is one search, not one fetch per issue. A field asked
// for and left unset on an issue is "" in Extra, never missing.
func TestSearchRequestsTheQuerysFieldsAndFillsEachIssuesExtra(t *testing.T) {
	a, bodies := bodyHarness(t, `{"issues":[
		{"key":"ABC-1","fields":{"summary":"one","customfield_10106":5}},
		{"key":"ABC-2","fields":{"summary":"two"}}]}`)
	iss, _, err := a.Search(context.Background(), tracker.Query{Raw: "project = ABC", Fields: []string{"customfield_10106"}}, 5)
	if err != nil {
		t.Fatal(err)
	}
	var sent struct {
		Fields []string `json:"fields"`
	}
	if err := json.Unmarshal((*bodies)[0], &sent); err != nil {
		t.Fatal(err)
	}
	if len(sent.Fields) != len(searchFields)+1 || sent.Fields[len(sent.Fields)-1] != "customfield_10106" {
		t.Fatalf("fields sent = %v", sent.Fields)
	}
	if got := iss[0].Extra["customfield_10106"]; got != "5" {
		t.Errorf("ABC-1 extra = %q, want 5", got)
	}
	if got, ok := iss[1].Extra["customfield_10106"]; !ok || got != "" {
		t.Errorf("ABC-2 extra = %q (present %v), want present and empty", got, ok)
	}
	// The base list is a package variable; asking for a field must not grow it.
	if len(searchFields) != 6 {
		t.Fatalf("searchFields mutated: %v", searchFields)
	}
}

// Without Fields nothing is added and Extra stays nil, as it always has.
func TestSearchWithoutFieldsAddsNoExtra(t *testing.T) {
	a, _ := bodyHarness(t, `{"issues":[{"key":"ABC-1","fields":{"summary":"one"}}]}`)
	iss, _, err := a.Search(context.Background(), tracker.Query{Raw: "project = ABC"}, 5)
	if err != nil {
		t.Fatal(err)
	}
	if iss[0].Extra != nil {
		t.Fatalf("extra = %v, want nil", iss[0].Extra)
	}
}
