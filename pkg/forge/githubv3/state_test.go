package githubv3

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// queryHarness is harness with the query kept: harness records paths for the
// conformance report, and a state is a query parameter.
func queryHarness(t *testing.T, body string) (*Adapter, *[]url.Values) {
	t.Helper()
	var asked []url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Query())
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	c, err := transport.New(config.Target{
		Name: "gh", Kind: "github",
		Host:          strings.TrimPrefix(srv.URL, "http://"),
		CredentialKey: "k",
	}, secret.Credentials(secret.Fake{"k": "tok"}), transport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSchemeForTest("http", srv.Client())
	return New(c, "github.com", "gh"), &asked
}

// One draft and one ready pull request, both open -- the fixture #144 was
// confirmed with.
const openDraftAndReady = `[
 {"number":1,"state":"open","draft":true},
 {"number":2,"state":"open","draft":false}
]`

// Every open name fetches state=open and narrows on the wire `draft` field,
// the way Bitbucket and GitLab do. `open` used to list drafts and `draft` used
// to list everything, because no draft filter existed in this adapter and the
// draft names were sent to GitHub verbatim (#144).
func TestTheOpenStatesFilterDraftsClientSide(t *testing.T) {
	for _, c := range []struct {
		state string
		want  []int64
	}{
		{"", []int64{2}},
		{"open", []int64{2}},
		{"draft", []int64{1}},
		{"draft+open", []int64{1, 2}},
		{"open+draft", []int64{1, 2}},
		{"all-open", []int64{1, 2}},
	} {
		t.Run(c.state, func(t *testing.T) {
			a, asked := queryHarness(t, openDraftAndReady)
			got, err := a.PRs(context.Background(), forge.ParseRepoRef("o/r"), forge.PRFilter{State: c.state, Limit: 10})
			if err != nil {
				t.Fatal(err)
			}
			var ids []int64
			for _, pr := range got {
				ids = append(ids, pr.ID)
			}
			if fmt.Sprint(ids) != fmt.Sprint(c.want) {
				t.Errorf("got %v, want %v", ids, c.want)
			}
			if s := (*asked)[0].Get("state"); s != "open" {
				t.Errorf("state=%q on the wire, want %q -- GitHub's listing documents no draft state", s, "open")
			}
		})
	}
}

// `all` is a state GitHub documents, and is sent as itself rather than
// through a default that forwarded anything.
func TestAllIsSentAsGitHubsOwnAll(t *testing.T) {
	a, asked := queryHarness(t, `[]`)
	if _, err := a.PRs(context.Background(), forge.ParseRepoRef("o/r"), forge.PRFilter{State: "all", Limit: 10}); err != nil {
		t.Fatal(err)
	}
	if s := (*asked)[0].Get("state"); s != "all" {
		t.Errorf("state=%q, want %q", s, "all")
	}
}

// A name outside the state table is refused by name, before any request --
// it used to be sent to GitHub as state=<whatever was typed>.
func TestAnUnknownStateIsRefusedBeforeAnyRequest(t *testing.T) {
	a, asked := queryHarness(t, `[]`)
	_, err := a.PRs(context.Background(), forge.ParseRepoRef("o/r"), forge.PRFilter{State: "merge", Limit: 10})
	if err == nil || !strings.Contains(err.Error(), `unknown state "merge"`) {
		t.Fatalf("err = %v, want an unknown-state refusal naming %q", err, "merge")
	}
	if len(*asked) != 0 {
		t.Errorf("asked %d times before refusing, want 0", len(*asked))
	}
}

// One merged and one declined pull request, both closed on GitHub -- a
// listing carries merged_at, never merged (see wirePR.MergedAt).
const mergedAndDeclined = `[
 {"number":3,"state":"closed","merged_at":"2026-09-21T14:29:43Z"},
 {"number":4,"state":"closed","merged_at":null}
]`

// The closed names all fetch state=closed, because GitHub has no merged list
// state, and each narrows client-side to what its name means. `closed` is
// both.
func TestTheClosedStatesFetchClosedAndNarrowClientSide(t *testing.T) {
	for _, c := range []struct {
		state string
		want  []int64
	}{
		{"merged", []int64{3}},
		{"declined", []int64{4}},
		{"closed", []int64{3, 4}},
	} {
		t.Run(c.state, func(t *testing.T) {
			a, asked := queryHarness(t, mergedAndDeclined)
			got, err := a.PRs(context.Background(), forge.ParseRepoRef("o/r"), forge.PRFilter{State: c.state, Limit: 10})
			if err != nil {
				t.Fatal(err)
			}
			var ids []int64
			for _, pr := range got {
				ids = append(ids, pr.ID)
			}
			if fmt.Sprint(ids) != fmt.Sprint(c.want) {
				t.Errorf("got %v, want %v", ids, c.want)
			}
			if s := (*asked)[0].Get("state"); s != "closed" {
				t.Errorf("state=%q on the wire, want %q", s, "closed")
			}
		})
	}
}
