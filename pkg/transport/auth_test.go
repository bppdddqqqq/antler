package transport

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/config"
)

func TestTheAuthHeaderFollowsTheSourceKind(t *testing.T) {
	for _, tc := range []struct{ kind, header, value string }{
		{"bitbucket", "Authorization", "Bearer tok"},
		{"jira", "Authorization", "Bearer tok"},
		{"confluence", "Authorization", "Bearer tok"},
		{"gitlab", "PRIVATE-TOKEN", "tok"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			var got http.Header
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got = r.Header.Clone()
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{}`))
			}))
			defer srv.Close()
			c, err := New(config.Target{Name: "t", Host: strings.TrimPrefix(srv.URL, "http://"), CredentialKey: "k", Kind: tc.kind},
				fakeStore{"k": "tok"}, Options{})
			if err != nil {
				t.Fatal(err)
			}
			c.SetSchemeForTest("http", srv.Client())
			var out map[string]any
			if err := c.JSON(context.Background(), "/ping", nil, &out); err != nil {
				t.Fatal(err)
			}
			if got.Get(tc.header) != tc.value {
				t.Fatalf("%s: header %s = %q, want %q", tc.kind, tc.header, got.Get(tc.header), tc.value)
			}
		})
	}
}

func TestCloudSendsBasicWithTheAccountEmail(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)

	c, err := New(config.Target{
		Name: "t", Kind: "jira-cloud",
		Host:          strings.TrimPrefix(srv.URL, "http://"),
		CredentialKey: "k", AccountEmail: "someone@example.invalid",
	}, fakeStore{"k": "tok"}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSchemeForTest("http", srv.Client())
	if err := c.JSON(context.Background(), "/rest/api/3/myself", nil, &map[string]any{}); err != nil {
		t.Fatal(err)
	}

	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("someone@example.invalid:tok"))
	if got != want {
		t.Fatalf("Authorization = %q, want %q", got, want)
	}
}

// D7: a credential that names no scheme -- one stored before the vault, or
// one a caller's store hands back -- takes the source's. scheme_ passed the
// HOST where SchemeFor wants the deployment, so a Cloud source's deployment
// was never read and a "jira" source on Cloud sent Bearer, a 401 that reads
// like a bad token. The request itself still goes over https.
func TestACloudDeploymentAuthenticatesAsBasic(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)

	c, err := New(config.Target{
		Name: "t", Kind: "jira", Deployment: DeploymentCloud,
		Host:          strings.TrimPrefix(srv.URL, "http://"),
		CredentialKey: "k", AccountEmail: "someone@example.invalid",
	}, fakeStore{"k": "tok"}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if c.scheme != "https" {
		t.Fatalf("a Cloud source is reached over %q, want https", c.scheme)
	}
	c.SetSchemeForTest("http", srv.Client())
	if err := c.JSON(context.Background(), "/rest/api/2/myself", nil, &map[string]any{}); err != nil {
		t.Fatal(err)
	}
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("someone@example.invalid:tok"))
	if got != want {
		t.Fatalf("Authorization = %q, want %q", got, want)
	}
}

// A bearer token against Cloud is a 401 that reads like a bad token, which is
// the same trap the GitLab PRIVATE-TOKEN arm already exists to avoid.
func TestDataCentreStillSendsBearer(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)

	c, err := New(config.Target{
		Name: "t", Kind: "jira",
		Host:          strings.TrimPrefix(srv.URL, "http://"),
		CredentialKey: "k",
	}, fakeStore{"k": "tok"}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSchemeForTest("http", srv.Client())
	if err := c.JSON(context.Background(), "/rest/api/2/myself", nil, &map[string]any{}); err != nil {
		t.Fatal(err)
	}
	if got != "Bearer tok" {
		t.Fatalf("Authorization = %q, want Bearer tok", got)
	}
}
