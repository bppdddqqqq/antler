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

// The browser's issue detail is the issue and its comments. Data Center
// embeds the comments in the issue's own response when asked for the field --
// measured on 2026-09-25 as a page of up to 1000 whose total matched on every
// issue checked -- so the detail is ONE request rather than two.
func TestAnIssueWithItsCommentsIsOneRequest(t *testing.T) {
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path+"?"+r.URL.RawQuery)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"key": "PROJ-1", "fields": {
			"summary": "the one",
			"comment": {"startAt": 0, "maxResults": 1000, "total": 2, "comments": [
				{"id": "10", "body": "first", "created": "2026-09-01T10:00:00.000+0200", "author": {"name": "a", "displayName": "A"}},
				{"id": "11", "body": "second", "created": "2026-09-02T10:00:00.000+0200", "author": {"name": "b", "displayName": "B"}}
			]}
		}}`))
	}))
	t.Cleanup(srv.Close)
	c, err := transport.New(config.Target{Name: "t", Kind: "jira", Host: strings.TrimPrefix(srv.URL, "http://"), CredentialKey: "k"},
		secret.Credentials(secret.Fake{"k": "tok"}), transport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSchemeForTest("http", srv.Client())
	var a tracker.Issues = New(c, "")

	r, ok := a.(tracker.IssueWithCommentsReader)
	if !ok {
		t.Fatal("the Data Center adapter does not offer the one-request detail")
	}
	iss, comments, total, err := r.IssueWithComments(context.Background(), "PROJ-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(asked) != 1 {
		t.Fatalf("made %d requests, want 1: %v", len(asked), asked)
	}
	if !strings.Contains(asked[0], "comment") || !strings.Contains(asked[0], "description") {
		t.Fatalf("asked %s; want the issue's own fields and the comment field together", asked[0])
	}
	if iss.Summary != "the one" {
		t.Fatalf("issue = %+v", iss)
	}
	if len(comments) != 2 || total != 2 || comments[1].Author.DisplayName != "B" {
		t.Fatalf("comments = %+v (total %d), want both, in order", comments, total)
	}
}
