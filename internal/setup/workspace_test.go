package setup

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/config"
)

func readExample(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "examples", "profiles", name))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// A4: every example is the flag path's starting point -- `profile import`,
// then `setup edit` -- so every one has to read back without loss.
func TestEveryExampleReadsBackWithoutLoss(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "examples", "profiles", "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 4 {
		t.Fatalf("%d examples, want 4: %v", len(files), files)
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Editable(raw); err != nil {
			t.Errorf("%s: %v", filepath.Base(f), err)
			continue
		}
		w, err := FromProfile(raw)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := config.ParseProfile(w.Render(), f); err != nil {
			t.Errorf("%s rendered back does not parse: %v", filepath.Base(f), err)
		}
	}
}

// Review Focus 4: what setup cannot hold, it never writes back.
func TestFromProfileRefusesWhatItCannotHold(t *testing.T) {
	const one = `{"schema":"3.7","name":"acme",
	  "sources":{"acme-jira":{"kind":"jira","host":"jira.example.com","credentialKey":"k"}},
	  "organisations":{"acme":{"roles":{"issues":"acme-jira"}}}}`
	for _, c := range []struct {
		name, doc, reason string
	}{
		{"two organisations", `{"schema":"3.7","name":"acme",
		  "sources":{"acme-jira":{"kind":"jira","host":"jira.example.com","credentialKey":"k"}},
		  "organisations":{"acme":{"roles":{"issues":"acme-jira"}},"other":{"roles":{"issues":"acme-jira"}}}}`, "2 organisations"},
		{"projects", strings.Replace(one, `"organisations"`, `"projects":{"p":{"organisation":"acme"}},"organisations"`, 1), "projects block"},
		{"requestsPerSecond", strings.Replace(one, `"credentialKey":"k"`, `"credentialKey":"k","requestsPerSecond":2`, 1), "sources.acme-jira.requestsPerSecond"},
		{"issueKeyPrefixes", strings.Replace(one, `"roles":{"issues":"acme-jira"}`, `"roles":{"issues":"acme-jira"},"defaults":{"jira":{"issueKeyPrefixes":["A"]}}`, 1), "defaults.jira.issueKeyPrefixes"},
		{"extends", strings.Replace(one, `"roles":{"issues":"acme-jira"}`, `"roles":{"issues":"acme-jira"},"extends":"base"`, 1), "extends"},
		{"trace", strings.Replace(one, `"roles":{"issues":"acme-jira"}`, `"roles":{"issues":"acme-jira"},"trace":"none"`, 1), "trace"},
		{"alwaysShowFields", strings.Replace(one, `"roles":{"issues":"acme-jira"}`, `"roles":{"issues":"acme-jira"},"alwaysShowFields":["x"]`, 1), "alwaysShowFields"},
		{"two jira sources", `{"schema":"3.7","name":"acme",
		  "sources":{"acme-jira":{"kind":"jira","host":"jira.example.com","credentialKey":"k"},
		             "acme-jira2":{"kind":"jira","host":"jira2.example.com","credentialKey":"k2"}},
		  "organisations":{"acme":{"roles":{"issues":"acme-jira","code":"acme-jira2"}}}}`, "two jira sources"},
		{"organisation named otherwise", strings.Replace(one, `"organisations":{"acme"`, `"organisations":{"other"`, 1), `named "other"`},
		{"actions as a kind", `{"schema":"3.7","name":"acme",
		  "sources":{"acme-jira":{"kind":"jira","host":"jira.example.com","credentialKey":"k"},
		             "acme-ci":{"kind":"actions","host":"ci.example.com","credentialKey":"c"}},
		  "organisations":{"acme":{"roles":{"issues":"acme-jira","ci":"acme-ci"}}}}`, "actions"},
		{"a source no role uses", strings.Replace(one, `"credentialKey":"k"}}`, `"credentialKey":"k"},"acme-wiki":{"kind":"confluence","host":"wiki.example.com","credentialKey":"w"}}`, 1), "acme-wiki fills no role"},
		{"a role naming a source elsewhere", strings.Replace(one, `"issues":"acme-jira"`, `"issues":"acme-jira","wiki":"shared-wiki"`, 1), "shared-wiki"},
		{"top-level key", strings.Replace(one, `"name":"acme",`, `"name":"acme","extra":1,`, 1), ""},
	} {
		_, err := FromProfile([]byte(c.doc))
		var ne *NotEditableError
		if !errors.As(err, &ne) {
			t.Errorf("%s: %v, want a NotEditableError", c.name, err)
			continue
		}
		if !strings.Contains(ne.Reason, c.reason) {
			t.Errorf("%s: reason %q does not say %q", c.name, ne.Reason, c.reason)
		}
		if !strings.HasPrefix(ne.Error(), "cannot be edited here: ") {
			t.Errorf("%s: %q", c.name, ne.Error())
		}
	}
	multi, err := filepath.Glob(filepath.Join("..", "..", "tests", "fixtures", "profiles", "multiorg", "*.json"))
	if err != nil || len(multi) == 0 {
		t.Fatalf("no multiorg fixtures: %v", err)
	}
	for _, f := range multi {
		raw, _ := os.ReadFile(f)
		var ne *NotEditableError
		if _, err := Editable(raw); !errors.As(err, &ne) {
			t.Errorf("%s: %v, want a NotEditableError", filepath.Base(f), err)
		}
	}
	// A document that does not parse is that error, not "not editable".
	var ne *NotEditableError
	if _, err := FromProfile([]byte(`{"schema":`)); err == nil || errors.As(err, &ne) {
		t.Errorf("a broken document: %v", err)
	}
	// What only the round trip catches: a value setup would write another way.
	var ne2 *NotEditableError
	if _, err := Editable([]byte(strings.Replace(one, `"credentialKey":"k"`, `"credentialKey":"k","public":false`, 1))); !errors.As(err, &ne2) ||
		!strings.Contains(ne2.Reason, "write it back differently") {
		t.Errorf("an explicit public:false: %v", err)
	}
}

func TestRenderIsWhatNewBuilt(t *testing.T) {
	w, err := New("acme", []Pick{{Jira, "acme.atlassian.net", "jira-cloud"}, {Confluence, "acme.atlassian.net", "confluence-cloud"}}, "ACME", nil)
	if err != nil {
		t.Fatal(err)
	}
	raw := w.Render()
	if !strings.HasSuffix(string(raw), "}\n") || !strings.Contains(string(raw), "\n  \"schema\": ") {
		t.Errorf("not two-space indented with a trailing newline:\n%s", raw)
	}
	d, err := config.ParseProfile(raw, "acme.json")
	if err != nil {
		t.Fatalf("%v\n%s", err, raw)
	}
	if len(d.Warnings) > 0 {
		t.Errorf("warnings: %v", d.Warnings)
	}
	jira, conf := d.Sources["acme-jira"], d.Sources["acme-confluence"]
	if jira.CredentialKey != "acme-atlassian-net" || conf.CredentialKey != "acme-atlassian-net" {
		t.Errorf("credential keys %q %q", jira.CredentialKey, conf.CredentialKey)
	}
	if jira.SharedDomain != "atlassian.net" || conf.SharedDomain != "atlassian.net" || jira.Public {
		t.Errorf("sharedDomain %q %q public %v", jira.SharedDomain, conf.SharedDomain, jira.Public)
	}
	if jira.Contract != "jira-cloud" || conf.Contract != "confluence-cloud" {
		t.Errorf("contracts %q %q", jira.Contract, conf.Contract)
	}
	o := d.Organisations["acme"]
	if o.Roles[config.RoleIssues] != "acme-jira" || o.Roles[config.RoleWiki] != "acme-confluence" || len(o.Roles) != 2 {
		t.Errorf("roles %v", o.Roles)
	}
	var defaults struct {
		Jira struct{ Project string } `json:"jira"`
	}
	if err := json.Unmarshal(o.Defaults, &defaults); err != nil || defaults.Jira.Project != "ACME" {
		t.Errorf("defaults %s", o.Defaults)
	}
	if !d.Confidential || d.Schema != config.CurrentSchema {
		t.Errorf("confidential %v schema %s", d.Confidential, d.Schema)
	}
	if !strings.HasPrefix(d.Description, "Made by antler setup: Jira and Confluence on Atlassian Cloud") {
		t.Errorf("description %q", d.Description)
	}
	if _, err := Editable(raw); err != nil {
		t.Errorf("what New built is not editable: %v", err)
	}

	// The code hosts: public hosts say so, and Bitbucket's PROJECT/slug is
	// split into the project and the slugs.
	w, err = New("dc", []Pick{{Jira, "jira.example.com", "jira-dc-11"}, {Bitbucket, "bitbucket.example.com", "bitbucket-dc-10"}},
		"", []string{"PROJ/app", "PROJ/lib"})
	if err != nil {
		t.Fatal(err)
	}
	if w.BitbucketProject != "PROJ" || strings.Join(w.Repos["bitbucket"], ",") != "app,lib" {
		t.Errorf("bitbucket %q %v", w.BitbucketProject, w.Repos)
	}
	if _, err := New("dc", []Pick{{Bitbucket, "bitbucket.example.com", "bitbucket-dc-10"}}, "", []string{"A/app", "B/lib"}); err == nil ||
		!strings.Contains(err.Error(), "Bitbucket repositories must share one project") {
		t.Errorf("two Bitbucket projects: %v", err)
	}
	w, err = New("gh", []Pick{{GitHub, GitHubHost, "github-saas-v3"}}, "", []string{"owner/repo"})
	if err != nil {
		t.Fatal(err)
	}
	d, err = config.ParseProfile(w.Render(), "gh.json")
	if err != nil || !d.Sources["gh-github"].Public || d.Sources["gh-github"].CredentialKey != "api-github-com" {
		t.Errorf("%v %+v", err, d.Sources)
	}
	for _, bad := range []struct {
		picks   []Pick
		project string
		repos   []string
		want    string
	}{
		{[]Pick{{GitHub, GitHubHost, "github-saas-v3"}}, "KEY", nil, "Jira"},
		{[]Pick{{Jira, "jira.example.com", "jira-dc-11"}}, "", []string{"a/b"}, "code host"},
		{[]Pick{{Jira, "a.example.com", "jira-dc-11"}, {Jira, "b.example.com", "jira-dc-11"}}, "", nil, "two jira"},
		{nil, "", nil, "choose at least one"},
	} {
		if _, err := New("x", bad.picks, bad.project, bad.repos); err == nil || !strings.Contains(err.Error(), bad.want) {
			t.Errorf("New(%v, %q, %v) = %v, want %q", bad.picks, bad.project, bad.repos, err, bad.want)
		}
	}
}

// A1: issues is Jira, else the code host; code is the one code host; wiki is
// Confluence, else GitLab when it is the code host.
func TestRolesFollowWhatThePersonUses(t *testing.T) {
	type rm = map[config.Role]Product
	for _, c := range []struct {
		in   []Product
		want rm
	}{
		{[]Product{GitHub}, rm{config.RoleIssues: GitHub, config.RoleCode: GitHub}},
		{[]Product{GitLab}, rm{config.RoleIssues: GitLab, config.RoleCode: GitLab, config.RoleWiki: GitLab}},
		{[]Product{Jira, Bitbucket, Confluence}, rm{config.RoleIssues: Jira, config.RoleCode: Bitbucket, config.RoleWiki: Confluence}},
		{[]Product{Jira, GitLab}, rm{config.RoleIssues: Jira, config.RoleCode: GitLab, config.RoleWiki: GitLab}},
		{[]Product{Confluence}, rm{config.RoleWiki: Confluence}},
		// Bitbucket Data Center has no issues to fill the role with.
		{[]Product{Bitbucket}, rm{config.RoleCode: Bitbucket}},
	} {
		got, err := Roles(c.in)
		if err != nil {
			t.Errorf("Roles(%v): %v", c.in, err)
			continue
		}
		if len(got) != len(c.want) {
			t.Errorf("Roles(%v) = %v, want %v", c.in, got, c.want)
			continue
		}
		for r, p := range c.want {
			if got[r] != p {
				t.Errorf("Roles(%v) = %v, want %v", c.in, got, c.want)
				break
			}
		}
	}
	if _, err := Roles([]Product{GitHub, GitLab}); err == nil || !strings.Contains(err.Error(), "one code host") {
		t.Errorf("two code hosts: %v", err)
	}
	if _, err := Roles(nil); err == nil || !strings.Contains(err.Error(), "choose at least one of Jira, Confluence, GitHub, GitLab, Bitbucket or Jenkins") {
		t.Errorf("none: %v", err)
	}
}

func TestApplyMovesOnlyWhatChanged(t *testing.T) {
	w, err := FromProfile(readExample(t, "gitlab-com.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Apply(Change{Set: []Pick{{Confluence, "confluence.example.com", "confluence-dc-10"}}}); err != nil {
		t.Fatal(err)
	}
	if w.Roles[config.RoleWiki] != "gitlab-confluence" || w.Roles[config.RoleIssues] != "gitlab-com" || w.Roles[config.RoleCode] != "gitlab-com" {
		t.Fatalf("after adding Confluence: %v", w.Roles)
	}
	var conf Source
	for _, s := range w.Sources {
		if s.Kind == "confluence" {
			conf = s
		}
	}
	if conf.CredentialKey != "confluence-example-com" || conf.Contract != "confluence-dc-10" || conf.Public || conf.SharedDomain != "" {
		t.Errorf("the new source: %+v", conf)
	}
	if _, err := Editable(w.Render()); err != nil {
		t.Errorf("not editable after the change: %v", err)
	}
	if err := w.Apply(Change{Drop: []Product{Confluence}}); err != nil {
		t.Fatal(err)
	}
	if w.Roles[config.RoleWiki] != "gitlab-com" || len(w.Sources) != 1 {
		t.Fatalf("after dropping Confluence: %v, %d sources", w.Roles, len(w.Sources))
	}
	if string(w.Render()) != string(mustRender(t, readExample(t, "gitlab-com.json"))) {
		t.Errorf("adding and dropping Confluence did not come back to the example:\n%s", w.Render())
	}
	if err := w.Apply(Change{Drop: []Product{GitLab}}); err == nil || !strings.Contains(err.Error(), "leaves gitlab with no role") {
		t.Errorf("dropping the last product: %v", err)
	}
	if err := w.Apply(Change{Drop: []Product{Jira}}); err == nil || !strings.Contains(err.Error(), "has no Jira") {
		t.Errorf("dropping a product not there: %v", err)
	}
	if err := w.Apply(Change{Set: []Pick{{GitHub, GitHubHost, "github-saas-v3"}}}); err == nil || !strings.Contains(err.Error(), "one code host") {
		t.Errorf("a second code host: %v", err)
	}

	w, err = FromProfile(readExample(t, "atlassian-cloud.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Apply(Change{Set: []Pick{{Jira, "acme.atlassian.net", "jira-cloud"}}}); err != nil {
		t.Fatal(err)
	}
	for _, s := range w.Sources {
		if s.Kind == "jira" && (s.Name != "atlassian-jira" || s.CredentialKey != "atlassian-cloud-token" || s.Host != "acme.atlassian.net") {
			t.Errorf("the edited source: %+v", s)
		}
	}
	// A project and repositories: set, replaced, cleared.
	key := "ACME"
	if err := w.Apply(Change{Project: &key}); err != nil || w.JiraProject != "ACME" {
		t.Errorf("project: %v %q", err, w.JiraProject)
	}
	none := ""
	if err := w.Apply(Change{Project: &none}); err != nil || w.JiraProject != "" {
		t.Errorf("no project: %v %q", err, w.JiraProject)
	}
	if err := w.Apply(Change{Repos: []string{"a/b"}}); err == nil || !strings.Contains(err.Error(), "code host") {
		t.Errorf("repositories without a code host: %v", err)
	}

	// Adding Jira to a GitHub workspace moves issues to Jira, keeps code, and
	// a new source on a host another source already uses shares its key.
	w, err = FromProfile(readExample(t, "github.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Apply(Change{Set: []Pick{{Jira, "jira.example.com", "jira-dc-11"}}, Repos: []string{"o/r1", "o/r2"}}); err != nil {
		t.Fatal(err)
	}
	if w.Roles[config.RoleIssues] != "github-jira" || w.Roles[config.RoleCode] != "github-com" {
		t.Errorf("roles %v", w.Roles)
	}
	if strings.Join(w.Repos["github"], ",") != "o/r1,o/r2" {
		t.Errorf("repos %v", w.Repos)
	}
	w, err = FromProfile(readExample(t, "atlassian-cloud.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Apply(Change{Drop: []Product{Confluence}}); err != nil {
		t.Fatal(err)
	}
	if err := w.Apply(Change{Set: []Pick{{Confluence, "your-site.atlassian.net", "confluence-cloud"}}}); err != nil {
		t.Fatal(err)
	}
	for _, s := range w.Sources {
		if s.Kind == "confluence" && s.CredentialKey != "atlassian-cloud-token" {
			t.Errorf("a source added beside one on its host did not share its key: %+v", s)
		}
	}
}

func mustRender(t *testing.T, raw []byte) []byte {
	t.Helper()
	w, err := FromProfile(raw)
	if err != nil {
		t.Fatal(err)
	}
	return w.Render()
}

func TestNamesComeFromTheHost(t *testing.T) {
	for host, want := range map[string]string{
		"acme.atlassian.net":         "acme",
		"jira.example.com":           "example",
		"api.github.com":             "github",
		"gitlab.com":                 "gitlab",
		"wiki.corp.example.com":      "corp",
		"code.example.com:8443":      "example",
		"Jira_Main.Example.com":      "jira-main",
		"bitbucket.example.co.uk":    "example",
		"confluence.example":         "example",
		"stash.example.com":          "example",
		"git.example.com":            "example",
		"www.example.com":            "example",
		"gitlab.example.com":         "example",
		"tracker.example.com":        "tracker",
		"jira.atlassian.example.org": "atlassian",
	} {
		if got := SuggestName(host); got != want {
			t.Errorf("SuggestName(%q) = %q, want %q", host, got, want)
		}
	}
	if got := CredentialKey("acme.atlassian.net"); got != "acme-atlassian-net" {
		t.Errorf("CredentialKey = %q", got)
	}
	if got := CredentialKey("Jira.Example.com:8443"); got != "jira-example-com-8443" {
		t.Errorf("CredentialKey with a port = %q", got)
	}
	if got := SourceName("acme", Confluence); got != "acme-confluence" {
		t.Errorf("SourceName = %q", got)
	}
}
