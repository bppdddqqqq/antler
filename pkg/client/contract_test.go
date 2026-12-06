package client

import (
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/config"
)

// TestContractForRefusesAnUnknownIdAndNamesTheSupportedSet is D2's third
// refusal. A profile pinned to a contract this build does not have must be
// told WHICH contracts exist -- that is what gradual version support rests on,
// and "unknown contract" alone leaves a reader with nowhere to go.
func TestContractForRefusesAnUnknownIdAndNamesTheSupportedSet(t *testing.T) {
	_, _, err := ContractFor(config.Source{Name: "old", Kind: "jira", Contract: "jira-dc-9"})
	if err == nil {
		t.Fatal("an unknown contract id must be refused")
	}
	msg := err.Error()
	if !strings.Contains(msg, "jira-dc-9") {
		t.Errorf("refusal %q does not name the id it refused", msg)
	}
	for _, want := range []string{"jira-dc-11", "jira-cloud", "gitlab-saas-v4"} {
		if !strings.Contains(msg, want) {
			t.Errorf("refusal %q does not name the supported contract %q", msg, want)
		}
	}
}

// TestAPinnedContractIsReportedAsPinned separates "asserts nothing yet" from
// "asserts this". D2 gives the unpinned case no pseudo-id deliberately:
// an id would make doctor.sh report a mismatch where the honest report is
// that the source has made no claim.
func TestAPinnedContractIsReportedAsPinned(t *testing.T) {
	c, pinned, err := ContractFor(config.Source{Name: "s", Kind: "jira", Contract: "jira-cloud"})
	if err != nil {
		t.Fatalf("jira-cloud is a known contract: %v", err)
	}
	if !pinned {
		t.Error("a source declaring a contract must report pinned = true")
	}
	if c.ID != "jira-cloud" {
		t.Errorf("ContractFor returned %q, want jira-cloud", c.ID)
	}
	if c.Deployment != "cloud" {
		t.Errorf("jira-cloud deployment = %q, want cloud", c.Deployment)
	}
}

// TestAnUnpinnedSourceResolvesToItsDataCentreDefault pins the other half:
// every shipped profile is unpinned (D11), so this is the path every real
// source takes today. A default silently repointing to a Cloud contract would
// change which server an organisation talks to, with no config change.
func TestAnUnpinnedSourceResolvesToItsDataCentreDefault(t *testing.T) {
	want := map[string]string{
		"jira": "jira-dc-11", "bitbucket": "bitbucket-dc-10",
		"confluence": "confluence-dc-10", "gitlab": "gitlab-saas-v4",
		"github": "github-saas-v3",
	}
	for kind, id := range want {
		c, pinned, err := ContractFor(config.Source{Name: "s", Kind: kind})
		if err != nil {
			t.Errorf("%s: %v", kind, err)
			continue
		}
		if pinned {
			t.Errorf("%s: declared nothing but reports pinned", kind)
		}
		if c.ID != id {
			t.Errorf("%s resolved to %q, want %q", kind, c.ID, id)
		}
	}
}

// TestEveryContractsKindIsOneWeAccept guards the Kind/Contract split D2 makes.
// Kind stays jira/bitbucket/confluence/gitlab because roles.go:settingSection
// returns it as the effective-config section name: a contract inventing a new
// kind would file an organisation's field overrides under a section nothing
// reads, which is a wrong answer with no error.
func TestEveryContractsKindIsOneWeAccept(t *testing.T) {
	ok := map[string]bool{"jira": true, "bitbucket": true, "confluence": true, "gitlab": true, "github": true, "jenkins": true}
	for _, c := range Contracts() {
		if !ok[c.Kind] {
			t.Errorf("contract %q has kind %q, which is not a settings section name", c.ID, c.Kind)
		}
	}
}

// TestEveryDefaultNamesARegisteredContract stops the default table drifting
// from the registry. A default naming a contract nobody registered would make
// every unpinned source of that kind fail with an internal error.
func TestEveryDefaultNamesARegisteredContract(t *testing.T) {
	for kind, id := range defaultContract {
		if _, ok := ContractByID(id); !ok {
			t.Errorf("kind %q defaults to %q, which is not in the registry", kind, id)
		}
	}
}

// TestTheContractIdsAreAlsoKnownToConfig closes the one duplication the
// layering forces.
//
// pkg/config sits BELOW pkg/client and cannot import the contract
// table, but it must still reject a profile declaring a contract nobody
// implements -- catching that at load time rather than at the first command
// that uses the source. So config carries its own copy of the id list, and
// this test fails when the two drift.
func TestTheContractIdsAreAlsoKnownToConfig(t *testing.T) {
	// The list as pkg/config/schema3_test.go's knownContractID spells it.
	known := map[string]bool{
		"jira-dc-11": true, "jira-cloud": true,
		"bitbucket-dc-10": true, "bitbucket-cloud": true,
		"confluence-dc-10": true, "confluence-cloud": true,
		"gitlab-saas-v4": true, "github-saas-v3": true, "github-actions-saas-v3": true, "jenkins-2": true,
	}
	for _, c := range Contracts() {
		if !known[c.ID] {
			t.Errorf("contract %q is in the registry but not in pkg/config's copy; "+
				"a profile declaring it would be rejected at load", c.ID)
		}
		delete(known, c.ID)
	}
	for id := range known {
		t.Errorf("pkg/config accepts contract %q, which the registry does not carry; "+
			"a profile declaring it would load and then fail at the first command", id)
	}
}
