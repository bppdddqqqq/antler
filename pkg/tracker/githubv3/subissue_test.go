package githubv3

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// childWriter is a writing adapter whose READS reach a server answering every
// issue read with status and body -- the parent lookup -- and whose WRITES
// reach a recorder, so a test can say what was read and what was sent apart.
func childWriter(t *testing.T, status int, body string) (*Adapter, *recorder, *[]string) {
	t.Helper()
	var read []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		read = append(read, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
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
	rec := &recorder{reply: `{"id":987654321,"number":57}`}
	return NewWriter(c, "gh", []string{"o/r"}, rec), rec, &read
}

const parentIssue = `{"id":111,"number":50,"title":"the epic","state":"open","user":{"login":"a"}}`

// The second request names the child by its DATABASE id, not by the number
// it is known by everywhere else. Sending 57 would attach whichever issue
// happens to hold id 57 -- somebody else's, in another repository -- or be
// refused, and either way not the one just filed.
func TestAChildIsFiledThenAttachedByItsIDNotItsNumber(t *testing.T) {
	a, rec, read := childWriter(t, 200, parentIssue)
	if _, err := a.Create(context.Background(), tracker.CreateIntent{Summary: "a step", Parent: "#50"}); err != nil {
		t.Fatal(err)
	}
	if len(*read) != 1 || (*read)[0] != "/repos/o/r/issues/50" {
		t.Errorf("parent reads = %v, want the parent read once", *read)
	}
	if len(rec.calls) != 2 {
		t.Fatalf("writes = %+v, want the create and the attach", rec.calls)
	}
	if c := rec.calls[0]; c.Method != "POST" || c.Path != "/repos/o/r/issues" {
		t.Errorf("first write = %s %s", c.Method, c.Path)
	}
	if _, ok := rec.calls[0].Body["parent"]; ok {
		t.Errorf("the create carried a parent field GitHub does not have: %v", rec.calls[0].Body)
	}
	c := rec.calls[1]
	if c.Method != "POST" || c.Path != "/repos/o/r/issues/50/sub_issues" {
		t.Errorf("second write = %s %s", c.Method, c.Path)
	}
	if got := c.Body["sub_issue_id"]; got != float64(987654321) {
		t.Errorf("sub_issue_id = %v, want the new issue's id 987654321, not its number", got)
	}
}

// A parent in another repository of the same owner is attached through THAT
// repository's endpoint, while the child is still filed where it was asked.
func TestAParentInAnotherRepositoryIsAddressedThere(t *testing.T) {
	a, rec, _ := childWriter(t, 200, parentIssue)
	if _, err := a.Create(context.Background(), tracker.CreateIntent{Summary: "s", Parent: "o/plans#3"}); err != nil {
		t.Fatal(err)
	}
	if rec.calls[0].Path != "/repos/o/r/issues" || rec.calls[1].Path != "/repos/o/plans/issues/3/sub_issues" {
		t.Errorf("writes = %s, %s", rec.calls[0].Path, rec.calls[1].Path)
	}
}

// The parent is read before anything is sent. Without that, a mistyped parent
// files the child and only THEN fails to attach it -- an orphan the person
// did not ask for, made by a command that looked like it refused.
func TestAParentThatCannotBeReadSendsNothing(t *testing.T) {
	for _, c := range []struct {
		name   string
		status int
		body   string
	}{
		{"missing", 404, `{"message":"Not Found"}`},
		{"a pull request", 200, `{"id":1,"number":50,"title":"t","state":"open","user":{"login":"a"},` +
			`"pull_request":{"url":"x"}}`},
	} {
		a, rec, _ := childWriter(t, c.status, c.body)
		_, err := a.Create(context.Background(), tracker.CreateIntent{Summary: "s", Parent: "#50"})
		if err == nil {
			t.Errorf("%s: must be refused", c.name)
		}
		if len(rec.calls) != 0 {
			t.Errorf("%s: sent %+v before the parent was confirmed", c.name, rec.calls)
		}
	}
}

// When the attach fails after the create landed, the error must name what
// WAS created and say not to run the create again -- a second run files a
// duplicate, and nothing undoes either.
func TestAFailedAttachNamesTheIssueThatWasFiled(t *testing.T) {
	a, rec, _ := childWriter(t, 200, parentIssue)
	rec.failAt, rec.failErr = 2, errors.New("HTTP 422 from api.github.com")
	_, err := a.Create(context.Background(), tracker.CreateIntent{Summary: "s", Parent: "#50"})
	if err == nil {
		t.Fatal("a failed attach must be reported")
	}
	for _, want := range []string{"o/r#57", "o/r#50", "422", "do not run"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not say %q", err, want)
		}
	}
}

// --dry-run sends nothing, so there is no id to attach: the second request is
// still shown, with a stand-in where the id would be, and nothing is decoded.
func TestADryRunShowsTheAttachWithAStandInForTheID(t *testing.T) {
	a, rec, _ := childWriter(t, 200, parentIssue)
	rec.dryRun = true
	res, err := a.Create(context.Background(), tracker.CreateIntent{Summary: "s", Parent: "#50"})
	if err != nil || res != nil {
		t.Fatalf("res = %s, err = %v; want nothing, no error", res, err)
	}
	if len(rec.calls) != 2 {
		t.Fatalf("dry run showed %d requests, want both", len(rec.calls))
	}
	if got, _ := rec.calls[1].Body["sub_issue_id"].(string); !strings.Contains(got, "id of the new issue") {
		t.Errorf("sub_issue_id = %v, want a stand-in", rec.calls[1].Body["sub_issue_id"])
	}
}

func TestGitHubDeclaresSubIssues(t *testing.T) {
	if !New(nil, "gh", nil).Capabilities().Can(tracker.FeatureSubIssues) {
		t.Error("GitHub files sub-issues and must say so, or the CLI refuses --parent before asking")
	}
}
