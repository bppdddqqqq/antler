package setup

import (
	"errors"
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
