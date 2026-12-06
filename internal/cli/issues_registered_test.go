package cli

import (
	"encoding/json"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// A Jira listing naming no project covers every key the organisation
// registers -- its default and each of its projects entries, never another
// organisation's -- as one `project in (...)` clause (#162).
func TestAListingNamingNoProjectCoversEveryRegisteredJiraKey(t *testing.T) {
	cat := &config.Catalog{
		Organisations: map[string]config.Organisation{
			"org": {Defaults: json.RawMessage(`{"jira": {"project": "AAA"}, "output": "x"}`)},
		},
		Projects: map[string]config.Project{
			"b":     {Organisation: "org", Settings: json.RawMessage(`{"jira": {"project": "BBB"}}`)},
			"dup":   {Organisation: "org", Settings: json.RawMessage(`{"jira": {"project": "AAA"}}`)},
			"none":  {Organisation: "org"},
			"other": {Organisation: "elsewhere", Settings: json.RawMessage(`{"jira": {"project": "ZZZ"}}`)},
		},
	}
	got := cat.RegisteredStrings("org", "jira", "project")
	if len(got) != 2 || got[0] != "AAA" || got[1] != "BBB" {
		t.Fatalf("registered keys = %v, want [AAA BBB]", got)
	}
	iq, err := issuesFilter(got, false, "", false, "updated")
	if err != nil {
		t.Fatal(err)
	}
	jira := tracker.Capabilities{Features: []string{tracker.FeatureRawQuery}, Language: tracker.LanguageJQL}
	q, _, err := chooseIssueQuery(jira, iq)
	if err != nil {
		t.Fatal(err)
	}
	if want := "project in (AAA, BBB) ORDER BY updated DESC"; q.Raw != want {
		t.Errorf("sent %q, want %q", q.Raw, want)
	}
}
