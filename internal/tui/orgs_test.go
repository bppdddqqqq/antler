package tui

import (
	"bytes"
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/bppdddqqqq/antler/internal/ci"
	"github.com/bppdddqqqq/antler/internal/create"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// optionFieldScopes says which half of Options a field is: the session's (one
// value for the whole program, taken from the root whatever Orgs holds) or an
// organisation's (taken from that organisation's entry). ReadOnly being a
// session field is --read-only holding on every row.
var optionFieldScopes = map[string]string{
	"Stdout": "session", "Stdin": "session", "HistoryLines": "session", "ActivityLine": "session",
	"ReadOnly": "session", "QuoteContext": "session", "Drafts": "session", "editorFn": "session", "copyFn": "session",
	"openFn": "session", "selectDebounce": "session", "ciRedrawEvery": "session", "JiraSorts": "session", "CQL": "session",
	"Sections": "session", "Notifications": "session", "Dropped": "session", "BoardNotes": "session", "RefetchEvery": "session",
	"Mouse": "session", "Theme": "session", "Open": "session", "Orgs": "session", "Narrowed": "session",
	"ProjectName": "session", "Replaying": "session", "Recording": "session",
	"Org": "org", "Code": "org", "Issues": "org", "Wiki": "org",
	"NewWriter": "org", "NewIssueWriter": "org", "PlanPRCreate": "org", "PRCreateDefaults": "org",
	"PlanIssueCreate": "org", "IssueCreateDefaults": "org", "Repo": "org", "Repos": "org", "NoRepos": "org", "NoProject": "org",
	"Project": "org", "JiraProject": "org", "IssuesQuery": "org", "MineQuery": "org",
	"IssueCaps": "org", "SectionIssues": "org", "RepoFor": "org", "URLForIssue": "org", "URLForPage": "org",
	"CIBuilds": "org", "CIBuild": "org", "OverviewNeeds": "org", "OverviewWork": "org",
	"JiraBoard": "org", "JiraBoards": "org", "JiraQuickFilters": "org", "PRCI": "org", "PRChecks": "org",
	"Unopened": "org",
}

// filledOptions sets every field of Options to a non-zero value. It fails when
// a field is left zero, so a field added to Options without a line here is
// caught rather than silently passing the side test below.
func filledOptions(t *testing.T) Options {
	t.Helper()
	repo := forge.ParseRepoRef("PROJ/repo-one")
	o := Options{
		Stdout: &bytes.Buffer{}, Stdin: strings.NewReader("x"),
		Code: &fakeCode{}, Issues: &fakeIssues{}, Wiki: &fakeWiki{},
		HistoryLines:        func(tracker.Change) []string { return nil },
		ActivityLine:        func(forge.Activity) string { return "" },
		NewWriter:           func(bool) (forge.CodeWriter, *bytes.Buffer, error) { return nil, nil, nil },
		NewIssueWriter:      func(bool) (IssueWriter, *bytes.Buffer, error) { return nil, nil, nil },
		PlanPRCreate:        stubPlanPRCreate(nil, nil),
		PRCreateDefaults:    func(context.Context, forge.RepoRef, string) create.PRDefaults { return create.PRDefaults{} },
		PlanIssueCreate:     func(context.Context, create.IssueRequest) (create.IssuePlan, error) { return create.IssuePlan{}, nil },
		IssueCreateDefaults: func(context.Context, string) create.IssueDefaults { return create.IssueDefaults{} },
		ReadOnly:            true, QuoteContext: true, Drafts: DraftStore{Dir: "drafts", Org: "acting"},
		editorFn:       func(string) (string, error) { return "", nil },
		copyFn:         func(string) (string, error) { return "pbcopy", nil },
		openFn:         func(string) error { return nil },
		selectDebounce: time.Second, ciRedrawEvery: time.Second,
		Repo: repo, Repos: []forge.RepoRef{repo}, Project: "PROJ", JiraProject: "ABC",
		NoRepos:          "antler config set github.repos '[\"owner/repo\"]'",
		NoProject:        "antler config set github.project owner",
		Unopened:         map[config.Role]string{config.RoleWiki: "no adapter"},
		IssuesQuery:      func(string, bool, string, bool, string) (tracker.Query, error) { return tracker.Query{}, nil },
		MineQuery:        func() (tracker.Query, error) { return tracker.Query{}, nil },
		IssueCaps:        tracker.Capabilities{Language: tracker.LanguageJQL},
		JiraSorts:        []string{"updated"},
		CQL:              func(s string) string { return s },
		Sections:         []config.Section{{Title: "S", Role: config.RoleCode}},
		SectionIssues:    sectionQueryStub,
		RepoFor:          func(string) (forge.RepoRef, error) { return repo, nil },
		Notifications:    func(context.Context, int) (NotificationReport, error) { return NotificationReport{}, nil },
		CIBuilds:         func(context.Context, int) ([]CIBuild, error) { return nil, nil },
		CIBuild:          func(context.Context, ci.JobPath, int) (CIBuildView, error) { return CIBuildView{}, nil },
		JiraBoard:        func(context.Context, int64, int64) (JiraBoardView, error) { return JiraBoardView{}, nil },
		JiraBoards:       func(context.Context) ([]JiraBoardRef, error) { return nil, nil },
		JiraQuickFilters: func(context.Context, int64) ([]JiraQuickFilter, error) { return nil, nil },
		PRCI:             func(context.Context, forge.RepoRef, forge.PullRequest) (string, error) { return "", nil },
		PRChecks:         func(context.Context, forge.RepoRef, *forge.PullRequest) ([]forge.Check, error) { return nil, nil },
		Dropped:          []DroppedSection{{Title: "D"}},
		BoardNotes:       []string{"N"},
		RefetchEvery:     time.Minute, Mouse: true,
		URLForIssue:   func(string) string { return "u" },
		URLForPage:    func(string, string) string { return "u" },
		Theme:         Theme{styles: map[string]style{"heading": {}}},
		Open:          Open{Issue: "ABC-1"},
		Org:           "filled",
		Orgs:          map[string]Options{},
		Narrowed:      "narrowed",
		OverviewNeeds: func(context.Context) (NotificationReport, error) { return NotificationReport{}, nil },
		OverviewWork:  func(context.Context) (OverviewWork, error) { return OverviewWork{}, nil },
		ProjectName:   "project",
		Replaying:     "replay", Recording: "record",
	}
	v := reflect.ValueOf(o)
	for i := 0; i < v.NumField(); i++ {
		if v.Field(i).IsZero() {
			t.Fatalf("filledOptions leaves Options.%s zero; give it a value", v.Type().Field(i).Name)
		}
	}
	return o
}

func TestEveryOptionsFieldSaysWhoseItIs(t *testing.T) {
	typ := reflect.TypeOf(Options{})
	for i := 0; i < typ.NumField(); i++ {
		if _, ok := optionFieldScopes[typ.Field(i).Name]; !ok {
			t.Errorf("Options.%s is in neither half; say in optionFieldScopes whether forOrg takes it from the root or the organisation",
				typ.Field(i).Name)
		}
	}
	if len(optionFieldScopes) != typ.NumField() {
		t.Errorf("optionFieldScopes names %d fields; Options has %d", len(optionFieldScopes), typ.NumField())
	}
}

// Pre-flight F5: walks EVERY field of what forOrg returns. Two passes -- the
// root full and the entry empty, then the reverse -- so a field copied from
// the wrong side is non-zero where it should be zero, or the other way round.
// Org and Orgs are the two forOrg sets itself.
func TestForOrgTakesEachFieldFromTheSideItsScopeNames(t *testing.T) {
	full := filledOptions(t)
	for _, rootFull := range []bool{true, false} {
		root, entry := Options{}, Options{}
		if rootFull {
			root = full
		} else {
			entry = full
		}
		root.Org = ""
		root.Orgs = map[string]Options{"public": entry}
		got, ok := root.forOrg("public")
		if !ok {
			t.Fatal("forOrg found no entry")
		}
		gv := reflect.ValueOf(got)
		for i := 0; i < gv.NumField(); i++ {
			name := gv.Type().Field(i).Name
			switch name {
			case "Org":
				if got.Org != "public" {
					t.Errorf("Org = %q, want public", got.Org)
				}
				continue
			case "Orgs":
				if reflect.ValueOf(got.Orgs).Pointer() != reflect.ValueOf(root.Orgs).Pointer() {
					t.Error("Orgs is not the root's")
				}
				continue
			}
			fromRoot := optionFieldScopes[name] == "session"
			wantFull := fromRoot == rootFull
			if gv.Field(i).IsZero() == wantFull {
				side := map[bool]string{true: "root", false: "organisation's entry"}[fromRoot]
				t.Errorf("Options.%s (root full: %v): forOrg did not take it from the %s", name, rootFull, side)
			}
		}
	}
}

// Ruling 20.
func TestForOrgIsAnsweredOnTheRootOnly(t *testing.T) {
	root := Options{Project: "ROOT", Orgs: map[string]Options{"public": {Org: "public", Project: "PUB"}}}
	if same, ok := root.forOrg(""); !ok || same.Project != "ROOT" {
		t.Fatalf(`root.forOrg("") = %+v, %v; want the root`, same, ok)
	}
	if _, ok := root.forOrg("ghost"); ok {
		t.Fatal("forOrg answered for an organisation with no entry")
	}
	pub, _ := root.forOrg("public")
	if again, ok := pub.forOrg("public"); !ok || again.Project != "PUB" {
		t.Fatalf("an entry asked for itself = %+v, %v", again, ok)
	}
	if _, ok := pub.forOrg(""); ok {
		t.Fatal(`an entry answered forOrg(""), which would be the foreign organisation standing in for the root`)
	}
}

// Review focus 3, the key half.
func TestTheSameRepositoryAndIdOnTwoOrganisationsAreTwoEntries(t *testing.T) {
	repo := forge.ParseRepoRef("PROJ/repo-one")
	if prKey("", repo, "823") == prKey("public", repo, "823") {
		t.Fatal("two organisations' PR #823 share a cache entry")
	}
	if prKey("", repo, "823") != key("bb", "pr", repo.String(), "823") {
		t.Fatal("the acting organisation's key moved; every single-organisation key must be byte-identical")
	}
	if issueKeyFor("public", "ABC-1") == issueKeyFor("", "ABC-1") || meKeyFor("public") == meKeyFor("") {
		t.Fatal("an issue or a login is shared across organisations")
	}
	c := newCache(nil)
	c.put(prKey("", repo, "823"), "ours")
	c.put(prKey("public", repo, "823"), "theirs")
	c.dropPrefix(scopedParts("public", "bb", "pr")...)
	if _, _, ok := c.get(prKey("", repo, "823")); !ok {
		t.Fatal("dropping public's prefix dropped the acting organisation's entry")
	}
	if _, _, ok := c.get(prKey("public", repo, "823")); ok {
		t.Fatal("public's entry survived its own prefix")
	}
}
