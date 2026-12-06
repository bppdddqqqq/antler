package cli

import (
	"github.com/bppdddqqqq/antler/pkg/tracker"
	"strings"
	"testing"

	pkgclient "github.com/bppdddqqqq/antler/pkg/client"
	"github.com/bppdddqqqq/antler/pkg/config"
)

// The table IS the function. A kind serves some roles and not others, and the
// single-answer form kindHasAdapter had could not say so once there were three
// roles -- it would have become one predicate per role, and "can this source
// fill this role" would have had as many spellings as there are roles.
//
// Asked through an unpinned source, which is how every shipped profile asks
// it: the kind selects its default contract, and the contract answers.
func TestKindServesRole(t *testing.T) {
	for _, tc := range []struct {
		kind string
		role config.Role
		want bool
	}{
		{"jira", config.RoleIssues, true},
		{"jira", config.RoleCode, false},
		{"jira", config.RoleWiki, false},
		{"bitbucket", config.RoleCode, true},
		{"bitbucket", config.RoleIssues, false},
		{"bitbucket", config.RoleWiki, false},
		{"confluence", config.RoleWiki, true},
		{"confluence", config.RoleIssues, false},
		{"confluence", config.RoleCode, false},
		// gitlab fills all three as of phase 6, and is the first kind to do
		// so. That is the phase's end condition, not a convenience: one
		// GitLab project is the container for issues, code and the wiki.
		{"gitlab", config.RoleCode, true},
		{"gitlab", config.RoleIssues, true},
		{"gitlab", config.RoleWiki, true},
		// Phase 8 adds github. Until then it must answer false rather than
		// panicking, which is what TestEveryRoleHasAnAdapterOrRefusesByName
		// turns into a sentence a person can read.
		{"github", config.RoleCode, true},
		{"gerrit", config.RoleCode, false},
		{"no-such-kind", config.RoleCode, false},
	} {
		c, _, err := pkgclient.ContractFor(config.Source{Name: "s", Kind: tc.kind})
		got := err == nil && contractServesRole(c.ID, tc.role)
		if got != tc.want {
			t.Errorf("%q serving %q = %v, want %v", tc.kind, tc.role, got, tc.want)
		}
	}
}

// A (kind, role) pair with no adapter must produce the typed refusal naming
// both, not a nil dereference and not a bare "unimplemented". The grand design
// names this as one of phase 1's new gates.
func TestEveryRoleHasAnAdapterOrRefusesByName(t *testing.T) {
	refused := 0
	for _, c := range pkgclient.Contracts() {
		kind := c.Kind
		for _, role := range config.AllRoles {
			if contractServesRole(c.ID, role) {
				continue
			}
			refused++
			err := pkgclient.UnimplementedRoleErr(config.Source{Name: "src-" + kind, Kind: kind}, role)
			if err == nil {
				t.Fatalf("%s/%s has no adapter and no refusal", kind, role)
			}
			msg := err.Error()
			if !strings.Contains(msg, kind) {
				t.Errorf("refusal for %s/%s is %q, which does not name the kind", kind, role, msg)
			}
			if !strings.Contains(msg, string(role)) {
				t.Errorf("refusal for %s/%s is %q, which does not name the role", kind, role, msg)
			}
		}
	}
	// If this reaches zero the loop above is asserting nothing, which is how a
	// gate stops being a gate without anybody editing it.
	if refused < 10 {
		t.Fatalf("only %d unserved pairs were checked; the table cannot be that full yet", refused)
	}
}

// antler tui asks for an issue and its comments in one request by type assertion
// (tracker.IssueWithCommentsReader), so an issues constructor that wrapped the
// Jira adapter would silently put the browser back to two requests per row --
// no error, just half a host's budget spent on nothing. Every Jira contract's
// constructor must hand over something that still answers.
func TestEveryJiraContractOffersTheOneRequestIssueDetail(t *testing.T) {
	checked := 0
	for _, c := range pkgclient.Contracts() {
		if c.Kind != "jira" || c.Issues == nil {
			continue
		}
		checked++
		iss := c.Issues(pkgclient.Deps{Contract: c})
		_, has := iss.(tracker.IssueWithCommentsReader)
		declares := iss.Capabilities().Can(tracker.FeatureIssueWithComments)
		// Data Center is measured and must offer it; Cloud is not and must
		// not declare it, or its comments failing would cost the description.
		want := c.Deployment != "cloud"
		if declares != want || (declares && !has) {
			t.Errorf("%s's issues adapter (%T): implements=%v declares=%v, want declared=%v and implemented where declared",
				c.ID, iss, has, declares, want)
		}
	}
	if checked < 2 {
		t.Fatalf("checked %d Jira contracts; the table has two", checked)
	}
}
