package setup

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/config"
)

func TestParseProductNamesEveryWord(t *testing.T) {
	if p, err := ParseProduct("Jenkins"); err != nil || p != Jenkins {
		t.Errorf("ParseProduct(Jenkins) = %q, %v", p, err)
	}
	if p, err := ParseProduct("actions"); err != nil || p != Actions {
		t.Errorf("ParseProduct(actions) = %q, %v", p, err)
	}
	if _, err := ParseProduct("travis"); err == nil || !strings.Contains(err.Error(), "jira, confluence, github, gitlab, bitbucket, jenkins or actions") {
		t.Errorf("ParseProduct(travis) = %v", err)
	}
}

func TestTheCIProductsSayWhatTheyAre(t *testing.T) {
	if Jenkins.Name() != "Jenkins" || Actions.Name() != "GitHub Actions" {
		t.Errorf("names: %q, %q", Jenkins.Name(), Actions.Name())
	}
	if Actions.Kind() != "github" || Jenkins.Kind() != "jenkins" {
		t.Errorf("kinds: %q, %q", Actions.Kind(), Jenkins.Kind())
	}
	if !Jenkins.SingleContract() || Jira.SingleContract() {
		t.Error("SingleContract: Jenkins is single, Jira is not")
	}
	if Jenkins.CodeHost() {
		t.Error("Jenkins is not a code host")
	}
	if !Jenkins.IsCI() || !Actions.IsCI() || GitHub.IsCI() {
		t.Error("IsCI")
	}
}

func TestContractsForCI(t *testing.T) {
	for p, want := range map[Product]string{Jenkins: "jenkins-2", Actions: "github-actions-saas-v3"} {
		if got, err := ContractFor(p, ""); err != nil || got != want {
			t.Errorf("ContractFor(%s) = %q, %v; want %q", p, got, err, want)
		}
	}
	if d := deploymentOf("github-actions-saas-v3"); d != "saas" {
		t.Errorf("deploymentOf = %q", d)
	}
}

func TestRolesFillCI(t *testing.T) {
	for _, c := range []struct {
		in   []Product
		want map[config.Role]Product
	}{
		{[]Product{Jenkins}, map[config.Role]Product{config.RoleCI: Jenkins}},
		{[]Product{GitHub, Actions}, map[config.Role]Product{config.RoleIssues: GitHub, config.RoleCode: GitHub, config.RoleCI: Actions}},
		{[]Product{Jira, Bitbucket, Jenkins}, map[config.Role]Product{config.RoleIssues: Jira, config.RoleCode: Bitbucket, config.RoleCI: Jenkins}},
	} {
		got, err := Roles(c.in)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("Roles(%v) = %v, %v; want %v", c.in, got, err, c.want)
		}
	}
	for _, c := range []struct {
		in   []Product
		want string
	}{
		{[]Product{Actions}, "GitHub Actions needs GitHub in the same workspace"},
		{[]Product{GitHub, Jenkins, Actions}, "a workspace runs its builds on Jenkins or GitHub Actions, not both; drop the one it has first (antler setup edit <name> --drop jenkins, or --drop actions)"},
		{nil, "choose at least one of Jira, Confluence, GitHub, GitLab, Bitbucket or Jenkins"},
	} {
		if _, err := Roles(c.in); err == nil || err.Error() != c.want {
			t.Errorf("Roles(%v) error = %v; want %q", c.in, err, c.want)
		}
	}
}

func TestJenkinsAddresses(t *testing.T) {
	for in, want := range map[string]string{
		"https://jenkins.example.com/job/team/job/repo/":          "jenkins.example.com",
		"jenkins.example.com:8443":                                "jenkins.example.com:8443",
		"https://jenkins.example.com/blue/organizations/jenkins/": "jenkins.example.com",
		// Where a Jenkins behind a sign-in realm sends a browser.
		"https://jenkins.example.com/securityRealm/commenceLogin?from=%2F": "jenkins.example.com",
		"https://jenkins.example.com/queue/":                               "jenkins.example.com",
	} {
		if got, err := HostOf(Jenkins, in); err != nil || got != want {
			t.Errorf("HostOf(Jenkins, %q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := HostOf(Jenkins, "https://example.com/jenkins/"); !errors.Is(err, errContextPath) {
		t.Errorf("a Jenkins under a context path = %v, want errContextPath", err)
	}
	if got, err := HostOf(Actions, "github.com"); err != nil || got != "api.github.com" {
		t.Errorf("HostOf(Actions, github.com) = %q, %v", got, err)
	}
}

func TestSuggestNameSkipsCIWords(t *testing.T) {
	for host, want := range map[string]string{"jenkins.acme.com": "acme", "ci.acme.io": "acme"} {
		if got := SuggestName(host); got != want {
			t.Errorf("SuggestName(%q) = %q, want %q", host, got, want)
		}
	}
}

const jenkinsProfile = `{
  "schema": "3.7",
  "name": "acme",
  "sources": {
    "acme-jira": {"kind": "jira", "host": "jira.example.com", "credentialKey": "jira-example-com", "contract": "jira-dc-11"},
    "acme-jenkins": {"kind": "jenkins", "host": "jenkins.example.com", "credentialKey": "jenkins-example-com", "contract": "jenkins-2"}
  },
  "organisations": {"acme": {
    "roles": {"issues": "acme-jira", "ci": "acme-jenkins"},
    "defaults": {"jenkins": {"folders": ["team"]%s}}
  }}
}`

const handRepos = `, "repos": {"týmový-repo": {"pullRequests": "team/týmový-repo.pullrequests", "branches": "team/týmový-repo.commit.check"}, "other": {"branches": "team/other.branches"}}`

func jenkinsWithRepos() []byte { return []byte(fmt.Sprintf(jenkinsProfile, handRepos)) }

func actionsProfile(actionsKey string) []byte {
	return []byte(`{
  "schema": "3.7",
  "name": "acme",
  "sources": {
    "acme-github": {"kind": "github", "host": "api.github.com", "credentialKey": "api-github-com", "contract": "github-saas-v3", "public": true},
    "acme-actions": {"kind": "github", "host": "api.github.com", "credentialKey": "` + actionsKey + `", "contract": "github-actions-saas-v3", "public": true}
  },
  "organisations": {"acme": {
    "roles": {"issues": "acme-github", "code": "acme-github", "ci": "acme-actions"},
    "defaults": {"github": {"repos": ["acme/widgets"]}}
  }}
}`)
}

func TestAJenkinsProfileRoundTrips(t *testing.T) {
	w, err := Editable([]byte(fmt.Sprintf(jenkinsProfile, "")))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(w.JenkinsFolders, []string{"team"}) {
		t.Errorf("folders = %v", w.JenkinsFolders)
	}
	if !reflect.DeepEqual(w.Products(), []Product{Jira, Jenkins}) {
		t.Errorf("products = %v", w.Products())
	}
}

func jenkinsReposOf(t *testing.T, raw []byte) any {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	d := doc["organisations"].(map[string]any)["acme"].(map[string]any)["defaults"].(map[string]any)
	return d["jenkins"].(map[string]any)["repos"]
}

func TestAHandWrittenJenkinsReposSurvivesAnEdit(t *testing.T) {
	raw := jenkinsWithRepos()
	w, err := Editable(raw)
	if err != nil {
		t.Fatal(err)
	}
	p := "NEW"
	if err := w.Apply(Change{Project: &p}); err != nil {
		t.Fatal(err)
	}
	if got, want := jenkinsReposOf(t, w.Render()), jenkinsReposOf(t, raw); !reflect.DeepEqual(got, want) {
		t.Errorf("jenkins.repos = %v, want %v", got, want)
	}
}

func TestAnActionsProfileRoundTrips(t *testing.T) {
	w, err := Editable(actionsProfile("api-github-com"))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(w.Products(), []Product{GitHub, Actions}) {
		t.Errorf("products = %v", w.Products())
	}
}

func TestActionsOnAnotherCredentialIsNotEditable(t *testing.T) {
	_, err := Editable(actionsProfile("other-key"))
	var ne *NotEditableError
	if !errors.As(err, &ne) || !strings.Contains(ne.Reason, "acme-actions") {
		t.Errorf("err = %v", err)
	}
}

func TestActionsWithNoGitHubSourceSaysSo(t *testing.T) {
	raw := `{"schema": "3.7", "name": "acme",
  "sources": {"acme-actions": {"kind": "github", "host": "api.github.com", "credentialKey": "api-github-com", "contract": "github-actions-saas-v3", "public": true}},
  "organisations": {"acme": {"roles": {"ci": "acme-actions"}}}}`
	_, err := Editable([]byte(raw))
	var ne *NotEditableError
	if !errors.As(err, &ne) || !strings.Contains(ne.Reason, "has no GitHub source for it to share") {
		t.Errorf("err = %v", err)
	}
}

func TestAnUnknownJenkinsSettingIsNotEditable(t *testing.T) {
	raw := strings.Replace(fmt.Sprintf(jenkinsProfile, ""), `"folders": ["team"]`, `"folders": ["team"], "timeout": 5`, 1)
	_, err := Editable([]byte(raw))
	var ne *NotEditableError
	if !errors.As(err, &ne) || !strings.Contains(ne.Reason, "organisations.acme.defaults.jenkins.timeout") {
		t.Errorf("err = %v", err)
	}
}

func TestNewGivesActionsGitHubsCredential(t *testing.T) {
	w, err := New("acme", []Pick{{GitHub, "api.github.com", "github-saas-v3"}, {Actions, "api.github.com", "github-actions-saas-v3"}}, "", []string{"acme/widgets"})
	if err != nil {
		t.Fatal(err)
	}
	s := w.Sources[w.source(Actions)]
	if s.Name != "acme-actions" || s.Kind != "github" || s.CredentialKey != "api-github-com" || s.Contract != "github-actions-saas-v3" {
		t.Errorf("source = %+v", s)
	}
	if w.Roles[config.RoleCI] != "acme-actions" {
		t.Errorf("ci = %q", w.Roles[config.RoleCI])
	}
	if _, err := Editable(w.Render()); err != nil {
		t.Errorf("Editable: %v", err)
	}
}

func TestDroppingJenkinsTakesItsSettings(t *testing.T) {
	w, err := Editable(jenkinsWithRepos())
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Apply(Change{Drop: []Product{Jenkins}}); err != nil {
		t.Fatal(err)
	}
	if w.source(Jenkins) >= 0 || w.Roles[config.RoleCI] != "" {
		t.Errorf("jenkins left: %+v %v", w.Sources, w.Roles)
	}
	if strings.Contains(string(w.Render()), `"jenkins"`) {
		t.Errorf("render still holds jenkins:\n%s", w.Render())
	}
}

func TestSwitchingCIIsRefusedUntilTheOtherIsDropped(t *testing.T) {
	w, err := Editable(actionsProfile("api-github-com"))
	if err != nil {
		t.Fatal(err)
	}
	before := string(w.Render())
	pick := Pick{Jenkins, "jenkins.example.com", "jenkins-2"}
	if err := w.Apply(Change{Set: []Pick{pick}}); err == nil || !strings.Contains(err.Error(), "not both") {
		t.Errorf("err = %v", err)
	}
	if string(w.Render()) != before {
		t.Error("a refused change moved the workspace")
	}
	if err := w.Apply(Change{Set: []Pick{pick}, Drop: []Product{Actions}}); err != nil {
		t.Errorf("switch: %v", err)
	}
	if w.source(Jenkins) < 0 || w.source(Actions) >= 0 {
		t.Errorf("sources = %+v", w.Sources)
	}
}

func TestFoldersNeedJenkins(t *testing.T) {
	w, err := Editable(actionsProfile("api-github-com"))
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Apply(Change{Folders: []string{"team"}}); err == nil || err.Error() != "folders are Jenkins folders, and acme has no Jenkins" {
		t.Errorf("err = %v", err)
	}
	j, err := Editable([]byte(fmt.Sprintf(jenkinsProfile, "")))
	if err != nil {
		t.Fatal(err)
	}
	if err := j.SetFolders([]string{"a/b"}); err == nil || err.Error() != `"a/b" is not a top-level Jenkins folder: a name without /` {
		t.Errorf("err = %v", err)
	}
	if err := j.SetFolders([]string{"a", "b", "a", " b "}); err != nil || !reflect.DeepEqual(j.JenkinsFolders, []string{"a", "b"}) {
		t.Errorf("duplicates kept: %v, %v", j.JenkinsFolders, err)
	}
	if err := j.Apply(Change{Folders: []string{}}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(j.Render()), `"folders": []`) {
		t.Errorf("render:\n%s", j.Render())
	}
}

func TestMovingGitHubMovesActionsWithIt(t *testing.T) {
	w, err := Editable(actionsProfile("api-github-com"))
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Apply(Change{Set: []Pick{{GitHub, "github.example.com", "github-saas-v3"}}}); err != nil {
		t.Fatal(err)
	}
	g, a := w.Sources[w.source(GitHub)], w.Sources[w.source(Actions)]
	if g.Host != "github.example.com" || a.Host != g.Host || a.Public || a.CredentialKey != g.CredentialKey || a.Contract != ActionsContract {
		t.Errorf("github = %+v, actions = %+v", g, a)
	}
	if _, err := Editable(w.Render()); err != nil {
		t.Errorf("Editable after the move: %v", err)
	}
}

func TestDroppingGitHubUnderActionsIsRefused(t *testing.T) {
	w, err := Editable(actionsProfile("api-github-com"))
	if err != nil {
		t.Fatal(err)
	}
	before := string(w.Render())
	err = w.Apply(Change{Drop: []Product{GitHub}})
	if err == nil || !strings.Contains(err.Error(), "GitHub Actions needs GitHub in the same workspace") {
		t.Errorf("err = %v", err)
	}
	if string(w.Render()) != before {
		t.Error("a refused change moved the workspace")
	}
}

func TestAnActionsProfileSurvivesAnUnrelatedEdit(t *testing.T) {
	w, err := Editable(actionsProfile("api-github-com"))
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Apply(Change{Repos: []string{"acme/gadgets"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := Editable(w.Render()); err != nil {
		t.Errorf("Editable: %v", err)
	}
}
