package jirav2

import (
	"context"
	"testing"
)

// Cloud removed usernames from the API: its users carry accountId and no
// `name`. The model's ID is "source-local", so on Cloud it is the accountId --
// the same value Me() returns, which is what lets a person's own cards and
// comments be found by comparing ids. It decoded `name` alone, so on Cloud
// every user's id was empty.
const cloudIssue = `{
  "key": "ABC-1",
  "fields": {
    "summary": "s",
    "assignee": {"accountId": "5b10ac8d82e05b22cc7d4ef5", "displayName": "A Person", "emailAddress": "a@example.invalid"},
    "reporter": {"accountId": "712020:0a1b2c3d", "displayName": "B Person"}
  }
}`

func TestACloudUserCarriesItsAccountIDAsItsID(t *testing.T) {
	a, _ := harness(t, cloudIssue)
	iss, err := a.Issue(context.Background(), "ABC-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	if iss.Assignee == nil || iss.Assignee.ID != "5b10ac8d82e05b22cc7d4ef5" {
		t.Fatalf("assignee = %+v, want the accountId as its id", iss.Assignee)
	}
	if iss.Reporter == nil || iss.Reporter.ID != "712020:0a1b2c3d" {
		t.Fatalf("reporter = %+v", iss.Reporter)
	}
}

// The id a decoded user carries and the one Me() returns are one value, or a
// "mine" comparison never matches.
func TestACloudUsersIDMatchesWhatMeReturns(t *testing.T) {
	a, _ := harness(t, `{"accountId": "5b10ac8d82e05b22cc7d4ef5", "displayName": "A Person"}`)
	me, err := a.Me(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	b, _ := harness(t, cloudIssue)
	iss, err := b.Issue(context.Background(), "ABC-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	if iss.Assignee.ID != me.ID {
		t.Fatalf("assignee id %q != Me() id %q", iss.Assignee.ID, me.ID)
	}
}

// Data Center keeps its login, and falls back to `key` only for an account
// with no name; an account with neither stays empty rather than inventing one.
func TestADataCenterUserKeepsItsLogin(t *testing.T) {
	for _, c := range []struct{ user, want string }{
		{`{"name":"a.person","key":"JIRAUSER10000","displayName":"A"}`, "a.person"},
		{`{"key":"JIRAUSER10001","displayName":"A"}`, "JIRAUSER10001"},
		{`{"displayName":"A"}`, ""},
	} {
		a, _ := harness(t, `{"key":"ABC-1","fields":{"summary":"s","assignee":`+c.user+`}}`)
		iss, err := a.Issue(context.Background(), "ABC-1", nil)
		if err != nil {
			t.Fatal(err)
		}
		if iss.Assignee == nil || iss.Assignee.ID != c.want {
			t.Errorf("%s: id = %+v, want %q", c.user, iss.Assignee, c.want)
		}
	}
}
