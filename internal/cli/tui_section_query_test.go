package cli

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// A dashboard issues section sends what the antler command it mirrors sends
// (#122). The sharp edge this exists for is jirav2.Search, which sends
// Query.Raw and nothing else: a section built from structured fields alone
// would list every issue on a Jira server under a title claiming a filter, and
// nothing in the TUI's own suite -- whose fake tracker reads whatever it is
// handed -- could see it.
//
// So both halves go over the wire, through the real adapter, to the same test
// server: the command, then the query the program is handed for the section
// (Env.tuiSectionIssues, exactly what runTUI passes as Options.SectionIssues).
// What is compared is what arrived.
func TestADashboardIssuesSectionSendsWhatTheCommandSends(t *testing.T) {
	jiraReply := func(string) string { return `{"issues":[],"total":0}` }
	for _, c := range []struct {
		name    string
		kind    string
		repos   []string
		project string // the configured jira.project, which antler issues defaults to
		section config.IssuesSection
		reg     registration
		verb    string
		args    []string
	}{
		{"the shipped Assigned to me is antler mine, on Jira", "jira", nil, "",
			config.IssuesSection{Mine: true}, mineRegistration(), "mine", nil},
		{"mine with a project is antler mine --project", "jira", nil, "",
			config.IssuesSection{Mine: true, Project: "PROJ"}, mineRegistration(), "mine", []string{"--project", "PROJ"}},
		{"a sprint is antler issues --sprint", "jira", nil, "",
			config.IssuesSection{Project: "PROJ", Sprint: true}, issuesRegistration(), "issues",
			[]string{"--project", "PROJ", "--sprint"}},
		{"no project is antler issues' own default project", "jira", nil, "CONF",
			config.IssuesSection{Sprint: true}, issuesRegistration(), "issues", []string{"--sprint"}},
		{"an assignee is antler issues --assignee", "jira", nil, "",
			config.IssuesSection{Project: "PROJ", Assignee: "a.dev"}, issuesRegistration(), "issues",
			[]string{"--project", "PROJ", "--assignee", "a.dev"}},
		{"a jql alone is antler issue query", "jira", nil, "",
			config.IssuesSection{JQL: "type = Bug ORDER BY created"}, queryRegistration(), "query",
			[]string{"type = Bug ORDER BY created"}},
		// And on a tracker with no query language, the structured form -- a
		// JQL string reaching GitLab would be refused, and the default tab
		// would fail on every GitLab organisation.
		{"the shipped Assigned to me is antler mine, on GitLab", "gitlab", []string{"acme/widgets"}, "",
			config.IssuesSection{Mine: true}, mineRegistration(), "mine", nil},
		{"an assignee is antler issues --assignee, on GitLab", "gitlab", []string{"acme/widgets"}, "",
			config.IssuesSection{Assignee: "a.dev"}, issuesRegistration(), "issues", []string{"--assignee", "a.dev"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			reply := jiraReply
			if c.kind == "gitlab" {
				reply = gitlabListReply
			}
			cmd := newListHarness(t, c.kind, c.repos, reply)
			dash := newListHarness(t, c.kind, c.repos, reply)
			if c.project != "" {
				eff := effWithProject(t, c.kind, c.project)
				cmd.env.Cfg.Eff, dash.env.Cfg.Eff = eff, eff
			}
			if err := cmd.run(t, c.reg, c.verb, c.args...); err != nil {
				t.Fatal(err)
			}
			issues, _, err := dash.env.issues(config.RoleIssues)
			if err != nil {
				t.Fatal(err)
			}
			section := config.Section{Title: "S", Role: config.RoleIssues, Issues: c.section}
			q, err := dash.env.tuiSectionIssues(issues)(section)
			if err != nil {
				t.Fatalf("the section was refused: %v", err)
			}
			if _, _, err := issues.Search(context.Background(), q, 50); err != nil {
				t.Fatal(err)
			}
			if c.kind == "jira" {
				if got, want := sentJQL(t, dash.bodies), sentJQL(t, cmd.bodies); got != want {
					t.Errorf("the section sent JQL %q; antler %s %v sends %q", got, c.verb, c.args, want)
				}
				return
			}
			if got, want := issuesRequest(t, dash.asked), issuesRequest(t, cmd.asked); got != want {
				t.Errorf("the section asked %q; antler %s %v asks %q", got, c.verb, c.args, want)
			}
		})
	}
}

// effWithProject is a user config whose kind section names a project, which
// is where antler issues' default project comes from.
func effWithProject(t *testing.T, kind, project string) *config.Effective {
	t.Helper()
	raw, err := json.Marshal(map[string]any{kind: map[string]any{"project": project}})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return c.Eff
}

// sentJQL is the one search body's jql, decoded -- a clause carries double
// quotes, which JSON escapes, so a substring match on the bytes would fail on
// exactly the queries worth checking.
func sentJQL(t *testing.T, bodies []string) string {
	t.Helper()
	var sent struct {
		JQL string `json:"jql"`
	}
	if err := json.Unmarshal([]byte(strings.Join(bodies, "")), &sent); err != nil {
		t.Fatalf("Jira received %q, which is not one search body: %v", bodies, err)
	}
	return sent.JQL
}

// issuesRequest is the GitLab issues listing that was asked for, with the
// page size removed: each command has its own -n default, and the section its
// own limit, which is not what is being compared.
func issuesRequest(t *testing.T, asked []string) string {
	t.Helper()
	for _, a := range asked {
		path, query, _ := strings.Cut(a, "?")
		if !strings.HasSuffix(path, "/issues") {
			continue
		}
		v, err := url.ParseQuery(query)
		if err != nil {
			t.Fatal(err)
		}
		v.Del("per_page")
		return path + "?" + v.Encode()
	}
	t.Fatalf("no issues listing among %v", asked)
	return ""
}

// The combinations no single command makes. Each narrows the query of the
// command it is closest to, and each is only reachable on a tracker that
// planSections already required to declare a raw query and sprints.
func TestASectionCombiningFiltersNarrowsTheCommandsQuery(t *testing.T) {
	jira := tracker.Capabilities{Features: []string{tracker.FeatureRawQuery, tracker.FeatureSprint,
		tracker.FeatureAssigneeByLogin}, Language: tracker.LanguageJQL}
	for _, c := range []struct {
		name    string
		section config.IssuesSection
		want    string
	}{
		{"jql beside a sprint narrows antler issues --sprint",
			config.IssuesSection{Project: "PROJ", Sprint: true, JQL: "type = Bug"},
			"(type = Bug) AND project = PROJ AND sprint in openSprints() ORDER BY updated DESC"},
		{"jql beside mine narrows antler mine",
			config.IssuesSection{Mine: true, JQL: "type = Bug"},
			"(type = Bug) AND assignee = currentUser() AND statusCategory != Done ORDER BY updated DESC"},
		{"a sprint beside mine narrows antler mine, which has no --sprint",
			config.IssuesSection{Mine: true, Sprint: true},
			"sprint in openSprints() AND assignee = currentUser() AND statusCategory != Done ORDER BY updated DESC"},
		{"no project falls back to the configured one, as antler issues does",
			config.IssuesSection{Sprint: true},
			"project = DEF AND sprint in openSprints() ORDER BY updated DESC"},
	} {
		q, err := sectionIssueQuery(jira, "DEF", config.Section{Title: "S", Role: config.RoleIssues, Issues: c.section})
		if err != nil {
			t.Errorf("%s: refused: %v", c.name, err)
			continue
		}
		if q.Raw != c.want || q.Project != "" || q.Mine || q.Sprint {
			t.Errorf("%s: sent %+v, want only Raw %q -- jirav2 reads Raw and nothing else", c.name, q, c.want)
		}
	}
}

// And what cannot be sent is refused by name rather than degraded into a
// query that answers with everything.
func TestASectionThatCannotBeSentIsRefusedRatherThanWidened(t *testing.T) {
	jira := tracker.Capabilities{Features: []string{tracker.FeatureRawQuery}, Language: tracker.LanguageJQL}
	gitlab := tracker.Capabilities{}
	for _, c := range []struct {
		name    string
		caps    tracker.Capabilities
		project string
		section config.IssuesSection
		want    string
	}{
		{"no project anywhere, on Jira", jira, "", config.IssuesSection{Sprint: true}, "name the project in the section"},
		{"a jql on a tracker with no query language", gitlab, "", config.IssuesSection{JQL: "type = Bug"}, "issues.jql"},
		{"a sprint beside mine with no query language", gitlab, "", config.IssuesSection{Mine: true, Sprint: true}, "issues.sprint"},
		{"a login on a tracker with none", jira, "PROJ", config.IssuesSection{Assignee: "a.dev"}, `use "issues.mine"`},
	} {
		q, err := sectionIssueQuery(c.caps, c.project, config.Section{Title: "S", Role: config.RoleIssues, Issues: c.section})
		if err == nil {
			t.Errorf("%s: sent %+v, want a refusal", c.name, q)
			continue
		}
		if !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: refused with %q, want it to say %q", c.name, err, c.want)
		}
	}
}
