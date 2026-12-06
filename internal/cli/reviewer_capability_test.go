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

// Every code adapter must DECIDE about each reviewer filter, and its
// declaration and its behaviour must agree.
//
// The precedent is TestEveryRoleHasAnAdapterOrRefusesByName: the contract table
// is walked so a forgotten cell fails the build rather than reaching a user.
// Here the forgotten cell is an adapter that declares nothing and refuses
// nothing -- which would send an unexpressible filter to a server that quietly
// drops it and answer "waiting on my review" with every open pull request.
//
// Graded as a REQUEST, not as a result, for the reason
// forge.ReviewerFilterUnsupportedError's own comment gives: an adapter that
// silently dropped the field returns exactly the rows the fixture carries, and
// every result-shaped assertion passes. Only the absence of a request can tell
// "refused" from "asked the wrong question".
func TestEveryCodeAdapterDecidesAboutTheReviewerFilter(t *testing.T) {
	checked := 0
	for _, c := range pkgclient.Contracts() {
		if c.Code == nil {
			continue
		}
		for _, tc := range []struct {
			feature string
			filter  forge.PRFilter
		}{
			{forge.FeatureReviewerByLogin, forge.PRFilter{State: "open", Reviewer: "a.reviewer", Limit: 5}},
			{forge.FeatureReviewerMine, forge.PRFilter{State: "open", ReviewerMine: true, Limit: 5}},
		} {
			checked++
			t.Run(c.ID+"/"+tc.feature, func(t *testing.T) {
				var asked []string
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					asked = append(asked, r.URL.Path)
					w.Header().Set("Content-Type", "application/json")
					// Shaped for nobody in particular: this test grades which
					// error comes back and whether a request went out, never a
					// decoded row, so a body one adapter cannot parse is a
					// perfectly good answer.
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
				declared := a.Capabilities().Can(tc.feature)
				_, err = a.PRs(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), tc.filter)

				var refusal *forge.ReviewerFilterUnsupportedError
				refused := errors.As(err, &refusal)
				switch {
				case declared && refused:
					t.Fatalf("%s declares %q and then refuses it: %v -- a declaration nothing "+
						"cross-checks is a comment with a type", c.ID, tc.feature, err)
				case !declared && !refused:
					t.Fatalf("%s neither declares %q nor refuses by name (err = %v). Decide: add the "+
						"feature to Capabilities and send the measured parameter, or return a "+
						"forge.ReviewerFilterUnsupportedError before any request", c.ID, tc.feature, err)
				}
				if refused {
					if refusal.Host == "" {
						t.Errorf("%s refuses without naming a host; a listing can span sources", c.ID)
					}
					if len(asked) != 0 {
						t.Errorf("%s asked %v before refusing; a refusal after a round trip has "+
							"already spent the rate-limit budget", c.ID, asked)
					}
				}
			})
		}
	}
	// If this drifts, the loop has stopped asserting what it says it asserts.
	// Three code adapters, two features each.
	if checked < 6 {
		t.Fatalf("only %d adapter x feature cells were checked; the contract table has more code adapters than that", checked)
	}
}
