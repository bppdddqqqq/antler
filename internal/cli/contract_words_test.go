package cli

import (
	"testing"

	pkgclient "github.com/bppdddqqqq/antler/pkg/client"
	"github.com/bppdddqqqq/antler/pkg/config"
)

// TestTheContractRefusalsKeepTheirWords pins the three refusals the registry
// produces, byte for byte, so that moving the registry out of internal/cli
// cannot change a message a person reads.
//
// The supported list is the load-bearing part: jenkins-2 is in it because the
// registry carries a jenkins-2 row, and after the move that row is an identity
// row in pkg/client with the CI constructors kept here in ciAdapters. Dropping
// it from the public registry would drop it from this sentence.
func TestTheContractRefusalsKeepTheirWords(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{
			name: "unknown contract",
			err: func() error {
				_, _, err := pkgclient.ContractFor(config.Source{Name: "s", Kind: "jira", Contract: "jira-dc-9"})
				return err
			}(),
			want: `source "s" declares contract "jira-dc-9", which this build does not know.` + "\n" +
				"  supported: bitbucket-cloud, bitbucket-dc-10, confluence-cloud, confluence-dc-10, github-actions-saas-v3, github-saas-v3, gitlab-saas-v4, jenkins-2, jira-cloud, jira-dc-11",
		},
		{
			name: "unimplemented kind",
			err:  pkgclient.UnimplementedKindErr(config.Source{Name: "s", Kind: "nosuch"}),
			want: `source "s" is kind "nosuch", which no client implements`,
		},
		{
			name: "unimplemented role",
			err:  pkgclient.UnimplementedRoleErr(config.Source{Name: "s", Kind: "jira"}, config.RoleCI),
			want: `source "s" is kind "jira" under contract "jira-dc-11", which cannot fill the ci role in this build`,
		},
	}
	for _, c := range cases {
		if c.err == nil {
			t.Errorf("%s: no error", c.name)
			continue
		}
		if got := c.err.Error(); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
}

// TestEveryCIAdapterNamesAContractThePublicRegistryCarries pins the split
// between pkg/client's registry and the ci constructors kept here. A ci
// adapter keyed by an id the registry lacks could never be reached -- no
// source resolves to it, and the supported list would not name it -- and a
// registry row that ALSO had a constructor of its own would be a contract
// serving two roles from two places.
func TestEveryCIAdapterNamesAContractThePublicRegistryCarries(t *testing.T) {
	if len(ciAdapters) == 0 {
		t.Fatal("no ci adapters: the walk below would pass on nothing")
	}
	for id, ca := range ciAdapters {
		c, ok := pkgclient.ContractByID(id)
		if !ok {
			t.Errorf("ciAdapters[%q] names no contract in pkgclient.Contracts()", id)
			continue
		}
		if c.Issues != nil || c.Code != nil || c.Wiki != nil || c.IssuesWriter != nil || c.CodeWriter != nil {
			t.Errorf("contract %q has ci constructors here and a constructor of its own in pkg/client", id)
		}
		if ca.CI == nil {
			t.Errorf("ciAdapters[%q] has no reader; a ci row with only a writer is unreachable", id)
		}
		if !contractServesRole(id, config.RoleCI) {
			t.Errorf("contractServesRole(%q, ci) = false", id)
		}
	}
}

// TestTheRegistryCarriesTheActionsRowAsIdentityOnly pins GitHub Actions as a
// row of its own beside the code role's github-saas-v3: identity only in
// pkg/client, its ci constructors here, and never the default for a github
// source, so adding it repoints nobody.
func TestTheRegistryCarriesTheActionsRowAsIdentityOnly(t *testing.T) {
	const id = "github-actions-saas-v3"
	c, ok := pkgclient.ContractByID(id)
	if !ok {
		t.Fatalf("%s is not in the registry", id)
	}
	if c.Kind != "github" || c.Deployment != "saas" {
		t.Errorf("%s is %s/%s, want github/saas", id, c.Kind, c.Deployment)
	}
	if c.Issues != nil || c.Code != nil || c.Wiki != nil || c.IssuesWriter != nil || c.CodeWriter != nil {
		t.Errorf("%s has a constructor in pkg/client; it is an identity row", id)
	}
	if !contractServesRole(id, config.RoleCI) {
		t.Errorf("contractServesRole(%s, ci) = false", id)
	}
	if !contractWritesRole(id, config.RoleCI) {
		t.Errorf("contractWritesRole(%s, ci) = false", id)
	}
	if contractWritesRole("github-saas-v3", config.RoleCI) {
		t.Error("the code role's github row writes ci")
	}
	if contractServesRole("github-saas-v3", config.RoleCI) {
		t.Error("the code role's github row serves ci; a row serves its roles from one place")
	}
	if got, _ := pkgclient.DefaultContractID(config.Source{Kind: "github"}); got != "github-saas-v3" {
		t.Errorf("an unpinned github source resolves to %s", got)
	}
}
