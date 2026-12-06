package githubv3

import (
	"testing"

	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// The compiler is the assertion.
var _ tracker.IssueWriter = (*Adapter)(nil)

func TestTheAdapterSatisfiesIssueWriter(t *testing.T) {}

// GitHub's REST API has no upload for an issue at all -- the web UI's
// drag-and-drop needs a browser session, not a token -- so the adapter must
// not offer one (#188). The vendored spec's only upload endpoints put a file
// in the repository or on a release, and neither is on the issue.
func TestGitHubDoesNotClaimAttachments(t *testing.T) {
	var w tracker.IssueWriter = (*Adapter)(nil)
	if _, ok := w.(tracker.IssueAttacher); ok {
		t.Error("the GitHub adapter claims IssueAttacher")
	}
}
