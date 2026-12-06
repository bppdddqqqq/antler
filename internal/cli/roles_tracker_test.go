package cli

import (
	"strings"
	"testing"

	"context"
	"github.com/bppdddqqqq/antler/internal/secret"
	pkgclient "github.com/bppdddqqqq/antler/pkg/client"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// envForIssuesKind builds an Env whose `issues` role is filled by a source of
// the given kind, so the tracker adapter lookup can be exercised without a
// server -- the issues-role sibling of envForKind in roles_forge_test.go.
func envForIssuesKind(t *testing.T, kind string) *Env {
	t.Helper()
	return &Env{
		Opts:  &Options{},
		Store: secret.Fake{"test-key": "tok"},
		Cfg: &config.Config{
			Resolution: &config.Resolution{
				Org: "test-org",
				Roles: map[config.Role]config.Source{
					config.RoleIssues: {Name: "test-issues", Kind: kind, Host: "issues.example.invalid", CredentialKey: "test-key"},
				},
			},
		},
	}
}

// jira is the one kind this task gives a tracker adapter, so issues() must
// admit it -- the seam the next five tasks build on.
func TestAJiraIssuesRoleIsAdmitted(t *testing.T) {
	tr, src, err := envForIssuesKind(t, "jira").issues(config.RoleIssues)
	if err != nil {
		t.Fatalf("jira has a tracker adapter and issues() refused it: %v", err)
	}
	if tr == nil {
		t.Fatal("issues() admitted the source but returned no tracker.Issues")
	}
	if src.Name != "test-issues" {
		t.Fatalf("issues() returned source %+v, want the resolved test-issues source", src)
	}
}

// A kind nothing implements refuses by name, the same message pkgclient.UnimplementedKindErr
// gives every other role -- there is exactly one place this wording lives.
func TestAKindWithNoTrackerRefusesByName(t *testing.T) {
	_, _, err := envForIssuesKind(t, "gerrit").issues(config.RoleIssues)
	if err == nil {
		t.Fatal("expected a refusal for a kind no tracker adapter implements")
	}
	for _, want := range []string{`"test-issues"`, `"gerrit"`, "no client implements"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("refusal %q does not mention %s", err, want)
		}
	}
}

// The kind is decided before transport.New runs, so a kind nothing serves never
// pays for a credential read -- the same rail Opener.Code/code carry for the code
// role. A Store that fails every lookup pins that Opener.Issues never asks it for
// an unimplemented kind.
func TestNewIssuesNeverReadsACredentialForAKindWithNoAdapter(t *testing.T) {
	env := &Env{
		Opts:  &Options{},
		Store: secret.Fake{}, // every Get fails: nothing is in the map
		Cfg: &config.Config{
			Resolution: &config.Resolution{
				Org: "test-org",
				Roles: map[config.Role]config.Source{
					config.RoleIssues: {Name: "test-issues", Kind: "gerrit", Host: "issues.example.invalid", CredentialKey: "test-key"},
				},
			},
		},
	}
	src, err := env.source(config.RoleIssues)
	if err != nil {
		t.Fatal(err)
	}
	tr, err := env.opener().Issues(src)
	if err != nil {
		t.Fatalf("Opener.Issues must not error for a kind it declines to serve: %v", err)
	}
	if tr != nil {
		t.Fatal("Opener.Issues returned an adapter for a kind that has none")
	}
}

// TestAnAssigneeLoginIsRefusedWhereThereAreNoLogins.
//
// Jira Cloud has no usernames on any API version, so `assignee = "p.sample"`
// matches nobody. Sending it anyway returns a 400 naming a field the user
// never typed, which is the class of failure Capabilities exists to turn into
// a sentence.
//
// The check lives in searchIssues rather than in the adapter because by the
// time a query reaches Search it is raw JQL, and a login inside it is
// indistinguishable from any other clause.
func TestAnAssigneeLoginIsRefusedWhereThereAreNoLogins(t *testing.T) {
	iq := pkgclient.IssueQuery{
		JQL:   `project = X AND assignee = "someone"`,
		Query: tracker.Query{Project: "X", Assignee: "someone"},
	}
	// A source DECLARING the Cloud contract -- which is the only way a source
	// is Cloud now, the hostname having stopped being evidence.
	env := &Env{
		Opts:  &Options{},
		Store: secret.Fake{"test-key": "tok"},
		Cfg: &config.Config{
			Resolution: &config.Resolution{
				Org: "test-org",
				Roles: map[config.Role]config.Source{
					config.RoleIssues: {
						Name: "test-issues", Kind: "jira", Host: "issues.example.invalid",
						CredentialKey: "test-key", Contract: "jira-cloud",
					},
				},
			},
		},
	}
	_, _, _, _, err := env.searchIssues(context.Background(), iq, 10)
	if err == nil {
		t.Fatal("an assignee login must be refused on a tracker with no logins")
	}
	if !strings.Contains(err.Error(), "--assignee") || !strings.Contains(err.Error(), "--mine") {
		t.Errorf("refusal %q should name the flag that failed and the one that works", err)
	}
}
