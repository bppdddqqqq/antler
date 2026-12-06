package jirav2

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// searchHarness answers a search and records the PATH it was asked for.
//
// A request assertion rather than a --dry-run or a replay: the correctness of
// this change IS the request. Replay could not catch it either, because replay
// is keyed on the request and would simply decline to serve a path nobody
// recorded -- which is issue #41's defect exactly, a test passing while
// grading none of the code it names.
func searchHarness(t *testing.T, deployment, body string) (*Adapter, *[]string) {
	t.Helper()
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.EscapedPath())
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	c, err := transport.New(config.Target{
		Name: "t", Kind: "jira",
		Host:          strings.TrimPrefix(srv.URL, "http://"),
		CredentialKey: "k",
		Deployment:    deployment,
	}, secret.Credentials(secret.Fake{"k": "tok"}), transport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSchemeForTest("http", srv.Client())
	return New(c, deployment), &asked
}

// TestTheSearchEndpointFollowsTheDeployment.
//
// Measured (P0, 2026-09-21, on two independent tenants): POST
// /rest/api/2/search answers HTTP 410 Gone on Cloud with a migration notice,
// and /rest/api/3/search answers 410 as well -- so this is not a version
// difference, the endpoint is GONE. POST /rest/api/2/search/jql answers 200.
// Data Center still serves /search.
//
// It is the one place "Cloud is Data Center with a different wire format" is
// false, and everything that searches depends on it: antler jql, antler issues, antler
// mine, log's watched-issue refresh, and the TUI's issue screens.
func TestTheSearchEndpointFollowsTheDeployment(t *testing.T) {
	for _, c := range []struct{ deployment, want string }{
		{"", "/rest/api/2/search"},
		{"dc", "/rest/api/2/search"},
		{"cloud", "/rest/api/2/search/jql"},
	} {
		a, asked := searchHarness(t, c.deployment, `{"issues":[],"total":0}`)
		if _, _, err := a.Search(context.Background(), tracker.Query{Raw: "project = X"}, 10); err != nil {
			t.Fatalf("%q: %v", c.deployment, err)
		}
		if len(*asked) != 1 || (*asked)[0] != c.want {
			t.Errorf("deployment %q asked %v, want [%s]", c.deployment, *asked, c.want)
		}
	}
}

// TestCloudReportsAnUnknownTotalRatherThanThePageSize.
//
// The replacement endpoint's response keys are exactly {issues,
// nextPageToken, isLast} -- there is no total. Reporting len(issues) would
// print "2 matching; showing 2" when there are thousands, which is a number
// that looks right and is wrong exactly when the answer matters most. That is
// the trap GitLab's missing X-Total already established the convention for.
func TestCloudReportsAnUnknownTotalRatherThanThePageSize(t *testing.T) {
	const page = `{"issues":[{"id":"1","key":"A-1","fields":{}},{"id":"2","key":"A-2","fields":{}}],"isLast":false}`
	a, _ := searchHarness(t, "cloud", page)
	issues, total, err := a.Search(context.Background(), tracker.Query{Raw: "project = X"}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != 2 {
		t.Fatalf("got %d issues, want 2", len(issues))
	}
	if total != TotalUnknown {
		t.Errorf("total = %d, want TotalUnknown (%d) -- len(issues) is a number that looks right and is wrong",
			total, TotalUnknown)
	}
}

// Data Center still sends a total, and it must still be reported verbatim.
func TestDataCentreStillReportsItsTotal(t *testing.T) {
	a, _ := searchHarness(t, "", `{"issues":[{"id":"1","key":"A-1","fields":{}}],"total":874}`)
	_, total, err := a.Search(context.Background(), tracker.Query{Raw: "project = X"}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if total != 874 {
		t.Errorf("total = %d, want 874", total)
	}
}

// Cloud has no usernames on any API version, so it must not claim it can take
// a login in an assignee clause. A tracker declaring a capability its server
// has not got fails at the server, with a 400 naming a field the user never
// typed.
func TestCloudDoesNotClaimItCanAssignByLogin(t *testing.T) {
	if New(nil, "cloud").Capabilities().Can(tracker.FeatureAssigneeByLogin) {
		t.Error("the Cloud adapter claims FeatureAssigneeByLogin; Cloud has no logins")
	}
	if !New(nil, "").Capabilities().Can(tracker.FeatureAssigneeByLogin) {
		t.Error("Data Center stopped claiming FeatureAssigneeByLogin")
	}
}
