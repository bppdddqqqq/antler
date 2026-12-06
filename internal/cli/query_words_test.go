package cli

import (
	"strings"
	"testing"

	pkgclient "github.com/bppdddqqqq/antler/pkg/client"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// The query builders live in pkg/client and name no flag; the command line
// renders their typed refusals back into the sentences people have always
// seen. This pins those sentences through the wrappers.
func TestTheQueryRefusalsKeepTheirWords(t *testing.T) {
	if _, err := issuesFilter(nil, false, "x", true, "updated"); err == nil ||
		err.Error() != "--assignee and --unassigned are mutually exclusive." {
		t.Errorf("issuesFilter conflict = %v", err)
	}
	if _, err := issuesJQL(nil, false, "x", true, "updated"); err == nil ||
		err.Error() != "--assignee and --unassigned are mutually exclusive." {
		t.Errorf("issuesJQL conflict = %v", err)
	}
	_, err := jiraSortClause("nope")
	if want := "no sort 'nope'. Available: " + strings.Join(jiraSortNames(), ", "); err == nil || err.Error() != want {
		t.Errorf("jiraSortClause = %v, want %q", err, want)
	}
	jira := tracker.Capabilities{Features: []string{tracker.FeatureRawQuery, tracker.FeatureAssigneeByLogin}, Language: tracker.LanguageJQL}
	_, _, err = chooseIssueQuery(jira, pkgclient.IssueQuery{ProjectMissing: true})
	if want := noProjectErr("listing issues").Error(); err == nil || err.Error() != want {
		t.Errorf("no project = %v, want %q", err, want)
	}
	_, _, err = chooseIssueQuery(tracker.Capabilities{}, pkgclient.IssueQuery{Query: tracker.Query{Assignee: "p.sample"}})
	want := "this tracker identifies accounts by id rather than by login, so --assignee \"p.sample\" cannot be matched.\n" +
		"  use --mine for your own issues, which every tracker answers in its own terms"
	if err == nil || err.Error() != want {
		t.Errorf("login = %v, want %q", err, want)
	}
}
