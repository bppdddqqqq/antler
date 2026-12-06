package config

import (
	"encoding/json"
	"testing"
)

// targetLookupProfile is a synthetic organisation with a code host, so the
// lookup is tested in a tree that ships no profile too.
const targetLookupProfile = `{
  "schema": "3.0", "name": "lookup", "confidential": true,
  "sources": {
    "lookup-jira": {"kind": "jira", "host": "jira.lookup.example", "credentialKey": "lookup-jira"},
    "lookup-bitbucket": {"kind": "bitbucket", "host": "git.lookup.example", "credentialKey": "lookup-bitbucket"}
  },
  "organisations": {
    "lookup": {"roles": {"issues": "lookup-jira", "code": "lookup-bitbucket"}}
  }
}`

func TestTargetLookup(t *testing.T) {
	d, err := parseDocument([]byte(targetLookupProfile), "lookup.json")
	if err != nil {
		t.Fatal(err)
	}
	c := builtin()
	if err := applyDocument(c, d); err != nil {
		t.Fatal(err)
	}
	tg, ok := c.Target("bitbucket")
	if !ok || tg.Kind != "bitbucket" {
		t.Fatalf("bitbucket target not resolvable: %+v ok=%v", tg, ok)
	}
	if _, ok := c.Target("nope"); ok {
		t.Fatal("an unknown target must report absent, not a zero value")
	}
}

func TestSourceTargetCarriesEveryFieldAClientNeeds(t *testing.T) {
	s := Source{
		Name: "acme-jira", Kind: "jira-cloud",
		Host: "example.atlassian.net", CredentialKey: "k",
		AccountEmail: "someone@example.invalid",
	}
	tg := s.Target()
	if tg.Name != "acme-jira" || tg.Kind != "jira-cloud" ||
		tg.Host != "example.atlassian.net" || tg.CredentialKey != "k" {
		t.Fatalf("target = %+v", tg)
	}
	// The email is the field this method exists for: Basic auth needs it, and
	// four hand-written literals is four places to forget it.
	if tg.AccountEmail != "someone@example.invalid" {
		t.Fatalf("AccountEmail = %q, want someone@example.invalid", tg.AccountEmail)
	}
}

// A source's request budget is declared in its profile and read by
// pkg/transport, which cannot read a profile -- so Target() is the only way
// it gets there, and a budget dropped here paces the host at the default with
// no error anywhere.
func TestAProfilesRequestBudgetReachesTheTarget(t *testing.T) {
	var s Source
	if err := json.Unmarshal([]byte(`{"kind": "jira", "host": "jira.example.invalid",
		"credentialKey": "k", "requestsPerSecond": 1.5}`), &s); err != nil {
		t.Fatal(err)
	}
	if got := s.Target().RequestsPerSecond; got != 1.5 {
		t.Fatalf("RequestsPerSecond = %v on the target, want the declared 1.5", got)
	}
}
