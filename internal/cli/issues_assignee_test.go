package cli

import (
	"context"
	"strings"
	"testing"
)

// The counterpart to TestAnAssigneeLoginIsRefusedWhereThereAreNoLogins in
// roles_tracker_test.go, which covers the refusal. This is the half that was
// missing, and it is the one that stops the guard being written as "refuse
// every assignee": Data Center DOES have logins, so the same clause must run.
//
// A capability-conditional refusal needs both sides tested or only one of its
// two answers is graded -- and the ungraded one here is the common case, since
// every Data Center source in this repo takes a login.
func TestAnAssigneeLoginIsAcceptedByDataCentre(t *testing.T) {
	env, calls := newIssuesHarness(t, "CONFIGURED") // unpinned contract -> Data Center

	iq, err := issuesFilter(env.jiraProjects(""), false, "a.person", false, "updated")
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, shown, err := env.searchIssues(context.Background(), iq, 20)
	if err != nil {
		t.Fatalf("Data Center takes a login in an assignee clause, and this was refused: %v", err)
	}
	if !strings.Contains(shown, `assignee = "a.person"`) {
		t.Errorf("the query does not carry the assignee clause: %q", shown)
	}
	if *calls == 0 {
		t.Error("nothing was sent for a query that should have run")
	}
}
