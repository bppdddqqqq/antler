package bitbucketv1

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// The page shape measured on a Data Center server, with placeholder values.
func TestBitbucketCommitChecksReadsBuildStatusAcrossPages(t *testing.T) {
	var asked []string
	pages := map[string]string{
		"": `{"size":2,"limit":100,"isLastPage":false,"nextPageStart":2,"start":0,"values":[
		  {"state":"SUCCESSFUL","key":"k1","name":"Build one","url":"https://ci.example.invalid/1","description":"This commit looks good.","dateAdded":1794563784286},
		  {"state":"INPROGRESS","key":"k2","url":"https://ci.example.invalid/2","dateAdded":1794563784286}]}`,
		"2": `{"size":1,"limit":100,"isLastPage":true,"start":2,"values":[
		  {"state":"FAILED","key":"k3","name":"Build three"},
		  {"state":"SOMETHING","key":"k4","name":"Build four"}]}`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.EscapedPath()+"?"+r.URL.RawQuery)
		body, ok := pages[r.URL.Query().Get("start")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	c, err := transport.New(config.Target{Name: "t", Host: strings.TrimPrefix(srv.URL, "http://"), CredentialKey: "k", Kind: "bitbucket"},
		secret.Credentials(secret.Fake{"k": "token"}), transport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSchemeForTest("http", srv.Client())
	a := New(c, "code.example.invalid", "test-code")

	got, err := a.CommitChecks(context.Background(), forge.ParseRepoRef("PROJ/repo"), "abc123")
	if err != nil {
		t.Fatal(err)
	}
	if len(asked) != 2 || !strings.HasPrefix(asked[0], "/rest/build-status/1.0/commits/abc123?") {
		t.Fatalf("asked %v", asked)
	}
	want := []struct{ key, name, state string }{
		{"k1", "Build one", forge.CheckSuccess},
		{"k2", "k2", forge.CheckRunning},
		{"k3", "Build three", forge.CheckFailure},
		{"k4", "Build four", forge.CheckUnknown},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i, w := range want {
		if got[i].Key != w.key || got[i].Name != w.name || got[i].State != w.state {
			t.Errorf("check %d = %+v, want %+v", i, got[i], w)
		}
	}
	if got[0].Updated.IsZero() || got[0].Description == "" || got[0].RawState != "SUCCESSFUL" {
		t.Errorf("lost dateAdded, description or raw state: %+v", got[0])
	}
	if !got[2].Updated.IsZero() {
		t.Errorf("no dateAdded must stay the zero time, got %v", got[2].Updated)
	}
}

func TestBitbucketCommitChecksRefusesAnUnaddressableRepo(t *testing.T) {
	a := New(nil, "code.example.invalid", "test-code")
	if _, err := a.CommitChecks(context.Background(), forge.ParseRepoRef("just-one"), "abc"); err == nil {
		t.Fatal("want the project/repo refusal")
	}
}
