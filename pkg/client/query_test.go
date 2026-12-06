package client

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/tracker"
)

func TestJQLAndKeepsOnlyTheLastOrderBy(t *testing.T) {
	for _, c := range []struct {
		parts []string
		want  string
	}{
		{nil, ""},
		{[]string{"", ""}, ""},
		{[]string{"a = 1"}, "a = 1"},
		{[]string{"a = 1", "", "b = 2"}, "(a = 1) AND (b = 2)"},
		{[]string{"a = 1 ORDER BY rank", "b = 2"}, "(a = 1) AND (b = 2)"},
		{[]string{"a = 1", "b = 2 order by updated DESC"}, "(a = 1) AND (b = 2) order by updated DESC"},
		{[]string{"a = 1 ORDER BY rank", "b = 2 ORDER BY updated DESC"}, "(a = 1) AND (b = 2) ORDER BY updated DESC"},
	} {
		if got := JQLAnd(c.parts...); got != c.want {
			t.Errorf("JQLAnd(%q) = %q, want %q", c.parts, got, c.want)
		}
	}
}

func TestIssuesJQLShapes(t *testing.T) {
	got, err := IssuesJQL([]string{"A", "B"}, true, `a"b`, false, "key")
	if want := `project in (A, B) AND sprint in openSprints() AND assignee = "ab" ORDER BY key ASC`; err != nil || got != want {
		t.Errorf("got %q, %v; want %q", got, err, want)
	}
	got, _ = IssuesJQL(nil, false, "", true, "updated")
	if want := "project =  AND assignee IS EMPTY ORDER BY updated DESC"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestTheBuildersRefuseWithTypedErrors(t *testing.T) {
	if _, err := IssuesFilter(nil, false, "x", true, "updated"); !errors.Is(err, ErrAssigneeAndUnassigned) {
		t.Errorf("conflict = %v", err)
	}
	_, err := IssuesJQL([]string{"A"}, false, "", false, "nope")
	var u *UnknownSortError
	if !errors.As(err, &u) || u.Name != "nope" || !reflect.DeepEqual(u.Available, JiraSortNames()) {
		t.Fatalf("sort = %v", err)
	}
	if strings.Contains(err.Error(), "--") {
		t.Errorf("error names a flag: %q", err)
	}
	jira := tracker.Capabilities{Features: []string{tracker.FeatureRawQuery, tracker.FeatureAssigneeByLogin}, Language: tracker.LanguageJQL}
	if _, _, err := ChooseIssueQuery(jira, IssueQuery{ProjectMissing: true}); !errors.Is(err, ErrNoProject) {
		t.Errorf("no project = %v", err)
	}
	_, _, err = ChooseIssueQuery(tracker.Capabilities{}, IssueQuery{Query: tracker.Query{Assignee: "p.sample"}})
	var l *LoginNotSupportedError
	if !errors.As(err, &l) || l.Login != "p.sample" || strings.Contains(err.Error(), "--") {
		t.Errorf("login = %v", err)
	}
}

func TestChooseIssueQueryPicksTheFormTheTrackerReads(t *testing.T) {
	iq := MineFilter(false, "", "P")
	jira := tracker.Capabilities{Features: []string{tracker.FeatureRawQuery}, Language: tracker.LanguageJQL}
	q, shown, err := ChooseIssueQuery(jira, iq)
	if err != nil || q.Raw != iq.JQL || shown != "jql: "+iq.JQL {
		t.Errorf("jira: %+v %q %v", q, shown, err)
	}
	q, shown, err = ChooseIssueQuery(tracker.Capabilities{}, iq)
	if err != nil || q.Raw != "" || !q.Mine || shown != "filter: project=P  assignee=me  state=open  sort=updated" {
		t.Errorf("structured: %+v %q %v", q, shown, err)
	}
	if got := DescribeQuery(tracker.Query{}); got != "filter: everything" {
		t.Errorf("empty = %q", got)
	}
}

func TestMineJQLAndCQLQuery(t *testing.T) {
	if got, want := MineJQL(false, `In "Progress"`, "P"),
		`assignee = currentUser() AND statusCategory != Done AND status = "In Progress" AND project = P ORDER BY updated DESC`; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := CQLQuery(`say "hi"`); got != `text ~ "say hi"` {
		t.Errorf("words = %q", got)
	}
	if got := CQLQuery("type = page"); got != "type = page" {
		t.Errorf("cql = %q", got)
	}
}
