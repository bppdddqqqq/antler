package githubv3

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// routed answers each path from a table and 404s the rest, recording what
// was asked.
func routed(t *testing.T, routes map[string]string) (*Adapter, *[]string) {
	t.Helper()
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.RequestURI())
		body, ok := routes[r.URL.Path]
		if !ok {
			http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	c, err := transport.New(config.Target{Name: "t", Host: strings.TrimPrefix(srv.URL, "http://"), CredentialKey: "k", Kind: "github"},
		secret.Credentials(secret.Fake{"k": "tok"}), transport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSchemeForTest("http", srv.Client())
	return New(c, "code.example.invalid", "test-code"), &asked
}

const oneRepo = `[{"name":"r","full_name":"o/r"}]`

// #269: /users/{owner}/repos lists an owner's PUBLIC repositories whatever
// the credential can see, so the credential's own account listed without its
// private ones -- a listing that looked complete. The account's own listing
// is /user/repos.
func TestTheViewersOwnRepositoriesComeFromTheAuthenticatedListing(t *testing.T) {
	a, asked := routed(t, map[string]string{
		"/user":       `{"login":"o"}`,
		"/user/repos": oneRepo,
	})
	got, err := a.Repos(context.Background(), "o", 30)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Ref.String() != "o/r" {
		t.Fatalf("got %+v", got)
	}
	last := (*asked)[len(*asked)-1]
	if !strings.HasPrefix(last, "/user/repos?") || !strings.Contains(last, "affiliation=owner") {
		t.Errorf("asked %q, want /user/repos narrowed to what the viewer owns", last)
	}
}

// An organisation's own listing includes the private repositories the
// credential can read; the per-user one does not.
func TestAnOrganisationsRepositoriesComeFromItsOwnListing(t *testing.T) {
	a, asked := routed(t, map[string]string{
		"/user":            `{"login":"someone"}`,
		"/users/acme":      `{"login":"acme","type":"Organization"}`,
		"/orgs/acme/repos": oneRepo,
	})
	if _, err := a.Repos(context.Background(), "acme", 30); err != nil {
		t.Fatal(err)
	}
	if last := (*asked)[len(*asked)-1]; !strings.HasPrefix(last, "/orgs/acme/repos?") {
		t.Errorf("asked %q, want the organisation's listing", last)
	}
}

// Another user's account has no listing that shows more than its public
// repositories, so that is what is asked for.
func TestAnotherUsersRepositoriesAreTheirPublicOnes(t *testing.T) {
	a, asked := routed(t, map[string]string{
		"/user":              `{"login":"someone"}`,
		"/users/other":       `{"login":"other","type":"User"}`,
		"/users/other/repos": oneRepo,
	})
	if _, err := a.Repos(context.Background(), "other", 30); err != nil {
		t.Fatal(err)
	}
	if last := (*asked)[len(*asked)-1]; !strings.HasPrefix(last, "/users/other/repos?") {
		t.Errorf("asked %q, want the user's public listing", last)
	}
}

// No owner is refused by name before any request. It used to interpolate the
// empty string and print the server's 404 for /users//repos.
func TestNoOwnerIsRefusedByNameBeforeAnyRequest(t *testing.T) {
	a, asked := routed(t, nil)
	_, err := a.Repos(context.Background(), "", 30)
	if err == nil || !strings.Contains(err.Error(), "--project") {
		t.Fatalf("err = %v, want a refusal naming --project", err)
	}
	if len(*asked) != 0 {
		t.Errorf("asked %v before refusing", *asked)
	}
}
