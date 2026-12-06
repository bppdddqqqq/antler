package gitlabv4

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

// pathHarness routes by EXACT path (query ignored), unlike multiHarness's
// bitbucket sibling which matches by suffix -- the project-scoped listing
// (/api/v4/projects/<id>/users) and the global per-login lookup
// (/api/v4/users) here share a "/users" suffix, so a suffix match would
// wrongly answer one call with the other's fixture.
func pathHarness(t *testing.T, bodies map[string]string) (*Adapter, *[]string) {
	t.Helper()
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.String())
		body, ok := bodies[r.URL.Path]
		if !ok {
			t.Fatalf("unexpected request for %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	c, err := transport.New(config.Target{Name: "t", Host: strings.TrimPrefix(srv.URL, "http://"), CredentialKey: "k", Kind: "gitlab"},
		secret.Credentials(secret.Fake{"k": "tok"}), transport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSchemeForTest("http", srv.Client())
	return New(c, "code.example.invalid", "test-code"), &asked
}

// GitLab's project-users endpoint carries the account's state inline --
// unlike Bitbucket, there is no per-login lookup, so a blocked account is
// simply the entry the server itself marked inactive. This pins the same
// rule Task 8 exists for, on GitLab's own shape: a removed/blocked account
// is reported inactive, never dropped from the list.
func TestARemovedAccountIsReportedInactiveRatherThanDropped(t *testing.T) {
	a, asked := harness(t, `[
		{"username":"live.dev","name":"Live","state":"active"},
		{"username":"gone.dev","name":"Gone","state":"blocked"}
	]`)
	us, err := a.Reviewers(context.Background(), forge.ParseRepoRef("group/project"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(us) != 2 {
		t.Fatalf("got %d users, want 2 -- a blocked account is a warning, never a silent drop", len(us))
	}
	if !us[0].Active {
		t.Errorf("live.dev = %+v, want Active", us[0])
	}
	if us[1].Active {
		t.Error("a blocked account must report inactive")
	}
	if len(*asked) != 1 || (*asked)[0] != "/api/v4/projects/group%2Fproject/users" {
		t.Fatalf("asked for %v, want [/api/v4/projects/group%%2Fproject/users]", *asked)
	}
}

// A config-tagged login this project's own user listing does not name must
// still be resolved via GitLab's global directory search, exactly the way
// Bitbucket resolves an extraLogin outside every group -- the same rule,
// on GitLab's own endpoint.
func TestAnExtraLoginNotInTheProjectListingIsStillResolved(t *testing.T) {
	a, asked := pathHarness(t, map[string]string{
		"/api/v4/projects/group/project/users": `[{"username":"member.dev","name":"Member","state":"active"}]`,
		"/api/v4/users":                        `[{"username":"tagged.dev","name":"Tagged","state":"active"}]`,
	})
	us, err := a.Reviewers(context.Background(), forge.ParseRepoRef("group/project"), []string{"tagged.dev"})
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]forge.User{}
	for _, u := range us {
		byName[u.Name] = u
	}
	tagged, ok := byName["tagged.dev"]
	if !ok {
		t.Fatalf("us = %+v, want tagged.dev present", us)
	}
	if !tagged.Active || tagged.DisplayName != "Tagged" {
		t.Errorf("tagged.dev = %+v, want it individually resolved, not left as an unresolved placeholder", tagged)
	}
	found := false
	for _, p := range *asked {
		if strings.HasPrefix(p, "/api/v4/users?") && strings.Contains(p, "username=tagged.dev") {
			found = true
		}
	}
	if !found {
		t.Fatalf("asked %v, want a username=tagged.dev lookup against /api/v4/users", *asked)
	}
}

// A login the global directory search cannot confirm at all is reported by
// name alone, not dropped -- the same "not found is an answer" rule
// Bitbucket's resolveUser follows.
func TestAnUnresolvableExtraLoginIsReportedByNameAloneNotDropped(t *testing.T) {
	a, _ := pathHarness(t, map[string]string{
		"/api/v4/projects/group/project/users": `[]`,
		"/api/v4/users":                        `[]`,
	})
	us, err := a.Reviewers(context.Background(), forge.ParseRepoRef("group/project"), []string{"ghost.dev"})
	if err != nil {
		t.Fatal(err)
	}
	if len(us) != 1 || us[0].Name != "ghost.dev" {
		t.Fatalf("us = %+v, want exactly [{Name: ghost.dev}]", us)
	}
	if us[0].DisplayName != "" || us[0].Active {
		t.Errorf("us[0] = %+v, want everything but Name at its zero value", us[0])
	}
}

func TestReviewersWithNoneIsEmptyNonNilSlice(t *testing.T) {
	a, _ := harness(t, `[]`)
	us, err := a.Reviewers(context.Background(), forge.ParseRepoRef("group/project"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if us == nil {
		t.Fatal("us is nil, want a non-nil empty slice")
	}
	if len(us) != 0 {
		t.Fatalf("us = %+v, want none", us)
	}
}
