package cli

import (
	"path/filepath"
	"testing"

	"github.com/bppdddqqqq/antler/internal/state"
)

// C4/found-in-planning: runIssue marked seen under the pre-migration
// spelling "jira:"+KEY regardless of which source answered, so an
// interactive `antler issue` against a v2 ledger wrote a v1-spelled key right
// back into it -- forking the ledger the moment a v2-spelled reader
// (status, issues, mine) and this v1-spelled writer disagreed about the
// same entity.
//
// Built on issue_json_test.go's own httptest harness rather than a profiled
// listRun against tests/fixtures/replay/issue: that fixture's recorded
// request carries a profile's alwaysShowFields in its "fields" query, which
// folds into the replay key's hash (pkg/transport.replayKey), so any
// profile whose field list differs -- log-example's is empty -- asks for a
// request nothing was recorded for. issueServer answers any query the same
// way, which is all this test needs: it is the SPELLING the mark lands
// under, not the request, that is under test here.
func TestRunIssueMarksUnderTheV2Key(t *testing.T) {
	path := filepath.Join(t.TempDir(), "seen.json")
	h := newIssueModelHarness(t, issueServer)
	h.env.IsTTY = true
	// Override newIssueModelHarness's own ANTLER_STATE (a bare temp DIRECTORY,
	// fine there only because IsTTY defaults false and markSeen never runs) --
	// this test sets IsTTY true, so it needs a real file path for markSeen's
	// Save to land in.
	t.Setenv("ANTLER_STATE", path)
	h.run(t, issueRegistration(h.env.Cfg), "issue", "PROJ-100")

	seen := state.Load(path, nil).Seen()
	if _, ok := seen["test-issues:PROJ-100"]; !ok {
		t.Fatalf("issue did not mark under the v2 ref key; seen=%v", seen)
	}
	if _, ok := seen["jira:PROJ-100"]; ok {
		t.Fatalf("issue marked under the old v1 spelling, forking the ledger: %v", seen)
	}
}
