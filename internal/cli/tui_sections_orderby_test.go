package cli

import (
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/config"
)

// A raw query with its own ORDER BY is refused at load, by title, where the
// section combines it with other fields -- it would be wrapped in parentheses
// the clause cannot sit inside, and fail its tab with the server's parse error
// (#164). Stated alone it is sent verbatim, ORDER BY and all, and is kept.
func TestACombinedRawQueryWithItsOwnOrderByIsRefusedAtLoad(t *testing.T) {
	for _, tc := range []struct {
		name    string
		section config.Section
		refused string // the field named, or "" when kept
	}{
		{"jql alone keeps its ORDER BY", config.Section{Title: "Bugs", Role: config.RoleIssues,
			Issues: config.IssuesSection{JQL: "type = Bug ORDER BY priority"}}, ""},
		{"jql beside a project", config.Section{Title: "Bugs", Role: config.RoleIssues,
			Issues: config.IssuesSection{Project: "ABC", JQL: "type = Bug ORDER BY priority"}}, "issues.jql"},
		{"jql beside mine, lower case", config.Section{Title: "Bugs", Role: config.RoleIssues,
			Issues: config.IssuesSection{Mine: true, JQL: "type = Bug order  by created"}}, "issues.jql"},
		{"jql beside sprint", config.Section{Title: "Bugs", Role: config.RoleIssues,
			Issues: config.IssuesSection{Sprint: true, JQL: "type = Bug ORDER BY rank"}}, "issues.jql"},
		{"jql beside an assignee", config.Section{Title: "Bugs", Role: config.RoleIssues,
			Issues: config.IssuesSection{Assignee: "a.person", JQL: "type = Bug ORDER BY rank"}}, "issues.jql"},
		{"jql beside a project, ORDER BY only quoted", config.Section{Title: "Bugs", Role: config.RoleIssues,
			Issues: config.IssuesSection{Project: "ABC", JQL: `summary ~ "order by" AND text ~ 'ORDER BY'`}}, ""},
		{"jql beside a project, an escaped quote does not end the string", config.Section{Title: "Bugs", Role: config.RoleIssues,
			Issues: config.IssuesSection{Project: "ABC", JQL: `summary ~ "say \"hi\" order by"`}}, ""},
		{"a word containing order is not the clause", config.Section{Title: "Bugs", Role: config.RoleIssues,
			Issues: config.IssuesSection{Project: "ABC", JQL: "labels = reorder_bypass"}}, ""},
		{"cql alone keeps its ORDER BY", config.Section{Title: "Runbooks", Role: config.RoleWiki,
			Wiki: config.WikiSection{CQL: "label = runbook ORDER BY created"}}, ""},
		{"cql beside a space", config.Section{Title: "Runbooks", Role: config.RoleWiki,
			Wiki: config.WikiSection{Space: "OPS", CQL: "label = runbook ORDER BY created"}}, "wiki.cql"},
		// Bare words are sent as a quoted text search by the same pkg/client CQLQuery
		// sectionCQL uses, so "order by" there is words, not a clause.
		{"bare words beside a space", config.Section{Title: "Runbooks", Role: config.RoleWiki,
			Wiki: config.WikiSection{Space: "OPS", CQL: "order by date"}}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := planSections([]config.Section{tc.section}, jiraLike())
			if tc.refused == "" {
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("accepted; the section would fail its own tab with a parse error")
			}
			for _, want := range []string{tc.section.Title, tc.refused, "ORDER BY"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("%q does not name %q", err, want)
				}
			}
		})
	}
}

// A section that is both unanswerable and ORDER BY-combined is told about the
// capability first: telling a GitLab user to drop an ORDER BY from a jql their
// tracker cannot send at all would cost them a run to learn the real reason.
func TestTheCapabilityRefusalComesBeforeTheOrderByOne(t *testing.T) {
	_, _, err := planSections([]config.Section{{Title: "Bugs", Role: config.RoleIssues,
		Issues: config.IssuesSection{Project: "group/project", JQL: "type = Bug ORDER BY created"}}}, gitlabLike())
	if err == nil || strings.Contains(err.Error(), "ORDER BY") || !strings.Contains(err.Error(), "does not support") {
		t.Fatalf("err = %v, want the capability refusal for issues.jql", err)
	}
}
