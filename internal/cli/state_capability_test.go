package cli

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/bitbucket"
	"github.com/bppdddqqqq/antler/internal/secret"
	pkgclient "github.com/bppdddqqqq/antler/pkg/client"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// Every code adapter must map every name in the state table deliberately, and
// refuse a name outside it before any request.
//
// The precedent is TestEveryCodeAdapterDecidesAboutTheReviewerFilter: the
// contract table is walked, so a forgotten cell fails the build. Here the
// forgotten cell is a state name falling into a `default:` -- which is how
// GitLab read every unrecognised name as open and GitHub forwarded `draft` to
// a listing that has no such state (#143, #144). A name added to
// internal/bitbucket's table later reaches every adapter through this loop.
func TestEveryCodeAdapterMapsEveryStateNameOrRefusesIt(t *testing.T) {
	checked := 0
	for _, c := range pkgclient.Contracts() {
		if c.Code == nil {
			continue
		}
		for _, name := range append(bitbucket.StateNames(), "merge") {
			known := name != "merge"
			checked++
			t.Run(c.ID+"/"+name, func(t *testing.T) {
				var asked []string
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					asked = append(asked, r.URL.RequestURI())
					w.Header().Set("Content-Type", "application/json")
					// An empty listing in each host's own envelope: this test
					// grades whether a name is accepted, not what it returns.
					if c.Kind == "bitbucket" {
						_, _ = w.Write([]byte(`{"values":[],"isLastPage":true}`))
						return
					}
					_, _ = w.Write([]byte(`[]`))
				}))
				defer srv.Close()

				cl, err := transport.New(config.Target{
					Name: "t", Host: strings.TrimPrefix(srv.URL, "http://"),
					CredentialKey: "k", Kind: c.Kind,
				}, secret.Credentials(secret.Fake{"k": "NOTAREALTOKEN"}), transport.Options{})
				if err != nil {
					t.Fatal(err)
				}
				cl.SetSchemeForTest("http", srv.Client())

				a := c.Code(pkgclient.Deps{
					Client:   cl,
					Source:   config.Source{Name: "src", Kind: c.Kind, Host: "code.example.invalid"},
					Contract: c,
					Projects: []string{"PROJ/repo-one"},
				})
				_, err = a.PRs(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), forge.PRFilter{State: name, Limit: 5})
				switch {
				case known && err != nil:
					t.Fatalf("%s refuses %q, a name in the state table: %v -- map it to a request", c.ID, name, err)
				case known && len(asked) == 0:
					t.Fatalf("%s accepted %q and asked nothing", c.ID, name)
				case !known && err == nil:
					t.Fatalf("%s accepted %q, a name nobody defined, and asked %v -- refuse it by name", c.ID, name, asked)
				case !known && len(asked) != 0:
					t.Fatalf("%s asked %v before refusing %q", c.ID, asked, name)
				}
			})
		}
	}
	// Three code adapters, ten names each (nine in the table, one unknown).
	if checked < 30 {
		t.Fatalf("only %d adapter x state cells were checked; the contract table has more code adapters than that", checked)
	}
}
