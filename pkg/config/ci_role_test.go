package config

import (
	"reflect"
	"strings"
	"testing"
)

// ciProfile is a 3.6 profile whose one organisation fills the ci role. The
// names are placeholders: no real host or job path belongs in a fixture.
const ciProfile = `{
  "schema": "3.6",
  "name": "ci-example",
  "sources": {
    "example-jenkins": {"kind": "jenkins", "host": "ci.example.test", "credentialKey": "example-ci", "contract": "jenkins-2"}
  },
  "organisations": {
    "example": {
      "roles": {"ci": "example-jenkins"},
      "defaults": {"jenkins": {
        "folders": ["team-folder"],
        "repos": {"repo-one": {"branches": "team-folder/repo-one.commit.check", "pullRequests": "team-folder/repo-one.pullrequests"}}
      }}
    }
  }
}`

func TestCIRoleIsListedAfterWiki(t *testing.T) {
	want := []Role{RoleIssues, RoleCode, RoleWiki, RoleCI}
	if !reflect.DeepEqual(AllRoles, want) {
		t.Errorf("AllRoles = %v, want %v", AllRoles, want)
	}
	if RoleCI != "ci" {
		t.Errorf("RoleCI = %q", RoleCI)
	}
	// Before notifications, which stays last: it is composed from the others.
	if n := len(SectionRoles); n < 2 || SectionRoles[n-2] != RoleCI || SectionRoles[n-1] != RoleNotifications {
		t.Errorf("SectionRoles = %v, want ci then notifications at the end", SectionRoles)
	}
	if CurrentSchema.Less(SchemaVersion{3, 6}) {
		t.Errorf("CurrentSchema = %v, want at least 3.6", CurrentSchema)
	}
}

func TestAProfileAt36WithACISourceLoads(t *testing.T) {
	d, err := parseDocument([]byte(ciProfile), "ci-example.json")
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Warnings) != 0 {
		t.Errorf("warnings = %q, want none", d.Warnings)
	}
	cat := BuildCatalog([]*Document{d})
	if s, ok := cat.Organisations["example"].Roles[RoleCI]; !ok || s != "example-jenkins" {
		t.Fatalf("roles = %v", cat.Organisations["example"].Roles)
	}
	c := &Config{Catalog: cat, Eff: newEffective()}
	c.applyLayers(&Resolution{Org: "example"}, cat.Organisations["example"])
	if got := c.Eff.Strings("jenkins", "folders"); !reflect.DeepEqual(got, []string{"team-folder"}) {
		t.Errorf("folders = %v", got)
	}
	got := c.Eff.JenkinsRepos()["repo-one"]
	if got.PullRequests != "team-folder/repo-one.pullrequests" || got.Branches != "team-folder/repo-one.commit.check" {
		t.Errorf("repo-one = %+v", got)
	}
	if _, ok := c.Eff.JenkinsRepos()["absent"]; ok {
		t.Error("a repo with no entry must have no CI link")
	}
	var nilEff *Effective
	if len(nilEff.JenkinsRepos()) != 0 {
		t.Error("a nil Effective must read as empty")
	}
}

func TestAProjectSettingsJenkinsSectionOverridesTheOrganisations(t *testing.T) {
	proj := docOf(t, "ci-project", `{"schema": "3.6", "name": "ci-project", "projects": {"proj-one": {
	  "organisation": "example",
	  "settings": {"jenkins": {"repos": {
	    "repo-one": {"branches": "team-folder/repo-one.other", "pullRequests": "team-folder/repo-one.prs"},
	    "repo-two": {"branches": "team-folder/repo-two.b", "pullRequests": "team-folder/repo-two.p"}}}}
	}}}`)
	cat := BuildCatalog([]*Document{docOf(t, "ci-example", ciProfile), proj})
	c := &Config{Catalog: cat, Eff: newEffective()}
	c.applyLayers(&Resolution{Org: "example", Project: "proj-one"}, cat.Organisations["example"])

	repos := c.Eff.JenkinsRepos()
	if got := repos["repo-one"]; got.Branches != "team-folder/repo-one.other" || got.PullRequests != "team-folder/repo-one.prs" {
		t.Errorf("repo-one = %+v, want the project's", got)
	}
	if _, ok := repos["repo-two"]; !ok {
		t.Error("the project's own repo is missing")
	}
	// Per key: a section the project does not mention is the organisation's.
	if got := c.Eff.Strings("jenkins", "folders"); !reflect.DeepEqual(got, []string{"team-folder"}) {
		t.Errorf("folders = %v, want the organisation's", got)
	}
}

func TestAProjectOnlyNamesARepoItOverrides(t *testing.T) {
	// The organisation's other repo survives a project that names just one.
	org := strings.Replace(ciProfile, `"repo-one": {`, `"repo-zero": {"branches": "a", "pullRequests": "b"}, "repo-one": {`, 1)
	proj := docOf(t, "ci-project", `{"schema": "3.6", "name": "ci-project", "projects": {"proj-one": {
	  "organisation": "example",
	  "settings": {"jenkins": {"repos": {"repo-one": {"branches": "x", "pullRequests": "y"}}}}}}}`)
	cat := BuildCatalog([]*Document{docOf(t, "ci-example", org), proj})
	c := &Config{Catalog: cat, Eff: newEffective()}
	c.applyLayers(&Resolution{Org: "example", Project: "proj-one"}, cat.Organisations["example"])
	repos := c.Eff.JenkinsRepos()
	if repos["repo-zero"].Branches != "a" || repos["repo-one"].PullRequests != "y" {
		t.Errorf("repos = %+v", repos)
	}
}

func TestARepositoryProjectFileMayNotCarryJenkins(t *testing.T) {
	clone := t.TempDir()
	putRepoProject(t, clone, repoProjectBody("proj-one", "example",
		`{"jenkins": {"repos": {"repo-one": {"branches": "team-folder/x", "pullRequests": "team-folder/y"}}}}`))
	rp := FindRepoProject(clone)
	if rp == nil || rp.Err == nil {
		t.Fatalf("a jenkins section in a repository file was accepted: %+v", rp)
	}
	if !strings.Contains(rp.Err.Error(), "jenkins") || !strings.Contains(rp.Err.Error(), "may not appear in a project config") {
		t.Errorf("refusal = %v", rp.Err)
	}
	// The same section in a CENTRAL project config is the supported place.
	if _, err := ParseProjectConfig([]byte(repoProjectBody("proj-one", "example", `{"jenkins": {"folders": ["team-folder"]}}`)),
		"/x/proj-one.json", LocationCentral); err != nil {
		t.Errorf("central jenkins settings refused: %v", err)
	}
}

func TestA35ReaderWarnsOn36(t *testing.T) {
	withCurrentSchema(t, SchemaVersion{3, 5})
	d, err := parseDocument([]byte(ciProfile), "ci-example.json")
	if err != nil {
		t.Fatalf("a 3.6 profile must load in a 3.5 reader: %v", err)
	}
	if len(d.Warnings) != 1 {
		t.Fatalf("warnings = %q, want one", d.Warnings)
	}
	for _, want := range []string{"schema 3.6", "reads up to 3.5"} {
		if !strings.Contains(d.Warnings[0], want) {
			t.Errorf("warning does not say %q: %s", want, d.Warnings[0])
		}
	}
}
