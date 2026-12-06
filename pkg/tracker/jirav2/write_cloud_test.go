package jirav2

import (
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// adapterOn builds an adapter bound to a host, without connecting to it.
// Only the host matters here: both functions under test are pure.
// adapterOn builds an adapter for a DEPLOYMENT. It used to take a host and let
// the adapter sniff it; the host is retained only because some callers below
// assert on what a request carried.
func adapterOn(t *testing.T, host, deployment string) *Adapter {
	t.Helper()
	c, err := transport.New(config.Target{Name: "t", Kind: "jira", Host: host, CredentialKey: "k", Deployment: deployment},
		secret.Credentials(secret.Fake{"k": "tok"}), transport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return New(c, deployment)
}

// /rest/api/2 is served by Cloud as well as Data Center, and the two name a
// USER differently in a write. Both were measured against a real Cloud site
// on 2026-09-21, and both failed in ways worth remembering:
//
//	body  {"name": <login>}      -> HTTP 400, "the only parameter identifying
//	                                a user in strict GDPR mode may be
//	                                accountId". Loud and specific.
//	query ?username=<login>      -> HTTP 401, which transport translates to "the
//	                                token was rejected: the PAT is invalid or
//	                                expired" -- a perfectly good credential
//	                                reported as a dead one. That is the bad
//	                                kind, and the reason this is a test.
//
// The two are asserted separately because collapsing them is the mistake
// that was actually made while fixing this: Data Center's body field is
// "name" but its watcher query parameter is "username", and one function
// answering both sent ?name= to Data Center.
func TestTheUserFieldAndTheUserQueryParamFollowTheDeployment(t *testing.T) {
	// The deployment decides, not the hostname. The host-suffix cases this
	// table used to carry went with the rule they were testing: which
	// deployment a source is, is configuration now, so a Cloud site on any
	// hostname behaves the same and an undeclared one is Data Center.
	for _, c := range []struct{ deployment, field, query string }{
		{"", "name", "username"},
		{"dc", "name", "username"},
		{"cloud", "accountId", "accountId"},
	} {
		a := adapterOn(t, "jira.example.invalid", c.deployment)
		if got := a.userField(); got != c.field {
			t.Errorf("%q: body field %q, want %q", c.deployment, got, c.field)
		}
		if got := a.userQueryParam(); got != c.query {
			t.Errorf("%q: query param %q, want %q", c.deployment, got, c.query)
		}
	}
	// They are NOT the same word on Data Center, which is the whole point of
	// there being two of them.
	dc := adapterOn(t, "jira.example.invalid", "")
	if dc.userField() == dc.userQueryParam() {
		t.Error("the body field and the query parameter collapsed into one word")
	}
}
