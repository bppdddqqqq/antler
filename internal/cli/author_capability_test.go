package cli

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	pkgclient "github.com/bppdddqqqq/antler/pkg/client"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// Every code adapter must DECIDE about AuthorMine, and its declaration and its
// behaviour must agree -- TestEveryCodeAdapterDecidesAboutTheReviewerFilter's
// rule, for the third "who" filter.
//
// The section loader reads the declaration and `antler pr list --mine` reads the
// behaviour, so a disagreement is a dashboard and a command giving two answers
// to one question. Declared-and-refused would drop the shipped "Mine" on a
// host that can answer it; refused-by-nothing-and-undeclared would send the
// filter to a server that might quietly ignore it.
//
// The server answers every request with an X-AUSERNAME header and a body no
// adapter can mistake for rows, so a declaring adapter's identity lookup
// succeeds and the listing it then sends is visible.
func TestEveryCodeAdapterDecidesAboutAuthorMine(t *testing.T) {
	checked := 0
	for _, c := range pkgclient.Contracts() {
		if c.Code == nil {
			continue
		}
		checked++
		t.Run(c.ID, func(t *testing.T) {
			var asked []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				asked = append(asked, r.URL.Path)
				w.Header().Set("X-AUSERNAME", "a.developer")
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"values":[]}`))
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
			declared := a.Capabilities().Can(forge.FeatureAuthorMine)
			_, err = a.PRs(context.Background(), forge.ParseRepoRef("PROJ/repo-one"),
				forge.PRFilter{State: "open", AuthorMine: true, Limit: 5})

			var refusal *forge.AuthorFilterUnsupportedError
			refused := errors.As(err, &refusal)
			switch {
			case declared && refused:
				t.Fatalf("%s declares %q and then refuses it: %v", c.ID, forge.FeatureAuthorMine, err)
			case !declared && !refused:
				t.Fatalf("%s neither declares %q nor refuses by name (err = %v). Decide: declare it and "+
					"send a measured filter, or return a forge.AuthorFilterUnsupportedError before any request",
					c.ID, forge.FeatureAuthorMine, err)
			case declared && len(asked) == 0:
				t.Fatalf("%s declares %q and sent nothing", c.ID, forge.FeatureAuthorMine)
			}
			if refused {
				if refusal.Host == "" {
					t.Errorf("%s refuses without naming a host", c.ID)
				}
				if len(asked) != 0 {
					t.Errorf("%s asked %v before refusing", c.ID, asked)
				}
			}
		})
	}
	// Three code adapters today; fewer means the walk stopped walking.
	if checked < 3 {
		t.Fatalf("only %d code adapters were checked; the contract table has more than that", checked)
	}
}
